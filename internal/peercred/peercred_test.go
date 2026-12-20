package peercred

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

// pair returns the two ends of a unix socket connection made in a
// temporary directory.
func pair(t *testing.T) (client, server *net.UnixConn) {
	t.Helper()
	dir, err := os.MkdirTemp("", "pc") // short: sun_path is limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "s"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := net.DialUnix("unix", nil, l.Addr().(*net.UnixAddr))
	if err != nil {
		t.Fatal(err)
	}
	s, err := l.AcceptUnix()
	if err != nil {
		c.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); s.Close() })
	return c, s
}

func TestUIDSelf(t *testing.T) {
	c, _ := pair(t)
	u, err := UID(c)
	if runtime.GOOS != "linux" {
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("UID on %s = %d, %v; want ErrUnsupported", runtime.GOOS, u, err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if u != uint32(os.Getuid()) {
		t.Errorf("UID = %d, want %d", u, os.Getuid())
	}
	if err := Check(c, false); err != nil {
		t.Errorf("Check on own socket: %v", err)
	}
}

func TestCheck(t *testing.T) {
	self := uint32(os.Getuid())
	other := self + 1000
	fixed := func(u uint32, err error) func(syscall.Conn) (uint32, error) {
		return func(syscall.Conn) (uint32, error) { return u, err }
	}
	broken := errors.New("broken")
	for _, tc := range []struct {
		name      string
		read      func(syscall.Conn) (uint32, error)
		allowRoot bool
		ok        bool
	}{
		{"self", fixed(self, nil), false, true},
		{"other", fixed(other, nil), false, false},
		{"other, root allowed", fixed(other, nil), true, false},
		{"root", fixed(0, nil), false, self == 0},
		{"root allowed", fixed(0, nil), true, true},
		{"unreadable", fixed(self, broken), true, false},
	} {
		err := check(tc.read, nil, tc.allowRoot)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want ok %v", tc.name, err, tc.ok)
		}
		if !tc.ok && tc.name != "unreadable" && !errors.Is(err, ErrNotUser) {
			t.Errorf("%s: err = %v, want ErrNotUser", tc.name, err)
		}
	}
}
