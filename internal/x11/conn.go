package x11

import (
	"errors"
	"fmt"
	"io"
	"math/bits"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/internal/peercred"
)

// ErrClosed is returned once the connection is closed or lost.
var ErrClosed = errors.New("x11: connection closed")

// Error is an X protocol error.
type Error struct {
	Code     uint8
	Seq      uint64
	BadValue uint32
	Major    uint8
	Minor    uint16
}

func (e *Error) Error() string {
	return fmt.Sprintf("x11: error %d (request %d.%d, value %#x)", e.Code, e.Major, e.Minor, e.BadValue)
}

// Visual is a visual type of a screen depth.
type Visual struct {
	ID                 uint32
	Class              uint8 // 4 is TrueColor
	BitsPerRGB         uint8
	RedMask, GreenMask uint32
	BlueMask           uint32
	Depth              uint8
}

// Screen is one screen from the connection setup.
type Screen struct {
	Root                   uint32
	DefaultColormap        uint32
	WhitePixel, BlackPixel uint32
	WidthPx, HeightPx      uint16
	WidthMM, HeightMM      uint16
	RootVisual             uint32
	RootDepth              uint8
	Visuals                []Visual
}

// Format is a pixmap format from the setup.
type Format struct{ Depth, BitsPerPixel, ScanlinePad uint8 }

// Setup is the server's connection setup reply.
type Setup struct {
	ProtocolMajor, ProtocolMinor uint16
	Vendor                       string
	ReleaseNumber                uint32
	ResourceIDBase, ResourceMask uint32
	MaxRequestLength             uint16 // 4-byte units
	ImageByteOrder               uint8  // 0 LSBFirst, 1 MSBFirst
	MinKeycode, MaxKeycode       uint8
	Formats                      []Format
	Screens                      []Screen
}

// Conn is a connection to an X server.
type Conn struct {
	Setup   *Setup
	Display Display

	nc       net.Conn
	uc       *net.UnixConn // nil over TCP
	out      []byte
	seq      uint64 // last request sent
	maxUnits uint32
	big      bool
	// idNext is the next of idsLeft free resource ids (NewID); idsAsked is
	// set once the first range, all of them, is there. idsGiven are the
	// latest ones given out, idGiven how many there were.
	idNext, idsLeft uint32
	idsAsked        bool
	idsGiven        [16]uint32
	idGiven         int
	syncing         bool // syncMark is syncing

	pkts    chan []byte
	readErr error // set by the reader before it closes pkts
	err     error // first fatal error seen by the owner
	wake    chan struct{}
	done    chan struct{} // closed by Close, so the reader can quit

	replies map[uint64][]byte
	errs    map[uint64]*Error // errors for requests someone waits on
	waiting map[uint64]bool   // sequence numbers whose replies or errors are wanted
	events  [][]byte
	// AsyncErrors counts errors nobody waited for; LastAsync is the last.
	AsyncErrors int
	LastAsync   *Error

	exts map[string]Extension
	// shapeInput: SHAPE 1.1 or later (input shapes) is there: 0 not
	// asked yet, 1 yes, -1 no (ClearInputShape).
	shapeInput int8
	// xkb is the same for XKEYBOARD, once UseExtension has been asked.
	xkb      int8
	closeOne sync.Once
}

// Extension is a QueryExtension answer.
type Extension struct {
	Present                             bool
	MajorOpcode, FirstEvent, FirstError uint8
}

// Dial connects to the display named by $DISPLAY.
func Dial() (*Conn, error) { return DialDisplay(os.Getenv("DISPLAY")) }

