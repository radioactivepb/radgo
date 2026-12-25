// Package dbus is a small D-Bus implementation for the session and
// system buses: authentication, method calls, signals, exported objects
// and the full type system (see Decoder.Value for the Go types each
// D-Bus type maps to). It is meant for the jobs desktop programs need
// (notifications, portals, tray icons, BlueZ, UPower, accessibility)
// without a large library.
//
// Most programs use a Client, which owns a connection and runs a reader
// goroutine:
//
//	bus, err := dbus.SessionClientContext(ctx) // or dbus.SystemClientContext(ctx)
//	vs, err := bus.Call(ctx, dest, path, iface, "Method", "su", "arg", uint32(1))
//	stop, err := bus.Subscribe(ctx, dbus.Match{Sender: dest, Member: "Changed"}, handler)
//	bus.Export("/my/object", "my.Interface", &dbus.Interface{...})
//
// Errors from the other side come back as *CallError; NoService reports
// whether the service or method is missing. Conn is the lower layer: one
// connection whose messages the caller reads itself with Read, building
// bodies by hand with Msg and reading them with Decoder.
//
// File descriptors (type h) pass over Unix sockets as *os.File values.
//
// Conn.PeerUID, which checks that a bus belongs to the current user, works
// on Linux only; elsewhere it returns an error matching errors.ErrUnsupported.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package dbus

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Conn is a connection to a bus: the session or system bus, or any
// address DialAddr takes. Calls and reads may happen on different
// goroutines, but each on one at a time.
type Conn struct {
	conn   net.Conn
	r      *bufio.Reader
	fds    *fdQueue   // descriptors received, not yet given to a message
	unixFD bool       // the bus agreed to pass file descriptors
	wmu    sync.Mutex // sends may come from several goroutines
	serial uint32
	// Name is the connection's unique bus name, as Hello gave it.
	Name string
	// MaxMessage bounds, in bytes, the body and the header-field array
	// of a message Read accepts; Read skips a larger message (see
	// TooLargeError). Zero means DefaultMaxMessage (1 MiB); a negative
	// value means no limit but the protocol's (ProtocolMaxMessage, 128
	// MiB for the whole message); a value from 1 to 4095 counts as
	// 4096, the size of Conn's read buffer, so that skipping a message
	// never closes file descriptors sent with the next one. Set it
	// before the first Read, or before NewClient.
	MaxMessage int
}

// SessionBusAddress returns where the session bus listens.
func SessionBusAddress() (network, addr string, err error) {
	a := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if a == "" {
		if rt := os.Getenv("XDG_RUNTIME_DIR"); rt != "" {
			return "unix", rt + "/bus", nil
		}
		return "", "", errors.New("dbus: no session bus")
	}
	return ParseAddress(a)
}

// ParseAddress reads a D-Bus server address (unix:path=... or
// unix:abstract=...) into something net.Dial takes.
func ParseAddress(a string) (network, addr string, err error) {
	// Several addresses may be listed, separated by semicolons.
	for _, one := range strings.Split(a, ";") {
		kind, rest, ok := strings.Cut(one, ":")
		if !ok || kind != "unix" {
			continue
		}
		for _, kv := range strings.Split(rest, ",") {
			k, v, _ := strings.Cut(kv, "=")
			switch k {
			case "path":
				return "unix", unescape(v), nil
			case "abstract":
				return "unix", "@" + unescape(v), nil
			}
		}
	}
	return "", "", fmt.Errorf("dbus: unsupported bus address %q", a)
}

