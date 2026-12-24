//go:build linux

package dock

import (
	"context"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// TestX11DockLinkedE2E moves a panel between the docks of two real
// windows of one RunApp with the X server's pointer (XTEST), moves it
// back with the menu item, moves it again out of a floating window, and
// closes the second window while it holds the panel. Run it under Xvfb:
//
//	RADUI_E2E=1 xvfb-run go test -run X11 ./widget/dock
func TestX11DockLinkedE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()

	g := &Group{}
	field := widget.NewTextField("")
	field.SetText("kept")
	newDock := func(id string, content widget.Widget) *Dock {
		return New([]*Panel{{ID: id, Title: "Panel " + id, Content: content}},
			Layout{Root: Node{Children: []Node{{Panels: []string{id}}, {Center: true, Fill: true}}}},
			&Options{Center: widget.NewTextField(""), Group: g})
	}
	one, two := newDock("a", field), newDock("x", widget.NewLabel("x"))
	var app *widget.App
	var r1, r2 *widget.Root
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	done := make(chan struct{})

	// on runs fn on the UI goroutine and waits for it.
	ready := make(chan struct{})
	on := func(fn func()) {
		ran := make(chan struct{})
		r1.Post(func() { fn(); close(ran) })
		select {
		case <-ran:
		case <-ctx.Done():
			t.Error("the app stopped answering")
		}
	}
	// screen returns the desktop point at p of r's window.
	screen := func(r *widget.Root, p gfx.Point) (int16, int16) {
		x, y, ok := r.Window().ScreenPosition()
		if !ok {
			t.Error("no screen position")
		}
		return int16(x + int(p.X)), int16(y + int(p.Y))
	}
	move := func(x, y int16) {
		ctl.FakeInput(x11.EvMotionNotify, 0, x, y)
		ctl.Sync()
		time.Sleep(20 * time.Millisecond)
	}
	button := func(typ uint8) {
		ctl.FakeInput(typ, 1, 0, 0)
		ctl.Sync()
		time.Sleep(100 * time.Millisecond)
	}
	// until waits for cond, asked on the UI goroutine.
	until := func(what string, cond func() bool) bool {
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			ok := false
			on(func() { ok = cond() })
			if ok {
				return true
			}
		}
		t.Error("timed out waiting for " + what)
		return false
	}

	go func() {
		defer close(done)
		select {
		case <-ready:
		case <-ctx.Done():
			return
		}
		defer func() { on(func() { app.Quit() }) }()
		time.Sleep(700 * time.Millisecond)

		var x0, y0, x1, y1 int16
		on(func() {
			gv := one.groups[one.m.group("a")]
			wr, tr := gv.tabs.WindowRect(), gv.tabs.TabRect(0)
			x0, y0 = screen(r1, gfx.Point{X: wr.X + tr.X + tr.W/2, Y: wr.Y + tr.Y + tr.H/2})
			x1, y1 = screen(r2, winCenter(two.groups[two.m.group("x")]))
		})
		move(x0, y0)
		button(x11.EvButtonPress)
		for i := int16(1); i <= 8; i++ {
			move(x0, y0+i*15)
		}
		for i := int16(1); i <= 20; i++ {
			move(x0+(x1-x0)*i/20, y0+120+(y1-y0-120)*i/20)
		}
		move(x1+1, y1)
		button(x11.EvButtonRelease)
		if !until("the drag to move the panel", func() bool { return two.panels["a"] != nil }) {
			return
		}
		time.Sleep(300 * time.Millisecond)
		on(func() {
			if got := layStr(two); got != "H([x a*] C)" {
				t.Errorf("window two: %s", got)
			}
			if one.panels["a"] != nil || len(one.m.floats) != 0 || field.Root() != r2 || field.Text() != "kept" {
				t.Errorf("window one: %s, floats %d, holds a %t, content in %p (r1 %p, r2 %p), text %q",
					layStr(one), len(one.m.floats), one.panels["a"] != nil, field.Root(), r1, r2, field.Text())
			}
			if r1.Dragging() != nil || r2.Dragging() != nil {
				t.Error("a drag is still running")
			}
		})

		// The menu item, with the window's real title, and back.
		on(func() {
			for _, it := range two.linkItems("a") {
				if it.Label == "Move to radgo linked one" {
					it.Action()
					return
				}
			}
			t.Errorf("no item to window one: %v", two.linkItems("a"))
		})
		if !until("the menu to move it back", func() bool { return field.Root() == r1 }) {
			return
		}

		// Float it and drag its only tab onto window two: the floating
		// window the drag started in closes, and the drag still ends.
		on(func() {
			if !one.Float("a") {
				t.Error("Float")
			}
		})
		time.Sleep(700 * time.Millisecond)
		var float *widget.Root
		on(func() {
			for _, fv := range one.floats {
				float = fv.root
				tabs := one.groups[fv.f.root].tabs
				wr, tr := tabs.WindowRect(), tabs.TabRect(0)
				x0, y0 = screen(float, gfx.Point{X: wr.X + tr.X + tr.W/2, Y: wr.Y + tr.Y + tr.H/2})
			}
			x1, y1 = screen(r2, winCenter(two.groups[two.m.group("x")]))
		})
		if float == nil {
			t.Error("no floating window")
			return
		}
		move(x0, y0)
		button(x11.EvButtonPress)
		for i := int16(1); i <= 8; i++ {
			move(x0, y0+i*15)
		}
		for i := int16(1); i <= 20; i++ {
			move(x0+(x1-x0)*i/20, y0+120+(y1-y0-120)*i/20)
		}
		move(x1+1, y1)
		button(x11.EvButtonRelease)
		if !until("the drag out of the float", func() bool { return two.panels["a"] != nil && field.Root() == r2 }) {
			return
		}
		time.Sleep(300 * time.Millisecond)
		on(func() {
			if len(one.m.floats) != 0 || len(two.m.floats) != 0 || !float.Window().Closed() {
				t.Errorf("floats left: %d, %d", len(one.m.floats), len(two.m.floats))
			}
		})

		// Close the window while it holds the panel: it comes home.
		on(func() { r2.Close() })
		// It left a floating window, so it comes home to one.
		until("the closed window to give it back", func() bool {
			return one.panels["a"] != nil && one.Floating("a") && field.Root() != nil && field.Root() != r2
		})
	}()

	err = widget.RunApp(ctx, &widget.AppOptions{Window: window.Options{
		Title: "radgo linked one", Width: 500, Height: 400, Positioned: true, ScreenX: 0, ScreenY: 0,
	}}, func(r *widget.Root) widget.Widget {
		app, r1 = r.App(), r
		var err error
		r2, err = app.OpenWindow(window.Options{
			Title: "radgo linked two", Width: 500, Height: 400, Positioned: true, ScreenX: 600, ScreenY: 0,
		}, func(*widget.Root) widget.Widget { return two })
		if err != nil {
			t.Error(err)
		}
		close(ready)
		return one
	})
	if err != nil {
		t.Fatal(err)
	}
	<-done
}