// DialDisplay connects to the named display and authenticates with the
// MIT-MAGIC-COOKIE-1 from the user's Xauthority file, if there is one.
//
// The cookie opens the user's X server, so it is sent only where the
// display says the server is (security audit finding X1, issue #79):
//
//   - A local display (":N", "unix:N") connects to the file-system
//     socket /tmp/.X11-unix/XN. If that fails, the Linux abstract socket
//     of the same name is tried, but only kept when its peer runs as
//     this user or as root (SO_PEERCRED): any local user can bind an
//     abstract name the real server doesn't hold. Unlike Xlib and xcb,
//     a local display never falls back to TCP on localhost, where any
//     local user can listen on port 6000+N.
//   - TCP is used only when the display names a host ("host:N",
//     "localhost:N") or the tcp protocol ("tcp/localhost:N"). For a
//     loopback host the FamilyLocal cookie is sent, as Xlib does.
//
// The file-system socket's peer is not checked. /tmp/.X11-unix is mode
// 1777, but with its sticky bit another user can only create XN while
// no server holds it, so a squatter gets the cookie of a display that is
// no longer running. A uid check there would refuse X servers that work
// today: the user's server seen from `sudo -u` another user or from a
// container whose user differs from the host's, and a root Xorg seen
// from inside a user namespace (Flatpak), where it shows as the overflow
// uid. The abstract socket is checked because its name stays open to
// anyone whenever the server listens only on the file.
func DialDisplay(name string) (*Conn, error) {
	d, err := ParseDisplay(name)
	if err != nil {
		return nil, err
	}
	var nc net.Conn
	if d.Local() {
		nc, err = dialLocal(d)
	} else {
		nc, err = net.DialTimeout("tcp", d.TCPAddr(), 5*time.Second)
	}
	if err != nil {
		return nil, fmt.Errorf("x11: connect to %q: %w", name, err)
	}
	name0, data := authFor(d, nc)
	c, err := newConn(nc, d, name0, data)
	if err != nil {
		nc.Close()
		return nil, err
	}
	return c, nil
}

// checkAbstractPeer decides whether the server behind an abstract socket
// may be sent the cookie: it must run as this user or as root. Tests
// replace it.
var checkAbstractPeer = func(c *net.UnixConn) error { return peercred.Check(c, true) }

// dialLocal connects to a local display's unix socket (see DialDisplay).
// It never uses TCP.
func dialLocal(d Display) (net.Conn, error) {
	var errs []error
	for _, p := range d.SocketPaths() {
		nc, err := net.DialTimeout("unix", p, 5*time.Second)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if p[0] == '@' {
			uc, _ := nc.(*net.UnixConn)
			if uc == nil {
				err = errors.New("not a unix connection")
			} else {
				err = checkAbstractPeer(uc)
			}
			if err != nil {
				nc.Close()
				errs = append(errs, fmt.Errorf("abstract socket %s refused: %w", p, err))
				continue
			}
		}
		return nc, nil
	}
	if d.Protocol == "" {
		errs = append(errs, errors.New("a local display is not tried over TCP; name the host (localhost:N or tcp/localhost:N) to use TCP"))
	}
	return nil, errors.Join(errs...)
}

// newConn does the setup handshake on nc and starts the reader.
func newConn(nc net.Conn, d Display, authName string, authData []byte) (*Conn, error) {
	var e enc
	e.u8('l')
	e.u8(0)
	e.u16(11)
	e.u16(0)
	e.u16(uint16(len(authName)))
	e.u16(uint16(len(authData)))
	e.u16(0)
	e.bytes([]byte(authName))
	e.bytes(authData)
	nc.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := nc.Write(e); err != nil {
		return nil, fmt.Errorf("x11: setup: %w", err)
	}
	hdr := make([]byte, 8)
	if _, err := io.ReadFull(nc, hdr); err != nil {
		return nil, fmt.Errorf("x11: setup: %w", err)
	}
	body := make([]byte, 4*int(le.Uint16(hdr[6:])))
	if _, err := io.ReadFull(nc, body); err != nil {
		return nil, fmt.Errorf("x11: setup: %w", err)
	}
	nc.SetDeadline(time.Time{})
	s, err := parseSetup(hdr, body)
	if err != nil {
		return nil, err
	}
	c := &Conn{
		Setup: s, Display: d, nc: nc,
		maxUnits: uint32(s.MaxRequestLength),
		pkts:     make(chan []byte, 512),
		wake:     make(chan struct{}, 1),
		done:     make(chan struct{}),
		replies:  map[uint64][]byte{}, errs: map[uint64]*Error{}, waiting: map[uint64]bool{},
		exts: map[string]Extension{},
	}
	c.uc, _ = nc.(*net.UnixConn)
	if d.Screen >= len(s.Screens) {
		nc.Close()
		return nil, fmt.Errorf("x11: no screen %d", d.Screen)
	}
	go c.read()
	return c, nil
}

