package dbus

import (
	"bufio"
	"context"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// silentServer accepts connections and reads the AUTH line, then never
// answers, so a dial blocks in the handshake.
func silentServer(t *testing.T) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { close(done); l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				bufio.NewReader(c).ReadString('\n')
				<-done
			}()
		}
	}()
	return sock
}

// Cancelling the context stops a handshake the server never answers,
// and the error wraps context.Canceled.
func TestDialContextCancel(t *testing.T) {
	sock := silentServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	start := time.Now()
	c, err := DialContext(ctx, "unix", sock)
	if err == nil {
		c.Close()
		t.Fatal("DialContext succeeded")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error %v does not wrap context.Canceled", err)
	}
	if d := time.Since(start); d > testutil.Scale(time.Second) {
		t.Errorf("took %v", d)
	}
}

// A context deadline shorter than the 2 s default ends the dial at the
// deadline, with an error wrapping context.DeadlineExceeded.
func TestDialContextDeadline(t *testing.T) {
	sock := silentServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	c, err := DialContext(ctx, "unix", sock)
	if err == nil {
		c.Close()
		t.Fatal("DialContext succeeded")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v does not wrap context.DeadlineExceeded", err)
	}
	if d := time.Since(start); d > testutil.ScaleMax(time.Second, 1500*time.Millisecond) { // below the 2 s default
		t.Errorf("took %v", d)
	}
}

// An already-cancelled context fails before connecting.
func TestDialContextDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := DialContext(ctx, "unix", filepath.Join(t.TempDir(), "none")); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want context.Canceled", err)
	}
	if _, err := SessionClientContext(ctx); err == nil {
		t.Error("SessionClientContext succeeded with a cancelled context")
	}
}

// On a real bus the context variants connect, and the connection keeps
// working after the dial's context is cancelled.
func TestDialContextBus(t *testing.T) {
	sock := startBus(t)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 20*time.Second))
	c, err := DialContext(ctx, "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Name == "" {
		t.Error("no unique name")
	}
	bus, err := SessionClientContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	cancel()
	call, ccancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 20*time.Second))
	defer ccancel()
	if _, err := bus.Call(call, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "GetId", ""); err != nil {
		t.Errorf("call after the dial context ended: %v", err)
	}
}
