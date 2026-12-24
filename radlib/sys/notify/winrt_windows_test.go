//go:build windows

package notify

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

func TestWinRTNeedsDesktopEntry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if n, err := New(ctx, &Options{Backend: WinRT}); err == nil {
		n.Close()
		t.Fatal("WinRT without DesktopEntry")
	}
}

func TestWinRTBadAppID(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	n, err := New(ctx, &Options{Backend: WinRT, DesktopEntry: `bad\id`})
	if !errors.Is(err, ErrUnavailable) {
		if n != nil {
			n.Close()
		}
		t.Fatal(err)
	}
	if _, err := win32.RegString(win32.HKEY_CURRENT_USER, aumidKey+`bad\id`, "DisplayName"); err == nil {
		t.Fatal("bad ID registered")
	}
	// Without Backend, a bad ID falls back to the balloon.
	n, err = New(ctx, &Options{DesktopEntry: "bad id"})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if n.Backend() != Balloon {
		t.Fatal(n.Backend())
	}
	for _, id := range []string{"", ".", "..", `a\b`, "a b"} {
		if Unregister(id) == nil {
			t.Fatalf("Unregister(%q) accepted", id)
		}
	}
}

// TestWinRT registers a test AppUserModelID, opens the WinRT backend and,
// without -short, shows a silent toast and withdraws it. It skips when
// toasts are not available (a session with no desktop, or notifications
// turned off); the registry checks run either way.
func TestWinRT(t *testing.T) {
	id := fmt.Sprintf("radlib.test.notify.%d", os.Getpid())
	key := aumidKey + id
	t.Cleanup(func() {
		if err := Unregister(id); err != nil {
			t.Error(err)
		}
		if _, err := win32.RegString(win32.HKEY_CURRENT_USER, key, "DisplayName"); !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
			t.Errorf("key left after Unregister: %v", err)
		}
		if err := Unregister(id); err != nil {
			t.Errorf("second Unregister: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	n, err := New(ctx, &Options{AppName: "radlib test", DesktopEntry: id, Backend: WinRT})
	if name, rerr := win32.RegString(win32.HKEY_CURRENT_USER, key, "DisplayName"); rerr != nil || name != "radlib test" {
		t.Fatalf("DisplayName %q, %v", name, rerr)
	}
	if err != nil {
		if !errors.Is(err, ErrUnavailable) {
			t.Fatal(err)
		}
		t.Skipf("toasts unavailable: %v", err)
	}
	defer n.Close()
	if n.Backend() != WinRT {
		t.Fatal(n.Backend())
	}
	caps, err := n.Capabilities(ctx)
	if err != nil || len(caps) != len(winrtCaps) {
		t.Fatal(caps, err)
	}
	b := n.b.(*winrt)
	if testing.Short() {
		if err := n.Close(); err != nil {
			t.Fatal(err)
		}
		return
	}
	img := image.NewNRGBA(image.Rect(0, 0, 300, 300))
	for i := range img.Pix {
		img.Pix[i] = 0xC0
	}
	tid, err := n.Send(ctx, Notification{
		Title:   "radlib test",
		Body:    "withdrawn at once",
		Image:   img,
		Actions: []Action{{ID: "open", Label: "Open"}},
		Silent:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	e := b.live[tid]
	b.mu.Unlock()
	if e == nil || e.image == "" {
		t.Fatalf("toast not tracked: %+v", e)
	}
	pic := e.image
	if _, err := os.Stat(pic); err != nil {
		t.Fatal(err)
	}
	if err := n.Withdraw(ctx, tid); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-n.Events():
		if ev.ID != tid || !ev.Closed || ev.Reason != ClosedWithdrawn {
			t.Fatalf("%+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("no close event")
	}
	if _, err := os.Stat(pic); !os.IsNotExist(err) {
		t.Fatalf("picture left after Withdraw: %v", err)
	}
	if err := n.Withdraw(ctx, tid); err != ErrUnknownID {
		t.Fatal(err)
	}
	b.fileMu.Lock()
	dir := b.dir
	b.fileMu.Unlock()
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("picture folder left after Close: %v", err)
	}
	if _, err := n.Send(ctx, Notification{Title: "x"}); err != ErrClosed {
		t.Fatal(err)
	}
}