// TestX11DockLinkedQuitE2E closes the main of two real windows, whose
// OnClose calls App.Quit: every panel stays in the dock it was in, for the
// layouts the app saves.
func TestX11DockLinkedQuitE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	// A connection of the test's own: an Xvfb whose last client left resets,
	// and refuses new ones for a moment.
	ctl, err := x11.Dial()
	for end := time.Now().Add(5 * time.Second); err != nil && time.Now().Before(end); ctl, err = x11.Dial() {
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	g := &Group{}
	one, two := newLinked(t, g, "H([a b] C)", "a", "b"), newLinked(t, g, "H(C [x y])", "x", "y")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err = widget.RunApp(ctx, &widget.AppOptions{Window: window.Options{Title: "main", Width: 400, Height: 300}},
		func(r *widget.Root) widget.Widget {
			r.OnClose = func() bool { r.App().Quit(); return true }
			if _, err := r.App().OpenWindow(window.Options{Title: "tools", Width: 400, Height: 300},
				func(*widget.Root) widget.Widget { return two.d }); err != nil {
				t.Error(err)
			}
			r.After(500*time.Millisecond, func() {
				if !one.d.Move("x", "a", Tab) || !two.d.Move("b", "y", Tab) {
					t.Error("Move")
				}
				one.changes, two.changes = 0, 0
				r.Close()
			})
			return one.d
		})
	if err != nil {
		t.Fatal(err)
	}
	wantLayout(t, one, "H([a x*] C)")
	wantLayout(t, two, "H(C [y b*])")
	if one.changes != 0 || two.changes != 0 {
		t.Errorf("OnChange ran %d and %d times", one.changes, two.changes)
	}
}
