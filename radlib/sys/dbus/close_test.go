package dbus

import (
	"bufio"
	"errors"
	"net"
	"testing"
)

// failCloseConn is a net.Conn whose Close closes it but reports err.
type failCloseConn struct {
	net.Conn
	err   error
	calls int
}

func (c *failCloseConn) Close() error {
	c.calls++
	c.Conn.Close()
	return c.err
}

// Issue #101: Client.Close dropped Conn.Close's error and returned nil.
func TestClientCloseReturnsConnError(t *testing.T) {
	errClose := errors.New("close failed")
	a, b := net.Pipe()
	defer b.Close()
	fc := &failCloseConn{Conn: a, err: errClose}
	cli := NewClient(&Conn{conn: fc, r: bufio.NewReader(fc), fds: &fdQueue{}, Name: ":1.1"})
	if err := cli.Close(); !errors.Is(err, errClose) {
		t.Fatalf("Close: %v, want %v", err, errClose)
	}
	// The cleanup still ran: the reader has stopped and calls fail.
	select {
	case <-cli.Done():
	default:
		t.Fatal("Close returned before the reader stopped")
	}
	if _, err := cli.Call(t.Context(), ":1.2", "/", "test.Iface", "M", ""); !errors.Is(err, ErrClosed) {
		t.Fatalf("Call after Close: %v, want ErrClosed", err)
	}
	// Later calls return the same result and do not close again.
	if err := cli.Close(); !errors.Is(err, errClose) {
		t.Fatalf("second Close: %v, want %v", err, errClose)
	}
	if fc.calls != 1 {
		t.Fatalf("conn closed %d times, want 1", fc.calls)
	}
}

func TestClientCloseOK(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	cli := NewClient(&Conn{conn: a, r: bufio.NewReader(a), fds: &fdQueue{}, Name: ":1.1"})
	if err := cli.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := cli.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

// A Client whose connection already failed (the bus hung up) still
// closes its socket cleanly.
func TestClientCloseAfterPeerHangup(t *testing.T) {
	a, b := net.Pipe()
	cli := NewClient(&Conn{conn: a, r: bufio.NewReader(a), fds: &fdQueue{}, Name: ":1.1"})
	b.Close()
	<-cli.Done()
	if err := cli.Close(); err != nil {
		t.Fatalf("Close after hangup: %v", err)
	}
}
