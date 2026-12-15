package stun

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"
)

// ErrTimeout is returned when a transaction gets no response.
var ErrTimeout = errors.New("stun: transaction timed out")

// Transactor matches responses to outstanding requests and retransmits
// requests over unreliable transports (RFC 8489 section 6.2.1). It does
// not read from the network: whoever owns the socket passes every parsed
// STUN response to Deliver. This lets ICE and TURN share one socket.
//
// The zero value uses RTO 500 ms, Rc 7 and Rm 16.
type Transactor struct {
	// RTO is the initial retransmission timeout.
	RTO time.Duration
	// Rc is the number of transmissions; 1 disables retransmission (use it
	// for reliable transports; the context passed to Do is the overall
	// limit).
	Rc int
	// Rm multiplies RTO for the wait after the last transmission.
	Rm int

	mu      sync.Mutex
	pending map[[12]byte]chan *Message
}

// Deliver hands a response (success or error class) to the transaction
// waiting for it. It reports whether a transaction took it. The message is
// cloned, so the caller may reuse its buffer.
func (t *Transactor) Deliver(m *Message) bool {
	if m.Type.Class != ClassSuccess && m.Type.Class != ClassError {
		return false
	}
	t.mu.Lock()
	ch, ok := t.pending[m.TransactionID]
	if ok {
		delete(t.pending, m.TransactionID)
	}
	t.mu.Unlock()
	if ok {
		ch <- m.Clone()
	}
	return ok
}

// Do sends req with send, retransmitting as configured, and returns the
// response. An error-class response is returned as a message, not an error;
// use Message.Error to read it.
func (t *Transactor) Do(ctx context.Context, req []byte, send func([]byte) error) (*Message, error) {
	m, err := Parse(req)
	if err != nil {
		return nil, err
	}
	rto, rc, rm := t.RTO, t.Rc, t.Rm
	if rto <= 0 {
		rto = 500 * time.Millisecond
	}
	if rc <= 0 {
		rc = 7
	}
	if rm <= 0 {
		rm = 16
	}
	ch := make(chan *Message, 1)
	t.mu.Lock()
	if t.pending == nil {
		t.pending = make(map[[12]byte]chan *Message)
	}
	t.pending[m.TransactionID] = ch
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.pending, m.TransactionID)
		t.mu.Unlock()
	}()
	timer := time.NewTimer(0)
	defer timer.Stop()
	<-timer.C
	for i := 0; i < rc; i++ {
		if err := send(req); err != nil {
			return nil, err
		}
		wait := rto
		if i == rc-1 {
			wait = time.Duration(rm) * t.baseRTO()
		}
		timer.Reset(wait)
		select {
		case r := <-ch:
			return r, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
		rto *= 2
	}
	return nil, ErrTimeout
}

func (t *Transactor) baseRTO() time.Duration {
	if t.RTO > 0 {
		return t.RTO
	}
	return 500 * time.Millisecond
}

// Client sends STUN requests over a UDP socket it owns.
type Client struct {
	conn net.PacketConn
	tr   Transactor
	once sync.Once
	done chan struct{} // closed by Close

	closeOnce sync.Once
	exited    chan struct{} // closed when the reader stops
	mu        sync.Mutex
	err       error // why the reader stopped; guarded by mu
}

// NewClient returns a client that reads from conn. Close the client to
// stop its reader; it does not close conn.
func NewClient(conn net.PacketConn) *Client {
	return &Client{conn: conn, done: make(chan struct{}), exited: make(chan struct{})}
}

// Transactor returns the client's retransmission settings for tuning.
func (c *Client) Transactor() *Transactor { return &c.tr }

func (c *Client) start() {
	c.once.Do(func() {
		go func() {
			buf := make([]byte, 1500)
			for {
				n, _, err := c.conn.ReadFrom(buf)
				if err != nil {
					c.mu.Lock()
					c.err = err
					c.mu.Unlock()
					close(c.exited)
					return
				}
				if m, err := Parse(buf[:n]); err == nil {
					c.tr.Deliver(m)
				}
			}
		}()
	})
}

// Do sends req to server and waits for the response. After Close it
// returns net.ErrClosed; if the reader has stopped on a socket error, it
// returns that error instead of waiting out the retransmission schedule.
func (c *Client) Do(ctx context.Context, server net.Addr, req []byte) (*Message, error) {
	if err := c.stopped(); err != nil {
		return nil, err
	}
	c.start()
	tctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-c.done:
		case <-c.exited:
		case <-tctx.Done():
			return
		}
		cancel()
	}()
	m, err := c.tr.Do(tctx, req, func(b []byte) error {
		_, err := c.conn.WriteTo(b, server)
		return err
	})
	if err != nil && ctx.Err() == nil {
		if serr := c.stopped(); serr != nil {
			return nil, serr
		}
	}
	return m, err
}

// stopped returns net.ErrClosed after Close, the reader's error once the
// reader has stopped, and nil while the client is usable.
func (c *Client) stopped() error {
	select {
	case <-c.done:
		return net.ErrClosed
	default:
	}
	select {
	case <-c.exited:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.err
	default:
		return nil
	}
}

// Close stops the reader by setting a past read deadline on the socket.
// The deadline stays set, so reads on the socket fail until the owner
// clears it with SetReadDeadline(time.Time{}). Close is safe to call more
// than once.
func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		close(c.done)
		err = c.conn.SetReadDeadline(time.Unix(1, 0))
	})
	return err
}

// Bind sends a Binding request to server and returns the reflexive
// (mapped) address the server saw.
func (c *Client) Bind(ctx context.Context, server net.Addr) (netip.AddrPort, error) {
	req := NewRequest(MethodBinding).AddFingerprint().Bytes()
	r, err := c.Do(ctx, server, req)
	if err != nil {
		return netip.AddrPort{}, err
	}
	if r.Type.Class == ClassError {
		if e, err := r.Error(); err == nil {
			return netip.AddrPort{}, e
		}
		return netip.AddrPort{}, ErrMalformed
	}
	return r.MappedAddress()
}

// Discover opens a UDP socket, asks server (host:port) for the mapped
// address and closes the socket. It is a convenience for diagnostics; ICE
// uses the socket it gathers on.
func Discover(ctx context.Context, server string) (netip.AddrPort, error) {
	raddr, err := net.ResolveUDPAddr("udp", server)
	if err != nil {
		return netip.AddrPort{}, err
	}
	conn, err := net.ListenUDP("udp", nil)
	if err != nil {
		return netip.AddrPort{}, err
	}
	defer conn.Close()
	c := NewClient(conn)
	defer c.Close()
	return c.Bind(ctx, raddr)
}

// Serve answers Binding requests (a minimal RFC 8489 server, useful for
// tests and for ICE peer reflexive checks). It is not a TURN server. It
// reads datagrams of up to 1500 bytes, ignores anything that is not a valid
// Binding request or does not come from a UDP address, and returns only
// when reading from conn fails (for example, when conn is closed).
func Serve(conn net.PacketConn) error {
	buf := make([]byte, 1500)
	for {
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			return err
		}
		m, err := Parse(buf[:n])
		if err != nil || m.Type != BindingRequest {
			continue
		}
		ua, ok := addr.(*net.UDPAddr)
		if !ok {
			continue
		}
		ap := ua.AddrPort()
		resp := NewResponse(m, ClassSuccess).AddXORAddress(AttrXORMappedAddress, ap).AddFingerprint().Bytes()
		conn.WriteTo(resp, addr)
	}
}
