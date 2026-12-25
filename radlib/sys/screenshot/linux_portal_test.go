//go:build unix && !darwin

package screenshot

import (
	"context"
	"errors"
	"image"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radlib/sys/portal"
)

const (
	portalName    = "org.freedesktop.portal.Desktop"
	portalPath    = "/org/freedesktop/portal/desktop"
	portalRequest = "org.freedesktop.portal.Request"
	portalShotIf  = "org.freedesktop.portal.Screenshot"
)

// fakePortal answers Screenshot calls; the parent string picks the
// answer, and files maps it to the file the answer names.
type fakePortal struct {
	bus   *dbus.Conn
	files map[string]string
	mu    sync.Mutex
	calls []map[string]any // options of each call
}

func startPortal(t *testing.T, files map[string]string) *fakePortal {
	t.Helper()
	testutil.StartBus(t, testutil.SessionBusEnv)
	bus, err := dbus.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	f := &fakePortal{bus: bus, files: files}
	if _, err := bus.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", false, portalName, uint32(4)); err != nil {
		t.Fatal(err)
	}
	owned := make(chan struct{})
	go f.serve(owned)
	select {
	case <-owned:
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("fake portal never owned its name")
	}
	return f
}

func (f *fakePortal) serve(owned chan struct{}) {
	for {
		m, err := f.bus.Read()
		if err != nil {
			return
		}
		if m.Type == dbus.Signal && m.Member == "NameAcquired" {
			if vs, _ := m.Values(); len(vs) == 1 && vs[0] == portalName {
				close(owned)
			}
			continue
		}
		if m.Type != dbus.MethodCall {
			continue
		}
		if m.Iface+"."+m.Member != portalShotIf+".Screenshot" {
			if m.Iface != portalRequest {
				f.bus.ReplyError(m, "org.freedesktop.DBus.Error.UnknownMethod")
			}
			continue
		}
		vs, _ := m.Values()
		parent, _ := vs[0].(string)
		opts, _ := vs[1].(map[string]any)
		f.mu.Lock()
		f.calls = append(f.calls, opts)
		f.mu.Unlock()
		token, _ := opts["handle_token"].(string)
		sender := strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_")
		handle := portalPath + "/request/" + sender + "/" + token
		f.bus.ReplyValues(m, "o", handle)
		code, res := uint32(0), map[string]any{}
		switch parent {
		case "cancel":
			code = 1
		case "refuse":
			code = 2
		case "http":
			res["uri"] = "http://example.com/a.png"
		case "hang":
			continue
		default:
			res["uri"] = (&url.URL{Scheme: "file", Path: f.files[parent]}).String()
		}
		f.bus.EmitValues(handle, portalRequest, "Response", "ua{sv}", code, res)
	}
}

func (f *fakePortal) last() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

func TestPortal(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "shot one.png")
	src := image.NewRGBA(image.Rect(0, 0, 4, 3))
	for i := range src.Pix {
		src.Pix[i] = 0x80
	}
	if err := os.WriteFile(good, pngBytes(t, src), 0o600); err != nil {
		t.Fatal(err)
	}
	huge := filepath.Join(dir, "huge.png")
	if err := os.WriteFile(huge, withSize(pngBytes(t, src), 12000, 12000), 0o600); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	f := startPortal(t, map[string]string{"ok": good, "huge": huge, "fifo": fifo})
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")
	ctx := context.Background()

	shot, err := Screen(ctx, &Options{Parent: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if shot.File != good || shot.Image.Rect != image.Rect(0, 0, 4, 3) || !shot.Bounds.Empty() || shot.Scale != 0 {
		t.Errorf("shot = %q %v %v %v", shot.File, shot.Image.Rect, shot.Bounds, shot.Scale)
	}
	if c := shot.Image.RGBAAt(3, 2); c.R != 0x80 || c.A != 255 {
		t.Errorf("pixel = %v", c)
	}
	if f.last()["interactive"] != false {
		t.Errorf("Screen options = %v", f.last())
	}
	if _, err := os.Stat(good); err != nil {
		t.Errorf("the portal's file was removed: %v", err)
	}

	shot, err = Pick(ctx, &Options{Parent: "ok"})
	if err != nil || shot.File != good {
		t.Fatalf("Pick = %v, %v", shot, err)
	}
	if f.last()["interactive"] != true {
		t.Errorf("Pick options = %v", f.last())
	}

	for _, tc := range []struct {
		parent string
		pick   bool
		want   error
	}{
		{"cancel", true, ErrCancelled},
		{"cancel", false, ErrCancelled},
		{"refuse", false, ErrPermission},
		{"huge", false, ErrTooLarge},
	} {
		do := Screen
		if tc.pick {
			do = Pick
		}
		if _, err := do(ctx, &Options{Parent: tc.parent}); !errors.Is(err, tc.want) {
			t.Errorf("%s (pick %v): %v, want %v", tc.parent, tc.pick, err, tc.want)
		}
	}
	// GNOME 46 answers a picker closed with Escape with response 2, as
	// recorded from xdg-desktop-portal-gnome; elsewhere that is a failure.
	for desktop, cancelled := range map[string]bool{"GNOME": true, "ubuntu:GNOME": true, "KDE": false, "": false} {
		t.Setenv("XDG_CURRENT_DESKTOP", desktop)
		_, err := Pick(ctx, &Options{Parent: "refuse"})
		if err == nil || errors.Is(err, ErrPermission) || errors.Is(err, ErrCancelled) != cancelled || !errors.Is(err, portal.ErrFailed) {
			t.Errorf("refused Pick on %q: %v", desktop, err)
		}
		if _, err := Screen(ctx, &Options{Parent: "refuse"}); !errors.Is(err, ErrPermission) {
			t.Errorf("refused Screen on %q: %v", desktop, err)
		}
	}
	if _, err := Screen(ctx, &Options{Parent: "http"}); err == nil {
		t.Error("http URI accepted")
	}
	done := make(chan error, 1)
	go func() {
		_, err := Screen(ctx, &Options{Parent: "fifo"})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("FIFO accepted")
		}
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("reading a FIFO blocked")
	}

	// The dialog closes when ctx ends.
	ctx2, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := Screen(ctx2, &Options{Parent: "hang"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("hang: %v", err)
	}
}

func TestPortalMissing(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	ctx := context.Background()
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")
	if _, err := Screen(ctx, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Wayland Screen: %v", err)
	}
	if _, err := Pick(ctx, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Wayland Pick: %v", err)
	}
	// On X11 a missing portal means no picker.
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", ":99")
	if _, err := Pick(ctx, nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("X11 Pick: %v", err)
	}
}
