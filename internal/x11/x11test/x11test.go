// Package x11test is a fake X server for tests of package x11 and of
// the X11 backend in package window. It covers paths a real server such
// as Xvfb cannot be made to take: failed requests, events out of their
// usual order, replies held back.
//
// A Server listens on a unix socket (so MIT-SHM's AttachFd can pass a
// file descriptor) and answers the setup with one screen: a 1024x768
// root with one depth-24 TrueColor visual stored in 32 bits per pixel,
// LSBFirst. Point a client at it with DISPLAY set to Server.Display.
// Every request is recorded. A Handle hook sees each request first; any
// request it does not take gets the default answer (Client.Answer):
//
//   - core requests with a reply get a plausible empty one (InternAtom
//     hands out a stable atom per name, GetInputFocus and the grabs
//     succeed, GetProperty finds nothing);
//   - QueryExtension finds MIT-SHM 1.2 when Options.Shm is set, and no
//     other extension;
//   - ShmPutImage with send-event set gets its completion event;
//   - requests without a reply get nothing, as from a server with no
//     errors to report.
//
// Extension requests other than MIT-SHM's get no answer, so a client
// that waits for one hangs: answer them in Handle.
//
// The package does not import package x11, so x11's own tests can use
// it too. It is internal and for tests only.
package x11test

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sync"
	"testing"
)

var le = binary.LittleEndian

// MIT-SHM numbers the fake gives out when Options.Shm is set.
const (
	ShmMajor      = 130 // major opcode
	ShmFirstEvent = 65  // the completion event's code
	ShmFirstError = 128 // BadShmSeg
)

// MIT-SHM minor opcodes.
const (
	ShmQueryVersion = 0
	ShmDetach       = 2
	ShmPutImage     = 3
	ShmAttachFd     = 6
)

// Core opcodes the default answers and tests use.
const (
	OpInternAtom      = 16
	OpGetInputFocus   = 43
	OpPutImage        = 72
	OpQueryExtension  = 98
	OpGetSelectionOwn = 23
	OpGrabPointer     = 26
	OpGrabKeyboard    = 31
)

// Core error codes.
const (
	BadDrawable = 9
	BadAccess   = 10
)

// Options configure a Server.
type Options struct {
	// Shm makes QueryExtension find MIT-SHM 1.2.
	Shm bool
	// Handle, if set, sees every request first, on the client's server
	// goroutine. It returns true if it took the request (answered it,
	// held it back or dropped it); false gets the default answer.
	Handle func(r *Request) bool
}

// Server is a fake X server.
type Server struct {
	// Display is the DISPLAY value that reaches the server.
	Display string

	opts Options
	ln   *net.UnixListener
	wg   sync.WaitGroup

	mu      sync.Mutex
	reqs    []Request
	clients []*Client
	closed  bool
	atoms   map[string]uint32
}

// Request is one request a client sent.
type Request struct {
	C *Client
	// Seq is the request's 16-bit sequence number on its connection.
	Seq uint16
	// Major and Minor are the major opcode and the header's data byte,
	// which is the minor opcode of an extension request.
	Major, Minor uint8
	// Data is the whole request, header included.
	Data []byte
	// FDs counts the file descriptors that came with the request; the
	// server closes them.
	FDs int
}

// Client is one connection to the server.
type Client struct {
	s   *Server
	c   *net.UnixConn
	wmu sync.Mutex
	fds []int // received and not yet given to a request
}

// New starts a server for the test; it stops when the test ends.
func New(t testing.TB, o Options) *Server {
	t.Helper()
	path := filepath.Join(t.TempDir(), "X0")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Display: path, opts: o, ln: ln, atoms: map[string]uint32{}}
	s.wg.Add(1)
	go s.accept()
	t.Cleanup(func() {
		s.Close()
		s.wg.Wait()
	})
	return s
}

// Close stops the server and drops every connection, so a client
// waiting on it gets an error instead of hanging. It may be called from
// any goroutine, more than once.
func (s *Server) Close() {
	s.ln.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, c := range s.clients {
		c.c.Close()
	}
}

func (s *Server) accept() {
	defer s.wg.Done()
	for {
		nc, err := s.ln.AcceptUnix()
		if err != nil {
			return
		}
		c := &Client{s: s, c: nc}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			nc.Close()
			return
		}
		s.clients = append(s.clients, c)
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer nc.Close()
			c.serve()
		}()
	}
}

// Requests returns the requests received so far, from every client.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.reqs...)
}

// Atom returns the atom the server gave name, or 0.
func (s *Server) Atom(name string) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.atoms[name]
}

func (s *Server) intern(name string) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.atoms[name]
	if !ok {
		a = uint32(0x100 + len(s.atoms))
		s.atoms[name] = a
	}
	return a
}

// read implements io.Reader for the serve loop alone, keeping the descriptors that come along.
func (c *Client) read(p []byte) (int, error) {
	oob := make([]byte, 256)
	n, oobn, _, _, err := c.c.ReadMsgUnix(p, oob)
	if oobn > 0 {
		c.fds = append(c.fds, parseFDs(oob[:oobn])...)
	}
	return n, err
}

// clientReader lets the serve loop use io.ReadFull without exporting a
// Read method that a Handle could call and so race the loop for the
// request bytes and descriptors.
type clientReader struct{ c *Client }

func (r clientReader) Read(p []byte) (int, error) { return r.c.read(p) }

