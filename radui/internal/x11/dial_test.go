package x11

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"git.radon.win/radon/radgo/radui/internal/peercred"
)

const testCookie = "0123456789abcdef" // 16 bytes, as MIT-MAGIC-COOKIE-1

// isolateDial points DialDisplay at an empty socket directory and a
// temporary Xauthority file holding a wildcard cookie, so nothing reaches
// the real display, and restores both when the test ends.
func isolateDial(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "x11d") // short: sun_path is limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	old := socketDir
	socketDir = dir
	t.Cleanup(func() { socketDir = old })
	auth := filepath.Join(dir, "Xauthority")
	rec := xauthRecord(FamilyWild, "", "", "MIT-MAGIC-COOKIE-1", testCookie)
	if err := os.WriteFile(auth, rec, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XAUTHORITY", auth)
	return dir
}

// refusingServer accepts connections on l. Each one's bytes, read until the
// client's setup request is in or the client closes, are sent on got;
// then it answers "refused", which ends DialDisplay with an error.
func refusingServer(l net.Listener) <-chan []byte {
	got := make(chan []byte, 4)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				close(got)
				return
			}
			buf := make([]byte, 12+len("MIT-MAGIC-COOKIE-1")+2+len(testCookie)+2)
			n, _ := io.ReadAtLeast(c, buf, 12)
			got <- buf[:n]
			// Failed, reason "test" (4 bytes, one 4-byte unit).
			c.Write([]byte{0, 4, 11, 0, 0, 0, 1, 0, 't', 'e', 's', 't'})
			c.Close()
		}
	}()
	return got
}

// TestNoTCPFallback: DISPLAY=:N with no socket must not try
// localhost:6000+N, where any local user can listen, and must not send
// the cookie there (#79, audit X1).
func TestNoTCPFallback(t *testing.T) {
	isolateDial(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback TCP:", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if port <= 6000 {
		l.Close()
		t.Skip("ephemeral port below 6001")
	}
	got := refusingServer(l)
	_, err = DialDisplay(":" + strconv.Itoa(port-6000))
	l.Close()
	if err == nil {
		t.Fatal("DialDisplay succeeded with no local socket")
	}
	for b := range got {
		t.Errorf("TCP listener got a connection (%d bytes, cookie sent: %v)", len(b), bytes.Contains(b, []byte(testCookie)))
	}
	t.Log(err)
}

// TestExplicitTCP: a display naming the host still uses TCP.
func TestExplicitTCP(t *testing.T) {
	isolateDial(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback TCP:", err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	if port <= 6000 {
		t.Skip("ephemeral port below 6001")
	}
	got := refusingServer(l)
	_, err = DialDisplay("tcp/127.0.0.1:" + strconv.Itoa(port-6000))
	if err == nil {
		t.Fatal("fake server's refusal was not reported")
	}
	if b := <-got; !bytes.Contains(b, []byte(testCookie)) {
		t.Errorf("explicit loopback TCP: setup %q has no cookie", b)
	}
}

// TestAbstractPeerChecked: the abstract socket is used only when its
// peer is this user or root (#79, audit X1).
func TestAbstractPeerChecked(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("abstract sockets are Linux only")
	}
	dir := isolateDial(t)
	const num = 7
	l, err := net.Listen("unix", "@"+dir+"/X"+strconv.Itoa(num))
	if err != nil {
		t.Skip("no abstract sockets:", err)
	}
	defer l.Close()
	got := refusingServer(l)

	t.Run("other user", func(t *testing.T) {
		old := checkAbstractPeer
		checkAbstractPeer = func(*net.UnixConn) error { return peercred.ErrNotUser }
		defer func() { checkAbstractPeer = old }()
		_, err := DialDisplay(":" + strconv.Itoa(num))
		if !errors.Is(err, peercred.ErrNotUser) {
			t.Fatalf("err = %v, want ErrNotUser", err)
		}
		if b := <-got; len(b) != 0 {
			t.Errorf("refused peer got %d bytes (cookie sent: %v)", len(b), bytes.Contains(b, []byte(testCookie)))
		}
	})
	t.Run("same user", func(t *testing.T) {
		_, err := DialDisplay(":" + strconv.Itoa(num))
		if err == nil || errors.Is(err, peercred.ErrNotUser) {
			t.Fatalf("err = %v, want the fake server's refusal", err)
		}
		if b := <-got; !bytes.Contains(b, []byte(testCookie)) {
			t.Errorf("own abstract socket: setup %q has no cookie", b)
		}
	})
}
