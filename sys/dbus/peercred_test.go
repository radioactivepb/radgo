package dbus

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// unixPair connects a client to a listener in t.TempDir and returns the
// client end.
func unixPair(t *testing.T) net.Conn {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix listener:", err)
	}
	defer l.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := l.Accept()
		accepted <- c
	}()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if s := <-accepted; s != nil {
		t.Cleanup(func() { s.Close() })
	}
	return c
}

// checkPeerUID checks PeerUID on c: our own uid on Linux, an
// errors.ErrUnsupported error elsewhere.
func checkPeerUID(t *testing.T, c *Conn) {
	t.Helper()
	uid, err := c.PeerUID()
	if runtime.GOOS != "linux" {
		if !errors.Is(err, errors.ErrUnsupported) || err == ErrNotUnixSocket || uid != -1 {
			t.Fatalf("PeerUID on %s = %d, %v; want -1, ErrUnsupported", runtime.GOOS, uid, err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if uid != os.Getuid() {
		t.Fatalf("PeerUID = %d, want %d", uid, os.Getuid())
	}
}

func TestPeerUIDListener(t *testing.T) {
	checkPeerUID(t, &Conn{conn: unixPair(t)})
}

func TestPeerUIDClosed(t *testing.T) {
	c := &Conn{conn: unixPair(t), fds: &fdQueue{}}
	c.Close()
	uid, err := c.PeerUID()
	if err == nil || uid != -1 {
		t.Fatalf("PeerUID after Close = %d, %v; want -1 and an error", uid, err)
	}
	if runtime.GOOS == "linux" && !errors.Is(err, net.ErrClosed) {
		t.Fatalf("PeerUID after Close: %v; want net.ErrClosed", err)
	}
}

func TestPeerUIDNotUnix(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	// Not ErrUnsupported, on any system: a caller that lets ErrUnsupported
	// through must still refuse a peer it cannot identify (a tcp: bus).
	uid, err := (&Conn{conn: a}).PeerUID()
	if err != ErrNotUnixSocket || errors.Is(err, errors.ErrUnsupported) || uid != -1 {
		t.Fatalf("PeerUID on a pipe = %d, %v; want -1, ErrNotUnixSocket", uid, err)
	}
	tc := tcpConn(t)
	if uid, err := (&Conn{conn: tc}).PeerUID(); err != ErrNotUnixSocket || uid != -1 {
		t.Fatalf("PeerUID on TCP = %d, %v; want -1, ErrNotUnixSocket", uid, err)
	}
}

// tcpConn returns a client connection to a loopback TCP listener.
func tcpConn(t *testing.T) net.Conn {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("tcp listener:", err)
	}
	defer l.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := l.Accept()
		accepted <- c
	}()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if s := <-accepted; s != nil {
		t.Cleanup(func() { s.Close() })
	}
	return c
}

// Through a real (private, test-only) bus daemon: the uid of the daemon,
// which the test started, so ours.
func TestPeerUIDBus(t *testing.T) {
	startBus(t)
	bus, err := SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	checkPeerUID(t, bus.Conn())
}
