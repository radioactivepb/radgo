//go:build linux

package window

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/internal/wltest"
)

// TestPopupE2E opens popups on a real compositor: one that fits, one
// that must flip above its anchor, and a nested one. It runs under
// headless Weston or sway with RADUI_E2E=1.
func TestPopupE2E(t *testing.T) {
	needWaylandE2E(t, "headless Weston or sway")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "popups", Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	w.Framebuffer().Clear(gfxWhite)
	w.Present()
	for range a.PollTimeout(100 * time.Millisecond) {
	}
	show := func(p *Window) {
		p.Framebuffer().Clear(gfx.RGBA(0, 0, 255, 255))
		p.Present()
		for range a.PollTimeout(50 * time.Millisecond) {
		}
	}
	p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 30, W: 60, H: 20}, Width: 100, Height: 80, Margin: 5})
	if err != nil {
		t.Fatal(err)
	}
	show(p)
	if x, y := p.Position(); x != 15 || y != 45 {
		t.Errorf("popup at %d,%d, want 15,45", x, y)
	}
	if pw, ph := p.Size(); pw != 110 || ph != 90 {
		t.Errorf("popup size %dx%d", pw, ph)
	}
	sub, err := p.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 60, W: 100, H: 20}, Side: PopupRight, Width: 50, Height: 40})
	if err != nil {
		t.Fatal(err)
	}
	show(sub)
	if x, y := sub.Position(); x != 120 || y != 60 {
		t.Errorf("submenu at %d,%d, want 120,60", x, y)
	}
	sub.Close()
	p.Close()

	// A tall popup under an anchor near the bottom of a screen-sized
	// window flips above it, or slides, so it stays on screen.
	w.SetFullscreen(true)
	end := time.Now().Add(2 * time.Second)
	for !w.State().Fullscreen && time.Now().Before(end) {
		for range a.PollTimeout(50 * time.Millisecond) {
		}
		w.Framebuffer().Clear(gfxWhite)
		w.Present()
	}
	_, sh := w.Size()
	anchorY := float64(sh - 40)
	q, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 50, Y: anchorY, W: 40, H: 20}, Width: 80, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	show(q)
	_, qy := q.Position()
	t.Logf("screen height %d, anchor at %v, popup at y=%d", sh, anchorY, qy)
	if !wltest.IsSway() {
		// Weston ignores constraint adjustment; sway applies it.
	} else if y := qy; float64(y)+200 > float64(sh) {
		t.Errorf("popup at y=%d sticks out of a %d high screen", y, sh)
	} else if float64(y) != anchorY-200 {
		t.Logf("popup slid instead of flipping: y=%d", y)
	}
	q.Close()
	// Leave fullscreen before closing, or sway keeps the workspace in
	// fullscreen for the next test's window.
	w.SetFullscreen(false)
	end = time.Now().Add(2 * time.Second)
	for w.State().Fullscreen && time.Now().Before(end) {
		for range a.PollTimeout(50 * time.Millisecond) {
		}
		w.Framebuffer().Clear(gfxWhite)
		w.Present()
	}
	w.Close()
}

// TestPopupPointAnchorE2E opens popups anchored at a point, as context
// menus are, and at the window's far corner, where the anchor clips to
// nothing. Compositors disconnect a client that sends an empty anchor
// rectangle (issue #55). Run like TestPopupE2E.
func TestPopupPointAnchorE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 and WAYLAND_DISPLAY or DISPLAY")
	}
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "point popups", Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Framebuffer().Clear(gfxWhite)
	w.Present()
	for range a.PollTimeout(100 * time.Millisecond) {
	}
	for _, anchor := range []gfx.Rect{
		{X: 120, Y: 80},               // a point
		{X: 400, Y: 300},              // a point on the far corner
		{X: 390, Y: 290, W: 50, H: 0}, // clipped, zero height
	} {
		p, err := w.NewPopup(PopupOptions{Anchor: anchor, Width: 150, Height: 100})
		if err != nil {
			t.Fatalf("anchor %v: %v", anchor, err)
		}
		p.Framebuffer().Clear(gfx.RGBA(0, 0, 255, 255))
		p.Present()
		for range a.PollTimeout(50 * time.Millisecond) {
		}
		if a.Err() != nil {
			t.Fatalf("anchor %v: app error %v", anchor, a.Err())
		}
		x, y := p.Position()
		t.Logf("anchor %v: popup at %d,%d", anchor, x, y)
		// Every backend puts a PopupBelow popup's top left on the
		// point; Wayland's 1x1 anchor grows upward (issue #70).
		if anchor == (gfx.Rect{X: 120, Y: 80}) && (x != 120 || y != 80) {
			t.Errorf("point popup at %d,%d, want 120,80", x, y)
		}
		p.Close()
		for range a.PollTimeout(20 * time.Millisecond) {
		}
	}
}
