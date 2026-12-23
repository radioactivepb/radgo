package window

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// screenPosFake is a fake backend window that knows its position.
type screenPosFake struct {
	*fakeWindow
	x, y int
	sets int
}

func (f *screenPosFake) screenPosition() (x, y int, ok bool) { return f.x, f.y, true }
func (f *screenPosFake) setScreenPosition(x, y int) bool {
	f.x, f.y = x, y
	f.sets++
	return true
}

func screenPosWindow(t *testing.T) (*App, *Window, *screenPosFake) {
	t.Helper()
	a, _ := newFakeApp()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	f := &screenPosFake{fakeWindow: w.be.(*fakeWindow), x: 10, y: 20}
	w.be = f
	return a, w, f
}

func TestScreenPositionRoundTrip(t *testing.T) {
	_, w, f := screenPosWindow(t)
	if x, y, ok := w.ScreenPosition(); !ok || x != 10 || y != 20 {
		t.Fatalf("ScreenPosition = %d, %d, %v", x, y, ok)
	}
	if !w.SetScreenPosition(-30, 400) {
		t.Fatal("SetScreenPosition refused")
	}
	if x, y, ok := w.ScreenPosition(); !ok || x != -30 || y != 400 {
		t.Fatalf("after set: %d, %d, %v", x, y, ok)
	}
	// Position stays the popup-relative 0, 0 of a top-level window.
	if x, y := w.Position(); x != 0 || y != 0 {
		t.Errorf("Position = %d, %d", x, y)
	}
	if f.sets != 1 {
		t.Errorf("sets = %d", f.sets)
	}
}

func TestScreenPositionRefusals(t *testing.T) {
	_, w, f := screenPosWindow(t)
	for _, c := range []struct{ x, y int }{{maxScreenCoord + 1, 0}, {0, -maxScreenCoord - 1}} {
		if w.SetScreenPosition(c.x, c.y) {
			t.Errorf("SetScreenPosition(%d, %d) accepted", c.x, c.y)
		}
	}
	for _, st := range []WindowState{{Maximized: true}, {Fullscreen: true}, {Minimized: true}} {
		w.state = st
		if w.SetScreenPosition(1, 1) {
			t.Errorf("SetScreenPosition accepted in state %+v", st)
		}
	}
	w.state = WindowState{Tiled: true}
	if !w.SetScreenPosition(1, 1) {
		t.Error("SetScreenPosition refused while tiled")
	}
	w.Hide()
	if _, _, ok := w.ScreenPosition(); ok {
		t.Error("ScreenPosition ok while hidden")
	}
	if w.SetScreenPosition(2, 2) {
		t.Error("SetScreenPosition accepted while hidden")
	}
	w.Show()
	w.Close()
	if _, _, ok := w.ScreenPosition(); ok {
		t.Error("ScreenPosition ok after Close")
	}
	if w.SetScreenPosition(3, 3) || f.sets != 1 {
		t.Errorf("SetScreenPosition after Close; sets = %d", f.sets)
	}
}

func TestScreenPositionUnsupported(t *testing.T) {
	// The plain fake, like Wayland's backend, has no screenPositioner.
	a, _ := newFakeApp()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := w.ScreenPosition(); ok {
		t.Error("ScreenPosition ok without backend support")
	}
	if w.SetScreenPosition(5, 5) {
		t.Error("SetScreenPosition accepted without backend support")
	}
	p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 5, Y: 5, W: 10, H: 10}, Width: 20, Height: 20})
	if err != nil {
		t.Fatal(err)
	}
	p.be = &screenPosFake{fakeWindow: p.be.(*fakeWindow)}
	if _, _, ok := p.ScreenPosition(); ok {
		t.Error("ScreenPosition ok for a popup")
	}
	if p.SetScreenPosition(1, 1) {
		t.Error("SetScreenPosition accepted for a popup")
	}
}

func TestScreenPositionRectHolds(t *testing.T) {
	r := gfx.Rect{X: -100, Y: 0, W: 100, H: 50}
	for _, c := range []struct {
		x, y int
		want bool
	}{{-100, 0, true}, {-1, 49, true}, {0, 0, false}, {-50, 50, false}, {-101, 10, false}} {
		if got := rectHolds(r, c.x, c.y); got != c.want {
			t.Errorf("rectHolds(%d, %d) = %v", c.x, c.y, got)
		}
	}
}
