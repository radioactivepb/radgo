//go:build linux

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/wltest"
)

// TestPopupOverMenuE2E opens a popup without a grab over a menu, types, and
// clicks outside the app. On Mutter that click ended the app (#577). The menu
// keeps the keys meanwhile. It runs under a headless Mutter of 1280x800 with
// RADUI_E2E=1 and wltest.MutterBusEnv.
func TestPopupOverMenuE2E(t *testing.T) {
	needWaylandE2E(t, "headless Mutter")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	if b, ok := a.be.(*wlBackend); !ok || !b.mutter {
		t.Skip("only Mutter needs this")
	}
	p, err := wltest.NewPointer(1280, 800)
	if err != nil {
		t.Skip(err)
	}
	defer p.Close()
	w, err := a.NewWindow(Options{Title: "over a menu", Width: 900, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	var open []*Window
	var evs []Event
	run := func(d time.Duration) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); {
			for e := range a.PollTimeout(20 * time.Millisecond) {
				evs = append(evs, e)
			}
			for _, x := range append([]*Window{w}, open...) {
				if !x.Closed() && x.NeedsFrame() && !x.FramePending() {
					x.Framebuffer().Clear(gfxWhite)
					x.Present()
				}
			}
			if a.Err() != nil {
				t.Fatal(a.Err())
			}
		}
	}
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	popup := func(over *Window, grab, passive bool) *Window {
		t.Helper()
		x, err := over.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 100, Y: 100, W: 60, H: 20}, Width: 200, Height: 150, Grab: grab, Passive: passive})
		do(err)
		open = append(open, x)
		return x
	}
	closed := func(x *Window) (n int) {
		for _, e := range evs {
			if e, ok := e.(CloseEvent); ok && e.Window == x {
				n++
			}
		}
		return n
	}
	outside := func() {
		t.Helper()
		do(p.MoveTo(1278, 798))
		run(100 * time.Millisecond)
		do(p.Button(0x110, true))
		do(p.Button(0x110, false))
		run(300 * time.Millisecond)
	}
	run(500 * time.Millisecond)
	do(p.Key(30, true)) // the seat has a keyboard from the first key on
	do(p.Key(30, false))
	run(300 * time.Millisecond)

	for _, step := range []string{"after a click", "after a key", "a second time", "over another", "beside another", "a tooltip"} {
		open, evs = nil, nil
		do(p.MoveTo(640, 400))
		run(100 * time.Millisecond)
		do(p.Button(0x110, true))
		do(p.Button(0x110, false))
		run(200 * time.Millisecond)
		menu := popup(w, true, false)
		run(300 * time.Millisecond)
		if !menu.Focused() {
			t.Fatalf("%s: the menu has no keyboard", step)
		}
		if step != "after a click" {
			do(p.Key(30, true))
			do(p.Key(30, false))
			run(100 * time.Millisecond)
		}
		evs = nil
		list := popup(menu, false, step == "a tooltip")
		run(300 * time.Millisecond)
		switch step {
		case "a second time":
			list.Close()
			run(200 * time.Millisecond)
			list = popup(menu, false, false)
			run(300 * time.Millisecond)
		case "over another":
			popup(list, false, false)
			run(300 * time.Millisecond)
		case "beside another":
			popup(menu, false, false)
			run(300 * time.Millisecond)
			if closed(list) != 1 {
				t.Errorf("%s: the first popup has %d CloseEvents", step, closed(list))
			}
			list.Close()
			evs = nil
			list = open[len(open)-1]
		}
		if n := closed(list) + closed(menu); n > 0 {
			t.Errorf("%s: %d popups closed by themselves", step, n)
		}
		if !list.be.(*wlWindow).quiet.on {
			t.Errorf("%s: Mutter gave no quiet grab", step)
		}
		do(p.Key(31, true))
		do(p.Key(31, false))
		run(150 * time.Millisecond)
		keys := 0
		for _, e := range evs {
			switch e := e.(type) {
			case FocusEvent:
				t.Errorf("%s: focus of the menu %v: %v", step, e.Window == menu, e.Focused)
			case KeyEvent:
				if keys++; e.Window != menu {
					t.Errorf("%s: a key went to another window than the menu", step)
				}
			}
		}
		if keys != 2 {
			t.Errorf("%s: %d key events, want 2", step, keys)
		}
		outside()
		if closed(menu) != 1 {
			t.Errorf("%s: the menu has %d CloseEvents after a click outside", step, closed(menu))
		}
		if closed(list) != 1 {
			t.Errorf("%s: the popup over it has %d CloseEvents", step, closed(list))
		}
		for i := len(open) - 1; i >= 0; i-- {
			open[i].Close()
		}
		run(200 * time.Millisecond)
	}
}
