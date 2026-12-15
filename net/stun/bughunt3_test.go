package stun

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// Concurrent Close calls must not panic with "close of closed channel" (#230).
func TestClientConcurrentClose(t *testing.T) {
	n := 2000
	if testutil.RaceEnabled {
		n = 200
	}
	for i := 0; i < n; i++ {
		conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Skip(err)
		}
		c := NewClient(conn)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for j := 0; j < 4; j++ {
			wg.Add(1)
			go func() { defer wg.Done(); <-start; c.Close() }()
		}
		close(start)
		wg.Wait()
		conn.Close()
	}
}

// Do after Close returns net.ErrClosed at once (#231).
func TestClientDoAfterClose(t *testing.T) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skip(err)
	}
	defer conn.Close()
	srv, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skip(err)
	}
	defer srv.Close()
	go Serve(srv)
	c := NewClient(conn)
	if _, err := c.Bind(context.Background(), srv.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if _, err := c.Bind(context.Background(), srv.LocalAddr()); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Bind after Close: %v, want net.ErrClosed", err)
	}
}

// errConn is a PacketConn whose reads fail with readErr once a packet has
// been written, and whose writes go nowhere.
type errConn struct {
	net.PacketConn
	wrote   chan struct{}
	once    sync.Once
	readErr error
}

func (c *errConn) ReadFrom(b []byte) (int, net.Addr, error) {
	<-c.wrote
	return 0, nil, c.readErr
}

func (c *errConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	c.once.Do(func() { close(c.wrote) })
	return len(b), nil
}

func (c *errConn) SetReadDeadline(time.Time) error { return nil }

// When the reader stops on a socket error, a pending Do returns that error
// instead of waiting out the retransmission schedule, and so does a later
// Do (#231). The schedule here is an hour, so the old behaviour shows as a
// test timeout.
func TestClientDoReturnsReaderError(t *testing.T) {
	boom := errors.New("socket broke")
	c := NewClient(&errConn{wrote: make(chan struct{}), readErr: boom})
	defer c.Close()
	tr := c.Transactor()
	tr.RTO, tr.Rc, tr.Rm = time.Hour, 1, 1
	server := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3478}
	if _, err := c.Bind(context.Background(), server); !errors.Is(err, boom) {
		t.Errorf("Bind while the reader fails: %v, want %v", err, boom)
	}
	if _, err := c.Bind(context.Background(), server); !errors.Is(err, boom) {
		t.Errorf("Bind after the reader failed: %v, want %v", err, boom)
	}
}
