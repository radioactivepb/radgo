//go:build linux

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// TestPopupEarlyE2E opens popups whose parent has no buffer on the screen
// yet (#353): right after NewWindow, right after Show, and over a popup
// that has not been drawn. They must stay open and come up where they
// belong once the parent is drawn. It runs under a real compositor with
// RADUI_E2E=1.
func TestPopupEarlyE2E(t *testing.T) {
	needWaylandE2E(t, "headless Weston, sway, KWin or Mutter")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "early popups", Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	draw := func(w *Window) {
		w.Framebuffer().Clear(gfxWhite)
		if err := w.Present(); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []string{"new window", "after Show"} {
		if step == "after Show" {
			draw(w)
			w.Hide()
			w.Show()
		}
		p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 30, W: 60, H: 20}, Width: 100, Height: 80, Margin: 5})
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		draw(p)
		sub, err := p.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 60, W: 100, H: 20}, Side: PopupRight, Width: 50, Height: 40})
		if err != nil {
			t.Fatalf("%s, submenu: %v", step, err)
		}
		draw(sub)
		for end := time.Now().Add(400 * time.Millisecond); time.Now().Before(end); {
			for e := range a.PollTimeout(20 * time.Millisecond) {
				if c, ok := e.(CloseEvent); ok {
					t.Errorf("%s: %v dismissed (popup %v, submenu %v)", step, c.Window, c.Window == p, c.Window == sub)
				}
			}
			for _, x := range []*Window{w, p, sub} {
				if x.NeedsFrame() && !x.FramePending() {
					draw(x)
				}
			}
			if a.Err() != nil {
				t.Fatalf("%s: %v", step, a.Err())
			}
		}
		for i, x := range []*Window{p, sub} {
			if n := x.be.(*wlWindow).entered; len(n) == 0 {
				t.Errorf("%s: popup %d is on no output", step, i)
			}
		}
		if x, y := p.Position(); x != 15 || y != 45 {
			t.Errorf("%s: popup at %d,%d, want 15,45", step, x, y)
		}
		if x, y := sub.Position(); x != 120 || y != 60 {
			t.Errorf("%s: submenu at %d,%d, want 120,60", step, x, y)
		}
		sub.Close()
		p.Close()
	}
}