// unescape undoes D-Bus address escaping (%xx).
func unescape(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Dial connects to the session bus and says Hello. The caller must keep
// reading (Read, or Drain) so the bus never finds it not reading.
func Dial() (*Conn, error) {
	network, addr, err := SessionBusAddress()
	if err != nil {
		return nil, err
	}
	return DialAddr(network, addr)
}

// DialAddr connects to the bus at addr (see ParseAddress) and says Hello.
// Connecting and the handshake together are bounded by 2 seconds; use
// DialContext to choose the bound or to cancel.
func DialAddr(network, addr string) (*Conn, error) {
	return DialContext(context.Background(), network, addr)
}

// defaultDialTimeout bounds the connect and handshake when the context
// has no deadline.
const defaultDialTimeout = 2 * time.Second

// DialContext connects to the bus at addr (see ParseAddress) and says
// Hello. ctx bounds connecting and the handshake: when it is cancelled or
// its deadline passes, DialContext returns an error wrapping ctx.Err().
// If ctx has no deadline, the 2 second default of DialAddr applies. Once
// DialContext returns, ctx no longer affects the connection.
func DialContext(ctx context.Context, network, addr string) (*Conn, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultDialTimeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("dbus: dial: %w", err)
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, network, addr)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil && !errors.Is(err, cerr) {
			return nil, fmt.Errorf("dbus: dial: %w: %w", cerr, err)
		}
		return nil, err
	}
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	// Cancelling ctx interrupts a handshake blocked in a read or write.
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	c, err := handshake(conn)
	if !stop() && err == nil {
		// ctx ended as the handshake finished: the socket's deadline may
		// have been moved into the past, so the connection is unusable.
		c.Close()
		err = ctx.Err()
	}
	if err != nil {
		cerr := ctx.Err()
		if cerr == nil && errors.Is(err, os.ErrDeadlineExceeded) {
			// The socket's deadline is ctx's, and can fire just before
			// ctx records it.
			cerr = context.DeadlineExceeded
		}
		if cerr != nil {
			if errors.Is(err, cerr) {
				return nil, fmt.Errorf("dbus: dial: %w", cerr)
			}
			return nil, fmt.Errorf("dbus: dial: %w: %w", cerr, err)
		}
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return c, nil
}

// handshake authenticates on conn and says Hello. On error it has closed
// conn. It leaves conn's deadline as it found it.
func handshake(conn net.Conn) (*Conn, error) {
	uid := hex.EncodeToString([]byte(strconv.Itoa(os.Getuid())))
	if _, err := conn.Write([]byte("\x00AUTH EXTERNAL " + uid + "\r\n")); err != nil {
		conn.Close()
		return nil, err
	}
	q := &fdQueue{}
	r := bufio.NewReaderSize(newFDReader(conn, q), readBuffer)
	line, err := r.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("dbus: authentication failed: %q %w", strings.TrimSpace(line), err)
	}
	if !strings.HasPrefix(line, "OK ") {
		conn.Close()
		return nil, fmt.Errorf("dbus: authentication failed: %q", strings.TrimSpace(line))
	}
	c := &Conn{conn: conn, r: r, fds: q}
	if canPassFDs(conn) {
		if _, err := conn.Write([]byte("NEGOTIATE_UNIX_FD\r\n")); err != nil {
			conn.Close()
			return nil, err
		}
		line, err := r.ReadString('\n')
		if err != nil {
			conn.Close()
			return nil, err
		}
		c.unixFD = strings.HasPrefix(line, "AGREE_UNIX_FD")
	}
	if _, err := conn.Write([]byte("BEGIN\r\n")); err != nil {
		conn.Close()
		return nil, err
	}
	// Every connection must say Hello first; the reply is our unique name.
	hello, err := c.Call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "Hello", "", nil, false)
	if err != nil {
		conn.Close()
		return nil, err
	}
	for c.Name == "" {
		m, err := c.Read()
		if err != nil {
			conn.Close()
			return nil, err
		}
		if m.Type == MethodReturn && m.ReplySerial == hello {
			c.Name = m.Decoder().Str()
			if c.Name == "" {
				c.Name = "?"
			}
		}
	}
	return c, nil
}

// Close closes the connection and any received file descriptors not yet
// given to a message. It returns the error from closing the socket.
// *Conn is an io.Closer.
func (c *Conn) Close() error {
	err := c.conn.Close()
	c.fds.closeAll()
	return err
}

// CanPassFiles reports whether the bus agreed to pass file descriptors.
func (c *Conn) CanPassFiles() bool { return c.unixFD }

// Drain reads and drops everything the bus sends, until the connection
// closes. For connections that only send.
func (c *Conn) Drain() { io.Copy(io.Discard, c.r) }