// parseSetup decodes the setup reply: hdr is its first 8 bytes.
func parseSetup(hdr, b []byte) (*Setup, error) {
	switch hdr[0] {
	case 0:
		n := int(hdr[1])
		return nil, fmt.Errorf("x11: server refused the connection: %s", trimStr(b, n))
	case 2:
		return nil, fmt.Errorf("x11: server wants more authentication: %s", trimStr(b, len(b)))
	case 1:
	default:
		return nil, fmt.Errorf("x11: bad setup reply %d", hdr[0])
	}
	if len(b) < 32 {
		return nil, errors.New("x11: short setup reply")
	}
	s := &Setup{
		ProtocolMajor: le.Uint16(hdr[2:]), ProtocolMinor: le.Uint16(hdr[4:]),
		ReleaseNumber:  le.Uint32(b[0:]),
		ResourceIDBase: le.Uint32(b[4:]), ResourceMask: le.Uint32(b[8:]),
		MaxRequestLength: le.Uint16(b[18:]),
		ImageByteOrder:   b[22],
		MinKeycode:       b[26], MaxKeycode: b[27],
	}
	vlen := int(le.Uint16(b[16:]))
	nScreens, nFormats := int(b[20]), int(b[21])
	p := 32
	if p+vlen > len(b) {
		return nil, errors.New("x11: short setup reply")
	}
	s.Vendor = string(b[p : p+vlen])
	p += vlen + pad4(vlen)
	for range nFormats {
		if p+8 > len(b) {
			return nil, errors.New("x11: short setup reply")
		}
		s.Formats = append(s.Formats, Format{b[p], b[p+1], b[p+2]})
		p += 8
	}
	for range nScreens {
		if p+40 > len(b) {
			return nil, errors.New("x11: short setup reply")
		}
		sc := Screen{
			Root: le.Uint32(b[p:]), DefaultColormap: le.Uint32(b[p+4:]),
			WhitePixel: le.Uint32(b[p+8:]), BlackPixel: le.Uint32(b[p+12:]),
			WidthPx: le.Uint16(b[p+20:]), HeightPx: le.Uint16(b[p+22:]),
			WidthMM: le.Uint16(b[p+24:]), HeightMM: le.Uint16(b[p+26:]),
			RootVisual: le.Uint32(b[p+32:]), RootDepth: b[p+38],
		}
		nDepths := int(b[p+39])
		p += 40
		for range nDepths {
			if p+8 > len(b) {
				return nil, errors.New("x11: short setup reply")
			}
			depth, nv := b[p], int(le.Uint16(b[p+2:]))
			p += 8
			for range nv {
				if p+24 > len(b) {
					return nil, errors.New("x11: short setup reply")
				}
				sc.Visuals = append(sc.Visuals, Visual{
					ID: le.Uint32(b[p:]), Class: b[p+4], BitsPerRGB: b[p+5],
					RedMask: le.Uint32(b[p+8:]), GreenMask: le.Uint32(b[p+12:]), BlueMask: le.Uint32(b[p+16:]),
					Depth: depth,
				})
				p += 24
			}
		}
		s.Screens = append(s.Screens, sc)
	}
	return s, nil
}

func trimStr(b []byte, n int) string {
	if n > len(b) {
		n = len(b)
	}
	return string(b[:n])
}

// Screen returns the screen named by the display.
func (c *Conn) Screen() *Screen { return &c.Setup.Screens[c.Display.Screen] }

// FindVisual returns the screen's visual with that id.
func (s *Screen) FindVisual(id uint32) (Visual, bool) {
	for _, v := range s.Visuals {
		if v.ID == id {
			return v, true
		}
	}
	return Visual{}, false
}

// IsUnix reports whether the connection is a unix socket, over which file
// descriptors (and so MIT-SHM AttachFd) can be passed.
func (c *Conn) IsUnix() bool { return c.uc != nil }

