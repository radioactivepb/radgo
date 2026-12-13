package ibus

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/sys/dbus"
	"git.radon.win/radon/radui-go/v2/internal/ibus/ibustest"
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
		old := checkPeer
		checkPeer = func(*net.UnixConn) error { return ErrNotUser }
		defer func() { checkPeer = old }()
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

// TestCheckDaemonUserUnsupported: where peer credentials can't be read,
// a socket file is allowed and an abstract name is not.
func TestCheckDaemonUserUnsupported(t *testing.T) {
	old := checkPeer
	checkPeer = func(*net.UnixConn) error { return errors.ErrUnsupported }
	defer func() { checkPeer = old }()
	dir, err := os.MkdirTemp("", "ibu")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	for _, a := range []string{filepath.Join(dir, "s"), "@" + filepath.Join(dir, "a")} {
		l, err := net.Listen("unix", a)
		if err != nil {
			if a[0] == '@' {
				continue // no abstract sockets here
			}
			t.Fatal(err)
		}
		err = checkDaemonUser(context.Background(), a)
		l.Close()
		if abstract := a[0] == '@'; (err == nil) == abstract {
			t.Errorf("%s: err = %v", a, err)
		}
	}
}