// Call sends a method call with the body sig, written by body (aligned as
// if it started at offset 0, which it does since the header ends on an
// 8-byte boundary). It returns the call's serial, to match its reply.
func (c *Conn) Call(dest, path, iface, member, sig string, body func(*Msg), noReply bool) (uint32, error) {
	return c.call(dest, path, iface, member, sig, body, noReply, nil)
}

// call is Call with a hook that gets the serial before the message is
// written, so the reply's waiter can be registered without holding a
// lock across the write. An error from it cancels the send.
func (c *Conn) call(dest, path, iface, member, sig string, body func(*Msg), noReply bool, serial func(uint32) error) (uint32, error) {
	flags := byte(0)
	if noReply {
		flags |= 1
	}
	return c.sendThen(MethodCall, flags, func(field func(byte, string, any)) {
		field(1, "o", path)
		field(2, "s", iface)
		field(3, "s", member)
		field(6, "s", dest)
	}, sig, body, serial)
}

// Reply answers the method call m.
func (c *Conn) Reply(m *Message, sig string, body func(*Msg)) error {
	_, err := c.send(MethodReturn, 1, func(field func(byte, string, any)) {
		field(5, "u", m.Serial)
		if m.Sender != "" {
			field(6, "s", m.Sender)
		}
	}, sig, body)
	return err
}

// Emit sends a signal.
func (c *Conn) Emit(path, iface, member, sig string, body func(*Msg)) error {
	_, err := c.send(Signal, 1, func(field func(byte, string, any)) {
		field(1, "o", path)
		field(2, "s", iface)
		field(3, "s", member)
	}, sig, body)
	return err
}

// AddMatch asks the bus for the signals that match rule.
func (c *Conn) AddMatch(rule string) error {
	_, err := c.Call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s",
		func(m *Msg) { m.Str(rule) }, true)
	return err
}

// ReplyError answers the method call m with the error name.
func (c *Conn) ReplyError(m *Message, name string) error {
	_, err := c.send(Error, 1, func(field func(byte, string, any)) {
		field(4, "s", name)
		field(5, "u", m.Serial)
		if m.Sender != "" {
			field(6, "s", m.Sender)
		}
	}, "", nil)
	return err
}

func (c *Conn) send(typ, flags byte, fields func(field func(code byte, typ string, val any)), sig string, body func(*Msg)) (uint32, error) {
	return c.sendThen(typ, flags, fields, sig, body, nil)
}

