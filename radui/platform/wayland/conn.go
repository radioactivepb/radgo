//go:build unix

package wayland

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Object is a protocol object known to a Conn.
type Object interface {
	// ID returns the object's protocol id.
	ID() uint32
	// Dispatch handles one event addressed to the object.
	Dispatch(opcode uint16, d *Decoder) error
}

// Proxy is the client-side handle that every protocol object embeds.
type Proxy struct {
	conn *Conn
	id   uint32
	ver  uint32
}

// ID returns the object's protocol id.
func (p *Proxy) ID() uint32 { return p.id }

// Version returns the interface version the object was bound or created
// at. Objects created by a request inherit the version of the object that
// created them.
func (p *Proxy) Version() uint32 { return p.ver }

// NewChild registers obj, a new object that a request on p creates, on
// p's connection and gives it p's version, as the protocol does for
// objects made by a request. c is normally the Proxy embedded in obj.
// Bindings for protocols this package does not cover use it in place of
// Conn.Register for objects passed as a new_id argument, so that
// c.Version() reflects the version the object speaks. Call it before
// sending the request that creates the object.
func (p *Proxy) NewChild(c *Proxy, obj Object) {
	p.conn.Register(c, obj)
	c.ver = p.ver
}

// Conn returns the connection that owns the object.
func (p *Proxy) Conn() *Conn { return p.conn }

// Send writes a request for the object. build appends the arguments.
func (p *Proxy) Send(opcode uint16, build func(e *Encoder)) error {
	return p.conn.send(p.id, opcode, build)
}

// SendDestructor writes a destructor request for the object, as Send
// does, and then stops events for it: events the compositor sent before
// it saw the request are dropped instead of reaching the object's
// Dispatch. A client-created object's id is freed for reuse once the
// compositor confirms it with wl_display.delete_id; a server-created
// object (one that arrived as a new_id in an event) is forgotten at once.
// Bindings for protocols this package does not cover use it for requests
// the protocol marks type="destructor". Call it once per object, and
// send no further requests on the object afterwards. The object is
// dropped even when the write fails, since the connection is then broken.
// Unlike Send, it must be called on the goroutine that dispatches.
//
// File descriptors carried by late events for a client-created object
// are taken off the connection and closed (see zombie); for a
// server-created object they are not yet, so outside bindings whose
// server-created objects receive fd-carrying events are not supported.
func (p *Proxy) SendDestructor(opcode uint16, build func(e *Encoder)) error {
	err := p.Send(opcode, build)
	p.conn.destroyed(p.id)
	return err
}

// destroyed records that the client is done with object id: after a
// destructor request, or after an event the protocol marks as a
// destructor (wl_callback.done). A server-created object is forgotten. A
// client-created object becomes a zombie until delete_id frees its id,
// or has its id freed now if delete_id already came while it was live.
func (c *Conn) destroyed(id uint32) {
	switch {
	case id >= serverIDBase:
		c.dropServer(id)
	case c.deleted[id]:
		delete(c.deleted, id)
		delete(c.objects, id)
		c.freeIDs = append(c.freeIDs, id)
	default:
		c.objects[id] = newZombie(id, c.objects[id])
	}
}

// destroy sends a destructor request with no arguments.
func (p *Proxy) destroy(opcode uint16) error { return p.SendDestructor(opcode, nil) }

// serverIDBase is the first id of the range the server allocates.
const serverIDBase = 0xff000000

// fdEventer is implemented by objects that have events carrying file
// descriptors. eventFDs reports how many fd arguments event opcode
// carries (0 for events with none and for unknown opcodes). It must
// match the object's Dispatch, and must not depend on the object's state,
// since it is also asked after the object is destroyed.
type fdEventer interface {
	eventFDs(opcode uint16) int
}

// zombie stands in for a destroyed object until delete_id frees its id.
// It drops the object's events, but takes the file descriptors they
// carry and closes them. Fds arrive on the socket separately from the
// message bytes, in order, and every fd-carrying event claims its own
// from the front of the queue; an event that left its fds there would
// hand them to the next event that carries one, for example a keymap
// getting a clipboard pipe.
type zombie struct {
	id  uint32
	fds fdEventer // the destroyed object's fd signature, or nil
}

// newZombie returns the zombie for obj, which had the given id.
func newZombie(id uint32, obj Object) zombie {
	z := zombie{id: id}
	if f, ok := obj.(fdEventer); ok {
		z.fds = f
	}
	return z
}

func (z zombie) ID() uint32 { return z.id }

// Dispatch takes and closes the event's file descriptors and drops the
// rest of it.
func (z zombie) Dispatch(op uint16, d *Decoder) error {
	if z.fds == nil {
		return nil
	}
	for n := z.fds.eventFDs(op); n > 0; n-- {
		fd := d.FD()
		if d.Err != nil {
			break // Conn reports it: the fd stream is out of step
		}
		closeFD(fd)
	}
	return nil
}