// read runs on its own goroutine and hands whole packets to the owner.
func (c *Conn) read() {
	defer close(c.pkts)
	for {
		hdr := make([]byte, 32)
		if _, err := io.ReadFull(c.nc, hdr); err != nil {
			c.readErr = err
			return
		}
		n, ok := packetLen(hdr)
		if !ok {
			c.readErr = fmt.Errorf("server sent a packet of %d units, past the %d-byte limit", le.Uint32(hdr[4:]), maxPacket)
			return
		}
		pkt := hdr
		if n > 32 {
			pkt = make([]byte, n)
			copy(pkt, hdr)
			if _, err := io.ReadFull(c.nc, pkt[32:]); err != nil {
				c.readErr = err
				return
			}
		}
		select {
		case c.pkts <- pkt:
		case <-c.done:
			return
		}
	}
}

// NewID allocates a resource id. The ids of a connection are few enough
// (2 million) for a program that runs for weeks to use up, with some for
// each menu, tooltip and resize: from then on the server says which ones
// are free again (XC-MISC), as it does for Xlib and xcb.
func (c *Conn) NewID() (uint32, error) {
	m := c.Setup.ResourceMask
	step := m & -m
	if !c.idsAsked && c.idsLeft == 0 {
		c.idsAsked = true
		c.idNext, c.idsLeft = c.Setup.ResourceIDBase|step, m>>bits.TrailingZeros32(m)
	}
	for asked := false; ; {
		if c.idsLeft == 0 {
			if asked { // the server has only the ids in idsGiven
				return 0, errOutOfIDs
			}
			asked = true
			if err := c.freeIDs(); err != nil {
				return 0, err
			}
		}
		id := c.idNext
		c.idNext += step
		c.idsLeft--
		if slices.Contains(c.idsGiven[:], id) {
			continue
		}
		c.idsGiven[c.idGiven%len(c.idsGiven)] = id
		c.idGiven++
		return id, nil
	}
}

var errOutOfIDs = errors.New("x11: out of resource ids")

// freeIDs asks the server for a range of ids that are not in use. The
// server does not know of ids that NewID gave out and nothing was made
// with yet: idsGiven holds the latest ones, which NewID passes over.
func (c *Conn) freeIDs() error {
	x, err := c.QueryExtension("XC-MISC")
	if err != nil {
		return err
	}
	if !x.Present {
		return errOutOfIDs
	}
	ck, err := c.sendReply(x.MajorOpcode, 1, nil) // XCMiscGetXIDRange
	if err != nil {
		return err
	}
	r, err := c.reply(ck)
	if err != nil {
		return err
	}
	start, n := le.Uint32(r[8:]), le.Uint32(r[12:])
	// With none left the server answers with one id, 0.
	if n == 0 || start&^c.Setup.ResourceMask != c.Setup.ResourceIDBase || start == c.Setup.ResourceIDBase {
		return errOutOfIDs
	}
	c.idNext, c.idsLeft = start, n
	return nil
}

// Err returns the error that ended the connection, if any.
func (c *Conn) Err() error { return c.err }

func (c *Conn) fail(err error) error {
	if c.err == nil {
		c.err = err
	}
	return c.err
}

// MaxRequestBytes returns the longest request the server accepts.
func (c *Conn) MaxRequestBytes() int { return int(min(c.maxUnits, 1<<26)) * 4 }

// send queues a request. The body must be padded to four bytes. It
// returns the request's sequence number.
func (c *Conn) send(op, data byte, body []byte) (uint64, error) {
	if c.err != nil {
		return 0, c.err
	}
	req, ok := frame(op, data, body, c.maxUnits, c.big)
	if !ok {
		return 0, fmt.Errorf("x11: request %d of %d bytes is too long", op, len(body)+4)
	}
	if err := c.syncMark(); err != nil {
		return 0, err
	}
	c.out = append(c.out, req...)
	return c.sent()
}

// syncMark is called before a request is queued. Every 64k requests it
// syncs, so that 16-bit sequence numbers from the server can still be
// widened unambiguously. The sync's own request takes the mark number
// (0xff00 mod 65536), so the caller's request never does: if it did and
// had a reply, the sync would read that reply before the caller had
// marked it as wanted, and drop it.
func (c *Conn) syncMark() error {
	if c.syncing || (c.seq+1)&0xffff != 0xff00 {
		return nil
	}
	c.syncing = true
	defer func() { c.syncing = false }()
	return c.Sync()
}