func (c *Conn) sendThen(typ, flags byte, fields func(field func(code byte, typ string, val any)), sig string, body func(*Msg), serial func(uint32) error) (uint32, error) {
	var bm Msg
	if body != nil {
		body(&bm)
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.serial++
	var h Msg
	h.Byte('l')
	h.Byte(typ)
	h.Byte(flags)
	h.Byte(1) // protocol version
	h.U32(uint32(len(bm.b)))
	h.U32(c.serial)
	field := func(code byte, typ string, val any) {
		h.Align(8)
		h.Byte(code)
		h.Sig(typ)
		switch v := val.(type) {
		case uint32:
			h.U32(v)
		case string:
			if typ == "g" {
				h.Sig(v)
			} else {
				h.Str(v)
			}
		}
	}
	if len(bm.fds) > 0 && !c.unixFD {
		return 0, errors.New("dbus: the connection can't pass file descriptors")
	}
	h.Array(8, func() {
		fields(field)
		if sig != "" {
			field(8, "g", sig)
		}
		if len(bm.fds) > 0 {
			field(9, "u", uint32(len(bm.fds)))
		}
	})
	h.Align(8)
	if serial != nil {
		if err := serial(c.serial); err != nil {
			return 0, err
		}
	}
	if len(bm.fds) > 0 {
		err := writeWithFDs(c.conn, append(h.b, bm.b...), bm.fds)
		// The descriptor numbers are only good while the files are open.
		// Without this a file the caller no longer uses could be collected
		// and closed before the write, and the number, by then reused,
		// would send some other file of this process to the peer.
		runtime.KeepAlive(bm.files)
		return c.serial, err
	}
	_, err := c.conn.Write(append(h.b, bm.b...))
	return c.serial, err
}

// Msg builds D-Bus wire data, little endian, with alignment counted from
// its start. Files given as values of type h are passed along with the
// message.
type Msg struct {
	b     []byte
	fds   []int
	files []*os.File // the files behind fds, kept alive until they are sent
}

// fileFD returns f's descriptor without the side effect of f.Fd, which
// puts the caller's file into blocking mode.
func fileFD(f *os.File) (int, error) {
	rc, err := f.SyscallConn()
	if err != nil {
		return 0, err
	}
	fd := -1
	if err := rc.Control(func(p uintptr) { fd = int(p) }); err != nil {
		return 0, err
	}
	return fd, nil
}

// Align pads to a multiple of n.
func (m *Msg) Align(n int) {
	for len(m.b)%n != 0 {
		m.b = append(m.b, 0)
	}
}

// Byte appends a byte.
func (m *Msg) Byte(v byte) { m.b = append(m.b, v) }

// U32 appends a uint32 (or, with the same bits, an int32).
func (m *Msg) U32(v uint32) {
	m.Align(4)
	m.b = binary.LittleEndian.AppendUint32(m.b, v)
}

// U64 appends a uint64 (or the bits of a double).
func (m *Msg) U64(v uint64) {
	m.Align(8)
	m.b = binary.LittleEndian.AppendUint64(m.b, v)
}

// Str appends a string (or object path). A D-Bus string is valid UTF-8
// without NUL bytes, and the bus disconnects a client that sends another:
// Str replaces invalid UTF-8 with U+FFFD and drops NULs.
func (m *Msg) Str(s string) {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	m.U32(uint32(len(s)))
	m.b = append(m.b, s...)
	m.b = append(m.b, 0)
}

// Sig appends a signature.
func (m *Msg) Sig(s string) {
	m.b = append(m.b, byte(len(s)))
	m.b = append(m.b, s...)
	m.b = append(m.b, 0)
}

// Array appends an array whose elements align to elemAlign, filled by f.
func (m *Msg) Array(elemAlign int, f func()) {
	m.U32(0)
	at := len(m.b) - 4
	m.Align(elemAlign)
	start := len(m.b)
	f()
	binary.LittleEndian.PutUint32(m.b[at:], uint32(len(m.b)-start))
}

// Message types, the values of Message.Type. Error is the type of an
// error reply message, not a Go error.
const (
	MethodCall   = 1
	MethodReturn = 2
	Error        = 3
	Signal       = 4
)

// FlagNoReply marks a method call whose caller wants no reply.
const FlagNoReply = 1

// Message is a message read from the bus.
type Message struct {
	Type                     byte
	Flags                    byte // FlagNoReply and others
	Serial, ReplySerial      uint32
	Path, Iface, Member, Sig string
	Sender                   string
	ErrorName                string // for Error messages
	Body                     []byte
	// Files holds the file descriptors that came with the message; values
	// of type h index into it. Values replaces those indexes with the
	// files themselves. The receiver owns them and should close them.
	Files     []*os.File
	bigEndian bool
	err       error // for a reply too large to read, given to its call
}

// Limits on the messages Read accepts, in bytes.
const (
	// DefaultMaxMessage is the default Conn.MaxMessage: 1 MiB.
	DefaultMaxMessage = 1 << 20
	// ProtocolMaxMessage is the D-Bus specification's limit on a whole
	// message (header, header fields, padding and body): 128 MiB.
	ProtocolMaxMessage = 1 << 27
	// minMaxMessage is the smallest limit Conn.MaxMessage sets. It is
	// the size of Conn's read buffer, so a message skipped for its
	// header fields (whose descriptors Read cannot count, and so closes
	// all that are queued) is longer than one buffered read, and the
	// next message's descriptors cannot have arrived yet.
	minMaxMessage = readBuffer
	// readBuffer is the size of Conn's read buffer.
	readBuffer = 4096
	// maxFields is the specification's limit on an array, here the
	// header fields: 64 MiB.
	maxFields = 1 << 26
)

// ErrTooLarge is wrapped by the error Read returns for a message over
// Conn.MaxMessage (a *TooLargeError), and so by the error a Client call
// returns when its reply is over that limit.
var ErrTooLarge = errors.New("dbus: message too large")

// TooLargeError reports a message that Read read and dropped because its
// body or its header fields are over Conn.MaxMessage. The connection is
// still usable: Read may be called again. It wraps ErrTooLarge.
type TooLargeError struct {
	// Header is the skipped message without its body: Type, Flags and
	// Serial, and, when the header fields were within the limit, the
	// fields (Path, Member, ReplySerial, Sender and the others). Files
	// that came with the message have been closed.
	Header *Message
	// Size is the message's length in bytes, as its header gave it.
	Size int64
	// fields reports whether Header has the header fields.
	fields bool
}

// Error gives the message's size.
func (e *TooLargeError) Error() string {
	return fmt.Sprintf("dbus: message too large (%d bytes)", e.Size)
}

// Unwrap returns ErrTooLarge.
func (e *TooLargeError) Unwrap() error { return ErrTooLarge }

// Read reads the next message. A message whose body or header fields
// are over Conn.MaxMessage (1 MiB by default) is read and dropped, and
// Read returns a *TooLargeError; the connection can still be read. Treat
// any other error, such as a message over the protocol's own limit of
// 128 MiB or a malformed one, as the end of the connection, as Client
// does.
func (c *Conn) Read() (*Message, error) {
	var fixed [16]byte
	if _, err := io.ReadFull(c.r, fixed[:]); err != nil {
		return nil, err
	}
	var bo binary.ByteOrder = binary.LittleEndian
	switch fixed[0] {
	case 'l':
	case 'B':
		bo = binary.BigEndian
	default:
		return nil, fmt.Errorf("dbus: bad endianness %q", fixed[0])
	}
	bodyLen, fieldsLen := int64(bo.Uint32(fixed[4:])), int64(bo.Uint32(fixed[12:]))
	pad := (8 - (16+fieldsLen)%8) % 8
	size := 16 + fieldsLen + pad + bodyLen
	if size > ProtocolMaxMessage || fieldsLen > maxFields {
		return nil, fmt.Errorf("dbus: message too big for the protocol (%d bytes)", size)
	}
	limit := int64(c.MaxMessage)
	switch {
	case limit == 0:
		limit = DefaultMaxMessage
	case limit < 0:
		limit = ProtocolMaxMessage
	case limit < minMaxMessage:
		limit = minMaxMessage
	}
	m := &Message{Type: fixed[1], Flags: fixed[2], Serial: bo.Uint32(fixed[8:]), bigEndian: fixed[0] == 'B'}
	if fieldsLen > limit {
		// Without the fields the number of descriptors sent with the
		// message is unknown. They came with its first bytes, so all
		// that are queued are closed. Its fields alone are over
		// minMaxMessage, the read buffer's size, and a buffered read
		// never takes more, so the next message's bytes, and with them
		// its descriptors, have not been received yet.
		if c.fds != nil {
			c.fds.closeAll()
		}
		if _, err := io.CopyN(io.Discard, c.r, size-16); err != nil {
			return nil, noEOF(err)
		}
		return nil, &TooLargeError{Header: m, Size: size}
	}
	// Room for the body only when it will be read, not skipped.
	spare := int64(0)
	if bodyLen <= limit {
		spare = bodyLen
	}
	fields := make([]byte, 16+fieldsLen+pad, 16+fieldsLen+pad+spare)
	copy(fields, fixed[:])
	if _, err := io.ReadFull(c.r, fields[16:]); err != nil {
		return nil, err
	}
	if err := c.readFields(m, &Decoder{b: fields[:16+fieldsLen], pos: 16, bo: bo}); err != nil {
		return nil, err
	}
	if bodyLen > limit {
		m.closeFiles()
		m.Files = nil
		if _, err := io.CopyN(io.Discard, c.r, bodyLen); err != nil {
			return nil, noEOF(err)
		}
		return nil, &TooLargeError{Header: m, Size: size, fields: true}
	}
	// The body is read into the same buffer's spare capacity.
	body := fields[len(fields) : len(fields)+int(bodyLen)]
	if _, err := io.ReadFull(c.r, body); err != nil {
		m.closeFiles() // taken with the fields
		return nil, err
	}
	m.Body = body
	return m, nil
}

// noEOF turns a clean end of stream inside a message into
// io.ErrUnexpectedEOF, as io.ReadFull does.
func noEOF(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// readFields reads the header fields in d, an array of (byte code,
// variant value) with offsets counted from the message start, into m.
func (c *Conn) readFields(m *Message, d *Decoder) error {
	for d.pos < len(d.b) {
		d.align(8)
		if d.pos >= len(d.b) {
			break
		}
		code := d.byte()
		v, err := d.Variant()
		if err != nil {
			return err
		}
		switch code {
		case 1:
			m.Path, _ = v.(string)
		case 2:
			m.Iface, _ = v.(string)
		case 3:
			m.Member, _ = v.(string)
		case 4:
			m.ErrorName, _ = v.(string)
		case 5:
			m.ReplySerial, _ = v.(uint32)
		case 7:
			m.Sender, _ = v.(string)
		case 8:
			m.Sig, _ = v.(string)
		case 9:
			n, _ := v.(uint32)
			if n > 253 {
				return errors.New("dbus: too many file descriptors")
			}
			m.Files = c.fds.take(int(n))
		}
	}
	return nil
}

// Decoder reads a message body.
func (m *Message) Decoder() *Decoder {
	var bo binary.ByteOrder = binary.LittleEndian
	if m.bigEndian {
		bo = binary.BigEndian
	}
	return &Decoder{b: m.Body, bo: bo}
}

// Decoder reads D-Bus wire data. Reading past the end gives zero values
// and sets Err.
type Decoder struct {
	b   []byte
	pos int
	bo  binary.ByteOrder
	Err error

	files    []*os.File // for h values, when fileMode
	fileMode bool

	// nodes counts the values decoded, against a budget set by the
	// data's length (see charge).
	nodes int
}

func (d *Decoder) fail() {
	if d.Err == nil {
		d.Err = errors.New("dbus: short or malformed message")
	}
	d.pos = len(d.b)
}

// Align skips to a multiple of n, as before a struct (8).
func (d *Decoder) Align(n int) { d.align(n) }

func (d *Decoder) align(n int) {
	d.pos = (d.pos + n - 1) / n * n
	if d.pos > len(d.b) {
		d.fail()
	}
}

func (d *Decoder) byte() byte {
	if d.pos >= len(d.b) {
		d.fail()
		return 0
	}
	d.pos++
	return d.b[d.pos-1]
}

// U32 reads a uint32.
func (d *Decoder) U32() uint32 {
	d.align(4)
	if d.pos+4 > len(d.b) {
		d.fail()
		return 0
	}
	d.pos += 4
	return d.bo.Uint32(d.b[d.pos-4:])
}

// F64 reads a double.
func (d *Decoder) F64() float64 {
	d.align(8)
	if d.pos+8 > len(d.b) {
		d.fail()
		return 0
	}
	d.pos += 8
	return math.Float64frombits(d.bo.Uint64(d.b[d.pos-8:]))
}

// Str reads a string or object path.
func (d *Decoder) Str() string {
	// Compared unsigned and against what is left, so that a length near
	// 2^32 cannot overflow int on 32-bit platforms.
	n := d.U32()
	if d.Err != nil || uint64(n) >= uint64(len(d.b)-d.pos) {
		d.fail()
		return ""
	}
	s := string(d.b[d.pos : d.pos+int(n)])
	if d.b[d.pos+int(n)] != 0 || strings.IndexByte(s, 0) >= 0 {
		d.fail() // strings end in, and never hold, a NUL
		return ""
	}
	d.pos += int(n) + 1
	return s
}

// Sig reads a signature.
func (d *Decoder) Sig() string {
	n := int(d.byte())
	if d.pos+n+1 > len(d.b) {
		d.fail()
		return ""
	}
	s := string(d.b[d.pos : d.pos+n])
	if d.b[d.pos+n] != 0 || strings.IndexByte(s, 0) >= 0 {
		d.fail() // strings end in, and never hold, a NUL
		return ""
	}
	d.pos += n + 1
	return s
}

// Variant reads a variant and returns its value, as the Go types listed
// with Decoder.Value; a variant in a variant gives the inner value.
func (d *Decoder) Variant() (any, error) {
	v, err := d.value("v", 0)
	if err == nil && d.Err != nil {
		err = d.Err
	}
	return v, err
}
