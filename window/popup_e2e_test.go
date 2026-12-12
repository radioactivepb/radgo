//go:build linux

package window

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/gfx"
)

// TestPopupE2E opens popups on a real compositor: one that fits, one
// that must flip above its anchor, and a nested one. It runs under
// headless Weston or sway with RADUI_E2E=1.
func TestPopupE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and WAYLAND_DISPLAY")
	}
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
	if os.Getenv("WAYLAND_DISPLAY") != "wayland-1" {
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