// Conn is a connection to a Wayland compositor. It is not safe for
// concurrent use except for Send, which serializes writers.
type Conn struct {
	uc *net.UnixConn

	wmu  sync.Mutex
	enc  Encoder
	wbuf []byte

	objects map[uint32]Object
	nextID  uint32
	freeIDs []uint32
	deleted map[uint32]bool // live ids the server sent delete_id for

	rbuf []byte // unparsed bytes
	rfds []int  // received, not yet claimed fds
	oob  []byte
	tmp  []byte

	display *Display
	err     error
	woken   atomic.Bool // Wake was called; DispatchTimeout returns early
}

// Dial connects to the compositor named by $WAYLAND_SOCKET or
// $WAYLAND_DISPLAY (default "wayland-0") under $XDG_RUNTIME_DIR; an
// absolute $WAYLAND_DISPLAY is used as the socket path. It returns an
// error when $XDG_RUNTIME_DIR is needed and not set, when
// $WAYLAND_SOCKET is not a number or not a Unix socket, or when the
// connection fails. The caller closes the connection with Conn().Close.
func Dial() (*Display, error) {
	if s := os.Getenv("WAYLAND_SOCKET"); s != "" {
		var fd int
		if _, err := fmt.Sscanf(s, "%d", &fd); err != nil {
			return nil, fmt.Errorf("wayland: bad WAYLAND_SOCKET %q", s)
		}
		f := os.NewFile(uintptr(fd), "wayland")
		c, err := net.FileConn(f)
		f.Close()
		if err != nil {
			return nil, err
		}
		uc, ok := c.(*net.UnixConn)
		if !ok {
			c.Close()
			return nil, errors.New("wayland: WAYLAND_SOCKET is not a Unix socket")
		}
		return NewConn(uc), nil
	}
	name := os.Getenv("WAYLAND_DISPLAY")
	if name == "" {
		name = "wayland-0"
	}
	path := name
	if !filepath.IsAbs(name) {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			return nil, errors.New("wayland: XDG_RUNTIME_DIR is not set")
		}
		path = filepath.Join(dir, name)
	}
	uc, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("wayland: %w", err)
	}
	return NewConn(uc), nil
}

// NewConn wraps an established socket. It returns the wl_display object,
// which always has id 1. The Conn owns uc from here on and closes it in
// Close.
func NewConn(uc *net.UnixConn) *Display {
	c := &Conn{
		uc:      uc,
		objects: make(map[uint32]Object),
		deleted: make(map[uint32]bool),
		nextID:  1,
		oob:     make([]byte, syscall.CmsgSpace(28*4)),
		tmp:     make([]byte, 4096),
	}
	d := &Display{}
	c.Register(&d.Proxy, d)
	d.ver = 1
	c.display = d
	return d
}

// Register assigns the next free id to p and records obj as its event
// handler. obj is normally the struct that embeds p. It leaves p's
// version at 0; use Registry.Bind for globals and Proxy.NewChild for
// objects a request creates, which set it.
func (c *Conn) Register(p *Proxy, obj Object) {
	var id uint32
	if n := len(c.freeIDs); n > 0 {
		id = c.freeIDs[n-1]
		c.freeIDs = c.freeIDs[:n-1]
	} else {
		id = c.nextID
		c.nextID++
	}
	p.conn = c
	p.id = id
	c.objects[id] = obj
}

// registerServer records an object the server created with a new_id
// argument in an event. It refuses an id outside the server's range or
// one already in use, as libwayland does, so a compositor cannot replace
// a live object (wl_display included).
func (c *Conn) registerServer(id uint32, p *Proxy, obj Object) error {
	if id < serverIDBase {
		return fmt.Errorf("wayland: server new_id %d is not in the server's range", id)
	}
	if c.objects[id] != nil {
		return fmt.Errorf("wayland: server new_id %d is already in use", id)
	}
	p.conn = c
	p.id = id
	c.objects[id] = obj
	return nil
}

// dropServer forgets a server-created object after the client destroyed
// it. Server ids are never reused by the client.
func (c *Conn) dropServer(id uint32) { delete(c.objects, id) }

// Lookup returns the object with the given id, or nil. It is not safe
// for concurrent use.
func (c *Conn) Lookup(id uint32) Object { return c.objects[id] }

