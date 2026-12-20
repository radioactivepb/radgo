package ice

import (
	"net"
	"net/netip"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/deadline"
)

// Conn carries datagrams over the agent's selected candidate pair. Each
// Read returns one datagram and each Write sends one. STUN traffic is
// handled by the agent and never reaches Read.
//
// Packets that arrive from any known remote candidate are delivered, so
// data the peer sends before this side has selected a pair (such as a DTLS
// ClientHello) is not lost.
type Conn struct {
	a    *Agent
	in   chan []byte
	done chan struct{}
	once sync.Once
	rd   deadline.Timer
	wd   deadline.Timer
}

func newConn(a *Agent) *Conn {
	return &Conn{a: a, in: make(chan []byte, 512), done: make(chan struct{})}
}

func (c *Conn) deliver(p []byte, b *base, from netip.AddrPort) {
	q := append([]byte(nil), p...)
	select {
	case c.in <- q:
	default: // full: drop like a socket buffer
	}
}

// Read reads one datagram.
func (c *Conn) Read(p []byte) (int, error) {
	select {
	case q := <-c.in:
		return copy(p, q), nil
	default:
	}
	select {
	case q := <-c.in:
		return copy(p, q), nil
	case <-c.done:
		return 0, net.ErrClosed
	case <-c.rd.Done():
		return 0, deadline.Error{}
	}
}

// Write sends one datagram on the selected pair.
func (c *Conn) Write(p []byte) (int, error) {
	select {
	case <-c.done:
		return 0, net.ErrClosed
	case <-c.wd.Done():
		return 0, deadline.Error{}
	default:
	}
	c.a.mu.Lock()
	sel := c.a.selected
	c.a.mu.Unlock()
	if sel == nil {
		return 0, ErrNotConnected
	}
	if err := sel.local.base.write(p, sel.remote.addr); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Close closes the agent.
func (c *Conn) Close() error { return c.a.Close() }

func (c *Conn) closeLocal() { c.once.Do(func() { close(c.done) }) }

// LocalAddr returns the selected pair's local base address.
func (c *Conn) LocalAddr() net.Addr {
	c.a.mu.Lock()
	defer c.a.mu.Unlock()
	if c.a.selected == nil {
		return nil
	}
	return net.UDPAddrFromAddrPort(c.a.selected.local.base.addr)
}

// RemoteAddr returns the selected pair's remote address.
func (c *Conn) RemoteAddr() net.Addr {
	c.a.mu.Lock()
	defer c.a.mu.Unlock()
	if c.a.selected == nil {
		return nil
	}
	return net.UDPAddrFromAddrPort(c.a.selected.remote.addr)
}

// SetDeadline sets read and write deadlines.
func (c *Conn) SetDeadline(t time.Time) error {
	c.rd.Set(t)
	c.wd.Set(t)
	return nil
}

// SetReadDeadline sets the read deadline.
func (c *Conn) SetReadDeadline(t time.Time) error { c.rd.Set(t); return nil }

// SetWriteDeadline sets the write deadline.
func (c *Conn) SetWriteDeadline(t time.Time) error { c.wd.Set(t); return nil }

// Agent returns the agent the connection belongs to.
func (c *Conn) Agent() *Agent { return c.a }
