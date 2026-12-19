//go:build linux

package window

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/internal/x11"
)

// TestX11ScreenPositionE2E checks ScreenPosition and SetScreenPosition
// against Xvfb (no window manager, so a ConfigureWindow takes effect as
// asked); a second connection sets _NET_FRAME_EXTENTS as a window
// manager would:
//
//	Xvfb :99 & RADUI_E2E=1 DISPLAY=:99 go test -run X11ScreenPosition ./window
func TestX11ScreenPositionE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	t.Setenv("RADUI_BACKEND", "x11")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	w, err := a.NewWindow(Options{Title: "radui position", Width: 200, Height: 150})
	if err != nil {
		t.Fatal(err)
	}
	id := uint32(w.Native())
	root := ctl.Screen().Root
	waitPos := func(wx, wy int) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			for range a.PollTimeout(20 * time.Millisecond) {
			}
			if x, y, ok := w.ScreenPosition(); ok && x == wx && y == wy {
				return
			}
		}
		x, y, ok := w.ScreenPosition()
		t.Fatalf("ScreenPosition %d, %d, %v; want %d, %d", x, y, ok, wx, wy)
	}

	if !w.SetScreenPosition(100, 60) {
		t.Fatal("SetScreenPosition refused")
	}
	waitPos(100, 60)
	if x, y, err := ctl.TranslateCoordinates(id, root, 0, 0); err != nil || x != 100 || y != 60 {
		t.Fatalf("root position %d, %d (%v), want 100, 60", x, y, err)
	}

	// A window manager's frame: 4 px left, 24 px title bar on top.
	ext, err := ctl.InternAtom("_NET_FRAME_EXTENTS", false)
	if err != nil {
		t.Fatal(err)
	}
	ctl.ChangeProperty32(id, ext, x11.AtomCardinal, 4, 4, 24, 4)
	if err := ctl.Sync(); err != nil {
		t.Fatal(err)
	}
	waitPos(96, 36)
	ctl.DeleteProperty(id, ext)
	if err := ctl.Sync(); err != nil {
		t.Fatal(err)
	}

	// Negative coordinates: a window partly left of the screen.
	if !w.SetScreenPosition(-50, 10) {
		t.Fatal("SetScreenPosition refused")
	}
	if x, y, _ := w.ScreenPosition(); x != -50 || y != 10 {
		t.Errorf("ScreenPosition %d, %d after moving left of the screen, want -50, 10", x, y)
	}

	w.Hide()
	for range a.PollTimeout(20 * time.Millisecond) {
	}
	if _, _, ok := w.ScreenPosition(); ok {
		t.Error("ScreenPosition ok while hidden")
	}
}

func TestX11ScreenPositionFrameExtents(t *testing.T) {
	le := func(v ...uint32) []byte {
		var b []byte
		for _, x := range v {
			b = append(b, byte(x), byte(x>>8), byte(x>>16), byte(x>>24))
		}
		return b
	}
	for _, c := range []struct {
		p    x11.Property
		l, t int
	}{
		{x11.Property{Type: x11.AtomCardinal, Format: 32, Value: le(4, 5, 24, 6)}, 4, 24},
		{x11.Property{}, 0, 0}, // not set
		{x11.Property{Type: x11.AtomCardinal, Format: 32, Value: le(4, 5, 24)}, 0, 0},       // short
		{x11.Property{Type: x11.AtomAtom, Format: 32, Value: le(4, 5, 24, 6)}, 0, 0},        // wrong type
		{x11.Property{Type: x11.AtomCardinal, Format: 32, Value: le(1<<20, 0, 3, 0)}, 0, 0}, // absurd
	} {
		if l, tp := parseFrameExtents(c.p); l != c.l || tp != c.t {
			t.Errorf("parseFrameExtents(%v) = %d, %d, want %d, %d", c.p.Value, l, tp, c.l, c.t)
		}
	}
	if clampCoord(-40000) != -32768 || clampCoord(40000) != 32767 || clampCoord(-5) != -5 {
		t.Error("clampCoord")
	}
}

// TestScreenPositionBackends pins which Linux backends place windows:
// X11 does, Wayland cannot (no protocol lets a client learn or choose
// its window's position).
func TestScreenPositionBackends(t *testing.T) {
	if _, ok := any((*x11Window)(nil)).(screenPositioner); !ok {
		t.Error("x11Window is not a screenPositioner")
	}
	if _, ok := any((*wlWindow)(nil)).(screenPositioner); ok {
		t.Error("wlWindow is a screenPositioner")
	}
}