// sent counts a request queued in c.out.
func (c *Conn) sent() (uint64, error) {
	c.seq++
	if len(c.out) > 1<<16 {
		if err := c.Flush(); err != nil {
			return 0, err
		}
	}
	return c.seq, nil
}

// Flush writes queued requests.
//
// The write has no deadline. The reader goroutine keeps draining the
// socket into a 512-packet channel, so a server that is flooding events
// and has stopped reading could stall both sides once that channel is
// full; Xorg and Xwayland always read, so this is left as is.
func (c *Conn) Flush() error {
	if c.err != nil {
		return c.err
	}
	if len(c.out) == 0 {
		return nil
	}
	_, err := c.nc.Write(c.out)
	c.out = c.out[:0]
	if err != nil {
		return c.fail(fmt.Errorf("x11: write: %w", err))
	}
	return nil
}

// handle files a packet from the server.
func (c *Conn) handle(p []byte) {
	switch p[0] {
	case 0:
		e := &Error{Code: p[1], Seq: widenSeq(c.seq, le.Uint16(p[2:])), BadValue: le.Uint32(p[4:]),
			Minor: le.Uint16(p[8:]), Major: p[10]}
		if c.waiting[e.Seq] {
			c.errs[e.Seq] = e
			delete(c.waiting, e.Seq)
			return
		}
		c.AsyncErrors++
		c.LastAsync = e
	case 1:
		s := widenSeq(c.seq, le.Uint16(p[2:]))
		if c.waiting[s] {
			c.replies[s] = p
			delete(c.waiting, s)
		}
	default:
		c.events = append(c.events, p)
	}
}

// next takes one packet, waiting for it. It returns the fatal error once
// the connection is gone.
func (c *Conn) next() error {
	p, ok := <-c.pkts
	if !ok {
		return c.lost()
	}
	c.handle(p)
	return nil
}

func (c *Conn) lost() error {
	err := c.readErr
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return c.fail(ErrClosed)
	}
	return c.fail(fmt.Errorf("x11: read: %w", err))
}

// cookie is a request whose reply (or error) is wanted.
type cookie uint64

func (c *Conn) sendReply(op, data byte, body []byte) (cookie, error) {
	s, err := c.send(op, data, body)
	if err != nil {
		return 0, err
	}
	c.waiting[s] = true
	return cookie(s), nil
}

// reply waits for the reply to ck.
func (c *Conn) reply(ck cookie) ([]byte, error) {
	s := uint64(ck)
	if err := c.Flush(); err != nil {
		return nil, err
	}
	for {
		if r, ok := c.replies[s]; ok {
			delete(c.replies, s)
			return r, nil
		}
		if e, ok := c.errs[s]; ok {
			delete(c.errs, s)
			return nil, e
		}
		if err := c.next(); err != nil {
			delete(c.waiting, s)
			return nil, err
		}
	}
}

// Sync waits until the server has handled every request sent so far.
func (c *Conn) Sync() error {
	ck, err := c.sendReply(opGetInputFocus, 0, nil)
	if err != nil {
		return err
	}
	_, err = c.reply(ck)
	return err
}

// check reports the error, if any, of the void request seq, which is in
// waiting.
func (c *Conn) check(seq uint64) error {
	if err := c.Sync(); err != nil {
		return err
	}
	if e, ok := c.errs[seq]; ok {
		delete(c.errs, seq)
		return e
	}
	delete(c.waiting, seq)
	return nil
}

// checked sends a void request and waits to learn whether it failed.
func (c *Conn) checked(seq uint64, err error) error {
	if err != nil {
		return err
	}
	c.waiting[seq] = true
	return c.check(seq)
}

// Fence is a request whose reply marks a point in the request stream.
type Fence struct{ seq uint64 }

// NewFence sends a request with a reply, so the caller can later learn
// (Done) that the server has handled everything sent before it.
func (c *Conn) NewFence() (Fence, error) {
	ck, err := c.sendReply(opGetInputFocus, 0, nil)
	return Fence{uint64(ck)}, err
}