// forget handles wl_display.delete_id. It frees the id of an object the
// client destroyed (a zombie). For an object the client has not
// destroyed it only marks the id, as libwayland does, and destroyed
// frees it later: freeing it now would let Register give a live object's
// id to a second object (#157). It ignores wl_display's id and ids
// outside the client's range, which the client never gives back: freeing
// them would let Register hand out the display's id or a server id.
func (c *Conn) forget(id uint32) {
	if id <= 1 || id >= serverIDBase {
		return
	}
	switch c.objects[id].(type) {
	case nil:
	case zombie:
		delete(c.objects, id)
		c.freeIDs = append(c.freeIDs, id)
	default:
		c.deleted[id] = true
	}
}

// maxRequest is the largest request a compositor takes: libwayland-server
// reads requests into a 4096-byte buffer (fixed up to 1.22, the default
// maximum since 1.23) and destroys a client that sends a longer one.
// Like libwayland-client, which fails such a request instead of sending
// it, send refuses it, so no binding can end the connection this way.
const maxRequest = 4096

// maxString is the longest string (without its NUL) that fits in a
// request with only that argument: maxRequest less the header, the
// length word and the NUL. GTK cuts titles to the same 4083 bytes.
const maxString = maxRequest - headerSize - 4 - 1

// clampString cuts s to at most n bytes, on a UTF-8 boundary.
func clampString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xc0 == 0x80 {
		n--
	}
	return s[:n]
}

func (c *Conn) send(id uint32, opcode uint16, build func(e *Encoder)) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.enc.reset()
	if build != nil {
		build(&c.enc)
	}
	size := headerSize + len(c.enc.buf)
	if size > maxRequest {
		return errors.New("wayland: request too large")
	}
	b := c.wbuf[:0]
	b = order.AppendUint32(b, id)
	b = order.AppendUint32(b, uint32(size)<<16|uint32(opcode))
	b = append(b, c.enc.buf...)
	c.wbuf = b
	var oob []byte
	if len(c.enc.fds) > 0 {
		oob = syscall.UnixRights(c.enc.fds...)
	}
	n, _, err := c.uc.WriteMsgUnix(b, oob, nil)
	if err != nil {
		return fmt.Errorf("wayland: write: %w", err)
	}
	if n != len(b) {
		return errors.New("wayland: short write")
	}
	return nil
}

// read blocks until more bytes arrive and appends them to rbuf.
func (c *Conn) read() error {
	n, oobn, flags, _, err := c.uc.ReadMsgUnix(c.tmp, c.oob)
	if err != nil {
		return fmt.Errorf("wayland: read: %w", err)
	}
	return c.received(n, oobn, flags)
}

// errNothing reports that readNow found nothing waiting on the socket.
var errNothing = errors.New("wayland: nothing to read")

// readNow is read without blocking: it returns errNothing when no bytes
// are waiting. It goes to the socket directly, because the net package
// fails a read whose deadline has passed before it tries the socket.
func (c *Conn) readNow() error {
	rc, err := c.uc.SyscallConn()
	if err != nil {
		return fmt.Errorf("wayland: read: %w", err)
	}
	var n, oobn, flags int
	var rerr error
	err = rc.Control(func(fd uintptr) {
		for {
			n, oobn, flags, _, rerr = syscall.Recvmsg(int(fd), c.tmp, c.oob, syscall.MSG_DONTWAIT)
			if rerr != syscall.EINTR {
				return
			}
		}
	})
	if err != nil {
		return fmt.Errorf("wayland: read: %w", err)
	}
	if rerr == syscall.EAGAIN || rerr == syscall.EWOULDBLOCK {
		return errNothing
	}
	if rerr != nil {
		return fmt.Errorf("wayland: read: %w", rerr)
	}
	return c.received(n, oobn, flags)
}

// received appends what one recvmsg returned to rbuf and rfds.
func (c *Conn) received(n, oobn, flags int) error {
	if flags&syscall.MSG_CTRUNC != 0 {
		// File descriptors were dropped, so later fd arguments would be
		// matched to the wrong events.
		return errors.New("wayland: control message truncated; file descriptors lost")
	}
	if n == 0 && oobn == 0 {
		return errors.New("wayland: connection closed by compositor")
	}
	c.rbuf = append(c.rbuf, c.tmp[:n]...)
	if oobn > 0 {
		msgs, err := syscall.ParseSocketControlMessage(c.oob[:oobn])
		if err != nil {
			return err
		}
		for _, m := range msgs {
			fds, err := syscall.ParseUnixRights(&m)
			if err != nil {
				continue
			}
			for _, fd := range fds {
				syscall.CloseOnExec(fd)
			}
			c.rfds = append(c.rfds, fds...)
		}
	}
	return nil
}

