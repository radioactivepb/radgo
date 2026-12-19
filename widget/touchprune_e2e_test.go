//go:build linux

package widget

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

// TestTouchPrunePopupE2E: a finger down on a popup layer's window whose
// layer is then popped gets no TouchUp (the window is gone). The next
// TouchDown on the main window cancels it (touchPrune), so a tap and a
// mouse click on the main window still work (#302). Needs a Wayland
// compositor (headless Weston or sway): the popup must be a real
// window, and touchPrune only looks at a *window.Window host.
func TestTouchPrunePopupE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and WAYLAND_DISPLAY to a headless compositor")
	}
	app := window.NewApp()
	if app.Err() != nil {
		t.Skip(app.Err())
	}
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "touch prune", AppID: "radui-touchprune-e2e", Width: 400, Height: 300})
	if err != nil {
		t.Skip(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	r.NativePopups = true
	clicks := 0
	btn := NewButton("Main", func() { clicks++ })
	r.SetContent(Column(btn, NewSpacer()).WithAlign(AlignStart))
	pump := func() {
		end := time.Now().Add(2 * time.Second)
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
	}
	pump()

	popBtn := NewButton("In the popup", nil)
	l := &Layer{Widget: popBtn, Pos: gfx.Point{X: 200, Y: 150}}
	r.Push(l)
	pump()
	pw, ok := l.win.(*window.Window)
	if l.win == nil || !ok {
		t.Skipf("no popup window for the layer (native %v)", l.native)
	}
	// A finger goes down on the popup, then the layer goes away before
	// it lifts: its window reports nothing more about that finger.
	r.Handle(window.TouchEvent{Kind: window.TouchDown, ID: 7, X: 10, Y: 10, Window: pw})
	if len(r.touch.pts) != 1 || r.touch.pts[0].win != pw {
		t.Fatalf("finger on the popup not tracked: %+v", r.touch.pts)
	}
	r.Pop(l)
	pump()

	// A tap on the main window's button, with the pointer events the
	// window emulates for the first finger (see fingers in touch_test).
	c := btn.WindowRect()
	x, y := c.X+c.W/2, c.Y+c.H/2
	r.Handle(window.TouchEvent{Kind: window.TouchDown, ID: 8, X: x, Y: y, Window: w})
	if n := len(r.touch.pts); n != 1 || r.touch.pts[0].id != 8 {
		t.Fatalf("popup finger not cancelled by the next TouchDown: %+v", r.touch.pts)
	}
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y, Window: w})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y, Window: w})
	r.Handle(window.TouchEvent{Kind: window.TouchUp, ID: 8, X: x, Y: y, Window: w})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: x, Y: y, Window: w})
	r.Handle(window.PointerEvent{Kind: window.PointerLeave, X: x, Y: y, Window: w})
	pump()
	if clicks != 1 {
		t.Fatalf("tap after the popup closed: %d clicks, want 1", clicks)
	}
	// And a mouse click.
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y, Window: w})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y, Window: w})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: x, Y: y, Window: w})
	pump()
	if clicks != 2 || len(r.touch.pts) != 0 {
		t.Fatalf("mouse click after the popup closed: %d clicks (want 2), fingers %+v", clicks, r.touch.pts)
	}
}