// Done reports whether the fence's reply has arrived; it does not wait.
// Once it has reported true, the fence is spent.
func (c *Conn) Done(f Fence) bool {
	if _, ok := c.replies[f.seq]; ok {
		delete(c.replies, f.seq)
		return true
	}
	if _, ok := c.errs[f.seq]; ok {
		delete(c.errs, f.seq)
		return true
	}
	return !c.waiting[f.seq]
}

// Forget drops a fence that will not be asked about again.
func (c *Conn) Forget(f Fence) {
	delete(c.waiting, f.seq)
	delete(c.replies, f.seq)
	delete(c.errs, f.seq)
}

// Events returns and clears the queued events. Each is the raw packet;
// decode it with the Event* helpers.
func (c *Conn) Events() [][]byte {
	ev := c.events
	c.events = nil
	return ev
}

// Pending reports whether events are queued.
func (c *Conn) Pending() bool { return len(c.events) > 0 }

// Wait flushes, then takes every packet that has arrived, waiting up to
// timeout (negative: indefinitely, zero: not at all) for the first one.
// It returns early, with no error, when Wake is called.
func (c *Conn) Wait(timeout time.Duration) error {
	if err := c.Flush(); err != nil {
		return err
	}
	if len(c.events) == 0 && timeout != 0 {
		var tc <-chan time.Time
		if timeout > 0 {
			t := time.NewTimer(timeout)
			defer t.Stop()
			tc = t.C
		}
		select {
		case p, ok := <-c.pkts:
			if !ok {
				return c.lost()
			}
			c.handle(p)
		case <-c.wake:
		case <-tc:
		}
	}
	for {
		select {
		case p, ok := <-c.pkts:
			if !ok {
				return c.lost()
			}
			c.handle(p)
		default:
			return nil
		}
	}
}

// ErrTimeout is returned by WaitEvent when its deadline passes.
var ErrTimeout = errors.New("x11: timed out waiting for an event")

// WaitEvent flushes, then offers each queued event, oldest first, to f,
// reading more from the server until f says stop or the deadline
// passes (ErrTimeout). Events f takes leave the queue; the others stay,
// in order, for Events. f may send requests but must not wait for
// replies or events. A request f sends may still run a Sync (every 64k
// requests); that is safe, because a reply wait only appends to c.events
// and WaitEvent reads the slice again after each call to f. An event f
// did not take is offered again by the next WaitEvent.
func (c *Conn) WaitEvent(deadline time.Time, f func(ev []byte) (take, stop bool)) error {
	i := 0
	for {
		for i < len(c.events) {
			take, stop := f(c.events[i])
			if take {
				c.events = append(c.events[:i], c.events[i+1:]...)
			} else {
				i++
			}
			if stop {
				return c.Flush()
			}
		}
		if err := c.Flush(); err != nil {
			return err
		}
		d := time.Until(deadline)
		if d <= 0 {
			return ErrTimeout
		}
		t := time.NewTimer(d)
		select {
		case p, ok := <-c.pkts:
			t.Stop()
			if !ok {
				return c.lost()
			}
			c.handle(p)
		case <-t.C:
			return ErrTimeout
		}
	}
}

// EventSeq returns the full sequence number of an event: that of the
// last request the server had handled when it generated it.
func (c *Conn) EventSeq(ev []byte) uint64 { return widenSeq(c.seq, le.Uint16(ev[2:])) }

// LastSeq returns the sequence number of the last request queued.
func (c *Conn) LastSeq() uint64 { return c.seq }

// Wake ends a Wait early. It may be called from any goroutine.
func (c *Conn) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// Abort closes the socket, so a request waiting on the server returns
// ErrClosed. Unlike Close it may be called from any goroutine; the
// goroutine that uses the connection still calls Close.
func (c *Conn) Abort() { c.nc.Close() }

// Close closes the connection.
func (c *Conn) Close() error {
	c.closeOne.Do(func() {
		c.Flush()
		close(c.done)
		c.nc.Close()
		c.fail(ErrClosed)
	})
	return nil
}