// Dispatch blocks until at least one event arrives, then dispatches every
// complete event in the buffer. Event handlers run before it returns.
// It returns the read error (a closed socket included), a *ProtocolError
// the compositor sent, or a decoding error; once it has failed, every
// later call returns the same error.
func (c *Conn) Dispatch() error {
	if c.err != nil {
		return c.err
	}
	for {
		err := c.read()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			// Wake interrupted a blocking read; the wakeup stays pending
			// for the next DispatchTimeout.
			c.uc.SetReadDeadline(time.Time{})
			continue
		}
		if err != nil {
			c.err = err
			return err
		}
		return c.dispatchBuffered()
	}
}

// Wake makes a DispatchTimeout that is waiting, or the next one, return
// at once. Like Proxy.Send, and unlike the other Conn methods, it may be
// called from any goroutine.
func (c *Conn) Wake() {
	c.woken.Store(true)
	c.uc.SetReadDeadline(time.Unix(1, 0))
}

// DispatchTimeout waits up to timeout for events and dispatches every
// complete event that arrived. A zero timeout reads only what is already
// waiting on the socket, without blocking, and clears a pending Wake; a
// negative one waits indefinitely. It reports whether anything was read;
// false with a nil error means it timed out, nothing was waiting, or Wake
// interrupted it. Errors are as for Dispatch.
func (c *Conn) DispatchTimeout(timeout time.Duration) (bool, error) {
	if c.err != nil {
		return false, c.err
	}
	if timeout == 0 {
		// This call returns at once anyway, so it takes a pending Wake.
		c.woken.Store(false)
		err := c.readNow()
		if err == errNothing {
			return false, nil
		}
		if err != nil {
			c.err = err
			return false, err
		}
		return true, c.dispatchBuffered()
	}
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	if err := c.uc.SetReadDeadline(deadline); err != nil {
		return false, err
	}
	// Checked after setting the deadline: a Wake from now on moves the
	// deadline into the past, and one before it set this flag.
	if c.woken.Swap(false) {
		c.uc.SetReadDeadline(time.Time{})
		return false, nil
	}
	err := c.read()
	c.uc.SetReadDeadline(time.Time{})
	if errors.Is(err, os.ErrDeadlineExceeded) {
		c.woken.Store(false)
		return false, nil
	}
	if err != nil {
		c.err = err
		return false, err
	}
	return true, c.dispatchBuffered()
}

func (c *Conn) dispatchBuffered() error {
	for len(c.rbuf) >= headerSize {
		id := order.Uint32(c.rbuf)
		w := order.Uint32(c.rbuf[4:])
		size := int(w >> 16)
		opcode := uint16(w)
		if size < headerSize {
			c.err = fmt.Errorf("wayland: bad message size %d", size)
			return c.err
		}
		if len(c.rbuf) < size {
			break
		}
		d := Decoder{b: c.rbuf[headerSize:size], c: c}
		// Consume the message before running its handler, so a handler
		// that dispatches again (for example by calling Roundtrip) does
		// not see the same event a second time. Later reads append after
		// the body, so d stays valid for the duration of the handler.
		c.rbuf = c.rbuf[size:]
		if obj := c.objects[id]; obj != nil {
			if err := obj.Dispatch(opcode, &d); err != nil {
				c.err = err
				return err
			}
			if d.Err != nil {
				c.err = fmt.Errorf("wayland: event %d on object %d: %w", opcode, id, d.Err)
				return c.err
			}
		}
	}
	return c.err
}

// Roundtrip sends wl_display.sync and dispatches events until the server
// answers, so every request sent before it has been processed. Event
// handlers run while it waits. Errors are those of Dispatch, or of
// sending the request.
func (c *Conn) Roundtrip() error {
	done := false
	cb, err := c.display.Sync()
	if err != nil {
		return err
	}
	cb.OnDone = func(uint32) { done = true }
	for !done {
		if err := c.Dispatch(); err != nil {
			return err
		}
	}
	return nil
}

// Sync sends wl_display.sync: OnDone of the returned Callback runs when the
// server has processed every request sent before it. It is Roundtrip for a
// program that has its own Dispatch loop.
//
// Experimental: new in 0.6.
func (c *Conn) Sync() (*Callback, error) { return c.display.Sync() }

// Close closes the socket and any received file descriptors nobody
// claimed. Do not use the Conn or its objects afterwards.
func (c *Conn) Close() error {
	for _, fd := range c.rfds {
		syscall.Close(fd)
	}
	c.rfds = nil
	return c.uc.Close()
}

// ProtocolError is a fatal error sent by the compositor about one object
// (ObjectID, its protocol id) with an interface-specific Code and a
// Message for humans. Dispatch returns it; the connection is then
// unusable.
type ProtocolError struct {
	ObjectID uint32
	Code     uint32
	Message  string
}

// Error describes the protocol error the compositor reported.
func (e *ProtocolError) Error() string {
	return fmt.Sprintf("wayland: protocol error on object %d, code %d: %s", e.ObjectID, e.Code, e.Message)
}