func (c *Client) serve() {
	hdr := make([]byte, 12)
	if _, err := io.ReadFull(clientReader{c}, hdr); err != nil {
		return
	}
	n, d := int(le.Uint16(hdr[6:])), int(le.Uint16(hdr[8:]))
	if _, err := io.ReadFull(clientReader{c}, make([]byte, n+pad4(n)+d+pad4(d))); err != nil {
		return
	}
	c.Write(SetupReply())
	var seq uint16
	for {
		data, err := ReadRequest(clientReader{c})
		if err != nil {
			return
		}
		seq++
		r := Request{C: c, Seq: seq, Major: data[0], Minor: data[1], Data: data, FDs: len(c.fds)}
		for _, fd := range c.fds {
			closeFD(fd)
		}
		c.fds = c.fds[:0]
		c.s.mu.Lock()
		c.s.reqs = append(c.s.reqs, r)
		c.s.mu.Unlock()
		if h := c.s.opts.Handle; h == nil || !h(&r) {
			c.Answer(&r)
		}
	}
}

// Write sends raw bytes to the client, whole.
func (c *Client) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.c.Write(p)
}

// Reply sends a reply to request seq. body is everything after the
// 8-byte header (padded to 24 bytes at least, and to 4); data is the
// header's second byte.
func (c *Client) Reply(seq uint16, data byte, body []byte) {
	n := max(len(body), 24)
	n += pad4(n)
	r := make([]byte, 8+n)
	r[0], r[1] = 1, data
	le.PutUint16(r[2:], seq)
	le.PutUint32(r[4:], uint32((n-24)/4))
	copy(r[8:], body)
	c.Write(r)
}

// Error sends an error for request seq.
func (c *Client) Error(seq uint16, code, major, minor uint8, bad uint32) {
	r := make([]byte, 32)
	r[1] = code
	le.PutUint16(r[2:], seq)
	le.PutUint32(r[4:], bad)
	le.PutUint16(r[8:], uint16(minor))
	r[10] = major
	c.Write(r)
}

// Event sends a 32-byte event with seq as its sequence number (the last
// request the server had handled when it sent the event).
func (c *Client) Event(seq uint16, ev []byte) {
	e := make([]byte, 32)
	copy(e, ev)
	le.PutUint16(e[2:], seq)
	c.Write(e)
}

// ShmCompletion sends MIT-SHM's completion event for a ShmPutImage
// request, with that request's sequence number.
func (c *Client) ShmCompletion(put *Request) {
	ev := make([]byte, 32)
	ev[0] = ShmFirstEvent
	le.PutUint32(ev[4:], le.Uint32(put.Data[4:])) // drawable
	le.PutUint16(ev[8:], ShmPutImage)
	ev[10] = ShmMajor
	le.PutUint32(ev[12:], le.Uint32(put.Data[32:])) // segment
	le.PutUint32(ev[16:], le.Uint32(put.Data[36:])) // offset
	c.Event(put.Seq, ev)
}

// coreReplies lists the core requests that have a reply.
var coreReplies = map[uint8]bool{
	3: true, 14: true, 15: true, 16: true, 17: true, 20: true, 21: true, 23: true,
	26: true, 31: true, 38: true, 39: true, 40: true, 43: true, 44: true, 47: true,
	48: true, 49: true, 50: true, 52: true, 73: true, 83: true, 84: true, 85: true,
	86: true, 87: true, 91: true, 92: true, 97: true, 98: true, 99: true, 101: true,
	103: true, 106: true, 108: true, 110: true, 116: true, 117: true, 118: true, 119: true,
}

// Answer gives r the default answer described in the package doc.
func (c *Client) Answer(r *Request) {
	body := make([]byte, 24)
	switch {
	case r.Major == OpInternAtom:
		n := int(le.Uint16(r.Data[4:]))
		if 8+n <= len(r.Data) {
			le.PutUint32(body, c.s.intern(string(r.Data[8:8+n])))
		}
		c.Reply(r.Seq, 0, body)
	case r.Major == OpQueryExtension:
		n := int(le.Uint16(r.Data[4:]))
		if c.s.opts.Shm && 8+n <= len(r.Data) && string(r.Data[8:8+n]) == "MIT-SHM" {
			body[0], body[1], body[2], body[3] = 1, ShmMajor, ShmFirstEvent, ShmFirstError
		}
		c.Reply(r.Seq, 0, body)
	case coreReplies[r.Major]: // empty: no focus, no owner, no property, grab Success
		c.Reply(r.Seq, 0, body)
	case r.Major == ShmMajor && c.s.opts.Shm:
		switch r.Minor {
		case ShmQueryVersion:
			le.PutUint16(body[0:], 1)
			le.PutUint16(body[2:], 2)
			body[16] = 2 // ZPixmap
			c.Reply(r.Seq, 0, body)
		case ShmPutImage:
			if len(r.Data) >= 40 && r.Data[30] != 0 {
				c.ShmCompletion(r)
			}
		}
	}
}

// ReadRequest reads one request from r, header included. A
// BIG-REQUESTS request (length 0) keeps its 8-byte header.
func ReadRequest(r io.Reader) ([]byte, error) {
	h := make([]byte, 4, 8)
	if _, err := io.ReadFull(r, h); err != nil {
		return nil, err
	}
	n := 4 * int(le.Uint16(h[2:]))
	if n == 0 {
		h = h[:8]
		if _, err := io.ReadFull(r, h[4:]); err != nil {
			return nil, err
		}
		if n = 4 * int(le.Uint32(h[4:])); n < 8 || n > 1<<28 {
			return nil, errors.New("x11test: bad request length")
		}
	}
	req := make([]byte, n)
	copy(req, h)
	if _, err := io.ReadFull(r, req[len(h):]); err != nil {
		return nil, err
	}
	return req, nil
}

func pad4(n int) int { return (4 - n&3) & 3 }
