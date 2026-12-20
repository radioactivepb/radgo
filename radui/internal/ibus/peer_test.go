package ibus

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/internal/ibus/ibustest"
)

// TestDaemonOtherUser is audit finding I1 (#80): an IBus address whose
// socket is held by another user's process is refused before anything is
// sent, and one held by this user still works. The fake daemon's bus is
// reached through a symlink so the address is not the session bus's,
// which is trusted as it comes from the environment.
func TestDaemonOtherUser(t *testing.T) {
	addr := ibustest.StartBus(t)
	d, err := ibustest.New(addr, ibustest.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	_, sock, err := dbus.ParseAddress(addr)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "ibp") // short: sun_path is limited
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	link := filepath.Join(dir, "bus")
	if err := os.Symlink(sock, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	tg := Target{Addr: "unix:path=" + link, From: "test"}
	connect := func() (*Client, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return ConnectTarget(ctx, tg, Options{})
	}

	t.Run("other user", func(t *testing.T) {
		old := peerUID
		peerUID = func(*dbus.Conn) (int, error) { return os.Getuid() + 1, nil }
		defer func() { peerUID = old }()
		c, err := connect()
		if err == nil {
			c.Close()
			t.Fatal("connected to another user's daemon")
		}
		if !errors.Is(err, ErrNotUser) {
			t.Errorf("err = %v, want ErrNotUser", err)
		}
		if calls := d.Calls(); len(calls) != 0 {
			t.Errorf("refused daemon got calls %+v", calls)
		}
	})
	t.Run("same user", func(t *testing.T) {
		c, err := connect()
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		if calls := d.Calls(); len(calls) == 0 || calls[0].Member != "CreateInputContext" {
			t.Errorf("calls %+v, want CreateInputContext", calls)
		}
	})
}

// TestCheckDaemonUser: the decision on PeerUID's answer. Same user is
// allowed; another user, a non-Unix socket and any other error are
// refused; where peer credentials can't be read (errors.ErrUnsupported,
// off Linux) a socket file is allowed and an abstract name is not. On
// Linux ErrUnsupported refuses like any other error.
func TestCheckDaemonUser(t *testing.T) {
	saved := goos
	t.Cleanup(func() { goos = saved })
	goos = "freebsd"
	self := os.Getuid()
	other := fmt.Errorf("dbus: peer credentials: %w", syscall.EBADF)
	for _, tc := range []struct {
		addr string
		uid  int
		err  error
		ok   bool
		is   error
	}{
		{"/run/ibus", self, nil, true, nil},
		{"@/tmp/ibus", self, nil, true, nil},
		{"/run/ibus", self + 1, nil, false, ErrNotUser},
		{"@/tmp/ibus", self + 1, nil, false, ErrNotUser},
		{"/run/ibus", -1, errors.ErrUnsupported, true, nil},
		{"@/tmp/ibus", -1, errors.ErrUnsupported, false, errors.ErrUnsupported},
		{"127.0.0.1", -1, dbus.ErrNotUnixSocket, false, dbus.ErrNotUnixSocket},
		{"/run/ibus", -1, other, false, syscall.EBADF},
	} {
		err := checkDaemonUser(tc.addr, tc.uid, tc.err)
		if (err == nil) != tc.ok || tc.is != nil && !errors.Is(err, tc.is) {
			t.Errorf("checkDaemonUser(%q, %d, %v) = %v", tc.addr, tc.uid, tc.err, err)
		}
	}

	goos = "linux"
	for _, e := range []error{errors.ErrUnsupported, fmt.Errorf("dbus: peer credentials: %w", syscall.ENOTSUP)} {
		if err := checkDaemonUser("/run/ibus", -1, e); err == nil {
			t.Errorf("linux: checkDaemonUser(/run/ibus, %v) allowed", e)
		}
	}
	if err := checkDaemonUser("/run/ibus", self, nil); err != nil {
		t.Errorf("linux: same user refused: %v", err)
	}
}

// TestDaemonPeerUIDOnConn: the uid is read from the D-Bus connection that
// then carries the IBus calls, not from a connection of its own
// (radlib-go #199): the fake reports a foreign uid only for the
// connection it is handed, and that connection is closed.
func TestDaemonPeerUIDOnConn(t *testing.T) {
	addr := ibustest.StartBus(t)
	d, err := ibustest.New(addr, ibustest.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	_, sock, err := dbus.ParseAddress(addr)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "ibc")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	link := filepath.Join(dir, "bus")
	if err := os.Symlink(sock, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	var seen *dbus.Conn
	old := peerUID
	peerUID = func(c *dbus.Conn) (int, error) {
		seen = c
		// The real read works on this socket (where supported).
		if _, err := c.PeerUID(); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("PeerUID on the dialed bus: %v", err)
		}
		return os.Getuid() + 1, nil
	}
	defer func() { peerUID = old }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := ConnectTarget(ctx, Target{Addr: "unix:path=" + link, From: "test"}, Options{})
	if err == nil {
		c.Close()
		t.Fatal("connected to another user's daemon")
	}
	if !errors.Is(err, ErrNotUser) {
		t.Errorf("err = %v, want ErrNotUser", err)
	}
	if seen == nil {
		t.Fatal("peer uid not read from the D-Bus connection")
	}
	// A write shows the close on every system; PeerUID would not outside
	// Linux, where it reports errors.ErrUnsupported before anything else.
	if err := seen.Emit("/test", "org.radgo.Test", "Probe", "", nil); !errors.Is(err, net.ErrClosed) {
		t.Errorf("refused connection still open: Emit err = %v", err)
	}
	if calls := d.Calls(); len(calls) != 0 {
		t.Errorf("refused daemon got calls %+v", calls)
	}
}
