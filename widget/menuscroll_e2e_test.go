//go:build linux

package widget

import (
	"fmt"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

// TestTallMenuE2E opens a 40-item menu near the bottom of a fullscreen
// window under sway (issue #56; run it with the output at scale 1.5 too,
// `swaymsg output HEADLESS-1 scale 1.5`). The compositor shrinks the
// popup to the screen (AdjustResizeY), the menu scrolls inside it, and
// End and the wheel bring the last item into view on screen.
func TestTallMenuE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 and WAYLAND_DISPLAY to a sway headless session")
	}
	app := window.NewApp()
	if app.Err() != nil {
		t.Fatal(app.Err())
	}
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "tall menu", AppID: "radui-tallmenu-e2e", Width: 420, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	r.SetContent(NewLabel("content"))
	pump := func() {
		end := time.Now().Add(3 * time.Second)
		for time.Now().Before(end) {
			for ev := range app.PollTimeout(10 * time.Millisecond) {
				r.Handle(ev)
			}
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			if r.Deadline() != 0 && !w.FramePending() {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
		for ev := range app.PollTimeout(10 * time.Millisecond) {
			r.Handle(ev)
		}
		r.Frame()
	}
	pump()
	w.SetFullscreen(true)
	for end := time.Now().Add(3 * time.Second); !w.State().Fullscreen && time.Now().Before(end); {
		pump()
	}
	if !w.State().Fullscreen {
		t.Skip("window did not go fullscreen")
	}
	pump()
	sw, sh := w.Size()
	t.Logf("screen %dx%d logical at scale %v", sw, sh, w.Scale())

	var picked string
	const n = 40 // taller than the screen at scale 1 too
	items := make([]*MenuItem, n)
	for i := range items {
		label := fmt.Sprintf("Item %d", i+1)
		items[i] = &MenuItem{Label: label, Action: func() { picked = label }}
	}
	// A button-sized anchor near the bottom right: a point anchor needs
	// the issue #55 fix.
	r.PopupMenuAt(items, gfx.Rect{X: float64(sw) - 250, Y: float64(sh) - 60, W: 80, H: 24}, window.PopupBelow, nil)
	pump()
	if len(r.layers) != 1 || r.layers[0].win == nil {
		t.Fatal("menu has no popup")
	}
	l := r.layers[0]
	m := l.Widget.(*menu)
	if full := m.contentH() + 2*menuPad; full <= float64(sh) {
		t.Skipf("menu (%v) fits the %d-high screen", full, sh)
	}
	mr := m.WindowRect()
	t.Logf("menu at %v, popup %v", mr, l.origin)
	if mr.Y < -0.5 || mr.Y+mr.H > float64(sh)+0.5 {
		t.Fatalf("menu %v runs off the %d-high screen", mr, sh)
	}
	if !m.scrolling {
		t.Fatal("menu cut to the screen does not scroll")
	}
	onScreen := func(i int) bool {
		y0, y1 := mr.Y+m.rowY[i], mr.Y+m.rowY[i+1]
		return menuRowVisible(m, i) && y0 >= 0 && y1 <= float64(sh)
	}
	if onScreen(n - 1) {
		t.Fatal("last item on screen before scrolling")
	}
	// The wheel scrolls the last item onto the screen.
	c := gfx.Point{X: mr.X + mr.W/2, Y: mr.Y + mr.H/2}
	for k := 0; k < 60 && !onScreen(n-1); k++ {
		r.Handle(window.ScrollEvent{Window: l.win.(*window.Window), X: c.X - l.origin.X, Y: c.Y - l.origin.Y, DY: 1})
	}
	pump()
	if !onScreen(n - 1) {
		t.Fatalf("wheel: last item not on screen (scroll %v of %v)", m.scroll, m.maxScroll())
	}
	// Home then End with the keyboard.
	press(r, window.KeyHome, 0)
	pump()
	if m.hover != 0 || !onScreen(0) {
		t.Fatalf("Home: hover %d", m.hover)
	}
	press(r, window.KeyEnd, 0)
	pump()
	if m.hover != n-1 || !onScreen(n-1) {
		t.Fatalf("End: hover %d, on screen %v", m.hover, onScreen(n-1))
	}
	press(r, window.KeyEnter, 0)
	pump()
	if picked != "Item 40" {
		t.Fatalf("picked %q, want Item 40", picked)
	}
}
