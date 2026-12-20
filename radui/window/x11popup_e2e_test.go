//go:build linux

package window

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/internal/x11"
)

// TestX11PopupE2E opens popups on Xvfb: one past the window's edge, read
// back from the screen; one clamped to the screen; grabbing popups
// dismissed by a click outside the app; a passive one input falls
// through; and an ARGB one under a (pretend) compositing manager.
//
//	Xvfb :99 -screen 0 1280x800x24 & RADUI_E2E=1 DISPLAY=:99 go test -run X11Popup ./window
func TestX11PopupE2E(t *testing.T) {
	needX11E2E(t)
	t.Setenv("RADUI_X11_NOARGB", "")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	xb := a.be.(*x11Backend)
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	root := ctl.Screen().Root
	sw, sh := int(ctl.Screen().WidthPx), int(ctl.Screen().HeightPx)

	var got []Event
	poll := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				got = append(got, e)
			}
		}
	}
	waitFor := func(what string, ok func(Event) bool) {
		t.Helper()
		for i, e := range got {
			if ok(e) {
				got = got[i+1:]
				return
			}
		}
		got = got[:0]
		end := time.Now().Add(3 * time.Second)
		for time.Now().Before(end) {
			for e := range a.PollTimeout(20 * time.Millisecond) {
				if ok(e) {
					return
				}
				got = append(got, e)
			}
		}
		t.Fatalf("no %s; events: %#v", what, got)
	}
	paint := func(w *Window, c gfx.Color) {
		t.Helper()
		end := time.Now().Add(2 * time.Second)
		for w.FramePending() && time.Now().Before(end) {
			poll(10 * time.Millisecond)
		}
		w.Framebuffer().Clear(c)
		if err := w.Present(); err != nil {
			t.Fatal(err)
		}
		poll(100 * time.Millisecond)
	}
	screenPixel := func(x, y int) [3]byte {
		t.Helper()
		b, err := ctl.GetImage(root, int16(x), int16(y), 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		return [3]byte{b[2], b[1], b[0]}
	}
	red, blue := [3]byte{255, 0, 0}, [3]byte{0, 0, 255}

	w, err := a.NewWindow(Options{Title: "popups", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	id := uint32(w.Native())
	ctl.ConfigureWindow(id, x11.Values{{Bit: x11.ConfigX, Val: 100}, {Bit: x11.ConfigY, Val: 100}})
	ctl.Sync()
	poll(200 * time.Millisecond)
	paint(w, gfx.RGB(255, 0, 0))
	ox, oy, _ := ctl.TranslateCoordinates(id, root, 0, 0)
	wx, wy := int(ox), int(oy)
	if p := screenPixel(wx+150, wy+100); p != red {
		t.Fatalf("window pixel %v, want red", p)
	}

	// A dropdown under an anchor near the bottom right corner extends
	// past the window's edges.
	p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 250, Y: 150, W: 40, H: 20}, Width: 120, Height: 100, Margin: 10})
	if err != nil {
		t.Fatal(err)
	}
	waitFor("popup ResizeEvent", func(e Event) bool {
		r, ok := e.(ResizeEvent)
		return ok && r.Window == p && r.Width == 140 && r.Height == 120
	})
	if x, y := p.Position(); x != 240 || y != 160 {
		t.Errorf("popup at %d,%d, want 240,160", x, y)
	}
	paint(p, gfx.RGB(0, 0, 255))
	if px := screenPixel(wx+360, wy+260); px != blue { // inside the popup, outside the window
		t.Errorf("popup pixel past the window's corner = %v, want blue", px)
	}
	if px := screenPixel(wx+255, wy+175); px != blue {
		t.Errorf("popup pixel over the window = %v, want blue", px)
	}
	if px := screenPixel(wx+245, wy+165); px != red { // the margin is not shown without a compositor
		t.Errorf("margin pixel = %v, want the window's red", px)
	}
	pid := uint32(p.Native())
	typ, _ := ctl.InternAtom("_NET_WM_WINDOW_TYPE", false)
	dropdown, _ := ctl.InternAtom("_NET_WM_WINDOW_TYPE_DROPDOWN_MENU", false)
	if prop, err := ctl.GetProperty(pid, typ, 64); err != nil || len(prop.Uint32s()) != 1 || prop.Uint32s()[0] != dropdown {
		t.Errorf("window type %v %v", prop.Uint32s(), err)
	}
	// Reposition moves it.
	if !p.Reposition(gfx.Rect{X: 10, Y: 10, W: 20, H: 20}, PopupRight, 50, 40) {
		t.Fatal("Reposition refused")
	}
	waitFor("MoveEvent", func(e Event) bool { m, ok := e.(MoveEvent); return ok && m.Window == p && m.X == 20 && m.Y == 0 })
	paint(p, gfx.RGB(0, 0, 255))
	if px := screenPixel(wx+35, wy+25); px != blue {
		t.Errorf("repositioned popup pixel = %v", px)
	}
	p.Close()
	poll(50 * time.Millisecond)

	// Near the screen's right and bottom edges it flips above and slides
	// left, so it stays on the monitor.
	ctl.ConfigureWindow(id, x11.Values{{Bit: x11.ConfigX, Val: uint32(sw - 300)}, {Bit: x11.ConfigY, Val: uint32(sh - 200)}})
	ctl.Sync()
	poll(100 * time.Millisecond)
	q, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 250, Y: 150, W: 40, H: 20}, Width: 120, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	if x, y := q.Position(); x != 300-120 || y != 150-100 {
		t.Errorf("clamped popup at %d,%d, want %d,%d", x, y, 300-120, 50)
	}
	q.Close()
	ctl.ConfigureWindow(id, x11.Values{{Bit: x11.ConfigX, Val: 100}, {Bit: x11.ConfigY, Val: 100}})
	ctl.Sync()
	poll(100 * time.Millisecond)

	// A grabbing menu and its grabbing submenu: a click inside reaches
	// the submenu, a click outside the app dismisses both.
	ctl.FakeInput(x11.EvMotionNotify, 0, int16(wx+20), int16(wy+20))
	ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	ctl.Sync()
	poll(50 * time.Millisecond)
	m, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 20}, Width: 100, Height: 80, Grab: true})
	if err != nil {
		t.Fatal(err)
	}
	if xb.grabber == nil || !xb.ptrGrab || !xb.kbGrab {
		t.Fatalf("no grab: pointer %v keyboard %v", xb.ptrGrab, xb.kbGrab)
	}
	ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	ctl.Sync()
	waitFor("release in the window", func(e Event) bool {
		b, ok := e.(ButtonEvent)
		return ok && !b.Pressed && b.Window == w
	})
	paint(m, gfx.RGB(0, 0, 255))
	sub, err := m.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 40, W: 100, H: 20}, Side: PopupRight, Width: 60, Height: 50, Grab: true})
	if err != nil {
		t.Fatal(err)
	}
	if xb.grabber != sub.be.(*x11Window) {
		t.Fatal("the submenu does not hold the grab")
	}
	paint(sub, gfx.RGB(0, 0, 255))
	sx, sy := sub.Position()
	ctl.FakeInput(x11.EvMotionNotify, 0, int16(wx+sx+10), int16(wy+sy+10))
	ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	ctl.Sync()
	waitFor("press in the submenu", func(e Event) bool {
		b, ok := e.(ButtonEvent)
		return ok && b.Pressed && b.Window == sub && b.X == 10 && b.Y == 10
	})
	// Closing the submenu hands the grab back to the menu.
	sub.Close()
	if xb.grabber != m.be.(*x11Window) || !xb.ptrGrab {
		t.Fatal("the grab did not go back to the menu")
	}
	if xb.xi != nil {
		// The master holding the grab went away while the submenu was
		// open (MPX, #47 review 6166 N8): handing the grab back retries
		// on the client pointer.
		sub, _ = m.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 40, W: 100, H: 20}, Side: PopupRight, Width: 60, Height: 50, Grab: true})
		xb.xiGrab = 0x7ff0 // no such device
		sub.Close()
		if xb.grabber != m.be.(*x11Window) || !xb.ptrGrab || xb.xiGrab != xb.xiPtr {
			t.Fatalf("grab not handed back on the client pointer: pointer %v, master %d, client pointer %d", xb.ptrGrab, xb.xiGrab, xb.xiPtr)
		}
	}
	sub, _ = m.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 40, W: 100, H: 20}, Side: PopupRight, Width: 60, Height: 50, Grab: true})
	paint(sub, gfx.RGB(0, 0, 255))
	ctl.FakeInput(x11.EvMotionNotify, 0, int16(sw-5), int16(sh-5)) // outside the app
	ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	ctl.Sync()
	waitFor("submenu dismissed", func(e Event) bool { c, ok := e.(CloseEvent); return ok && c.Window == sub })
	waitFor("menu dismissed", func(e Event) bool { c, ok := e.(CloseEvent); return ok && c.Window == m })
	if xb.grabber != nil || xb.ptrGrab || xb.kbGrab {
		t.Fatal("grab kept after dismissal")
	}
	sub.Close()
	m.Close()

	// A tooltip lets clicks through to the window.
	tip, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 50, Y: 50}, Width: 80, Height: 30, Passive: true})
	if err != nil {
		t.Fatal(err)
	}
	paint(tip, gfx.RGB(0, 0, 255))
	if px := screenPixel(wx+60, wy+60); px != blue {
		t.Errorf("tooltip pixel = %v", px)
	}
	ctl.FakeInput(x11.EvMotionNotify, 0, int16(wx+60), int16(wy+60))
	ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	ctl.Sync()
	waitFor("click through the tooltip", func(e Event) bool {
		b, ok := e.(ButtonEvent)
		return ok && b.Pressed && b.Window == w && b.X == 60
	})

	// Under a compositing manager the popup is an ARGB window with its
	// margin.
	cm, _ := ctl.InternAtom("_NET_WM_CM_S0", false)
	cmWin, _ := ctl.NewID()
	ctl.CreateWindow(cmWin, root, 0, 0, 1, 1, 0, 0, nil)
	ctl.SetSelectionOwner(cmWin, cm, 0)
	ctl.Sync()
	if _, _, ok := xb.argbVisual(); ok {
		ap, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 100, Y: 100}, Width: 40, Height: 30, Margin: 5})
		if err != nil {
			t.Fatal(err)
		}
		aw := ap.be.(*x11Window)
		if !aw.pop.argb || aw.depth != 32 || aw.pop.offX != 0 || aw.pop.winW != 50 {
			t.Errorf("ARGB popup: argb %v depth %d offset %d width %d", aw.pop.argb, aw.depth, aw.pop.offX, aw.pop.winW)
		}
		paint(ap, gfx.RGB(0, 0, 255))
		b, err := ctl.GetImage(uint32(ap.Native()), 2, 2, 1, 1)
		if err != nil || [3]byte{b[2], b[1], b[0]} != blue {
			t.Errorf("ARGB popup margin pixel % x %v", b, err)
		}
		ap.Close()
	} else {
		t.Log("no depth-32 visual: ARGB popups not tested")
	}
	ctl.DestroyWindow(cmWin)
	ctl.Sync()

	// Popups close with their parent.
	last, _ := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10}, Width: 20, Height: 20})
	lid := uint32(last.Native())
	w.Close()
	if !last.Closed() {
		t.Fatal("popup open after its window closed")
	}
	if _, _, err := ctl.TranslateCoordinates(lid, root, 0, 0); err == nil {
		t.Error("popup window still exists")
	}
	if xb.c.AsyncErrors != 0 {
		t.Fatalf("%d X errors, last %v", xb.c.AsyncErrors, xb.c.LastAsync)
	}
}

func closed(evs []Event, w *Window) bool {
	for _, e := range evs {
		if c, ok := e.(CloseEvent); ok && c.Window == w {
			return true
		}
	}
	return false
}

// TestX11PopupDismissE2E: a grabbing popup is dismissed when the app
// loses the focus or its top-level moves; when another client holds the
// grab, the popup still opens, without grab state, and stays open.
func TestX11PopupDismissE2E(t *testing.T) {
	a, w, ctl, poll := x11E2EWindow(t)
	xb := a.be.(*x11Backend)
	id := uint32(w.Native())
	open := func() *Window {
		t.Helper()
		m, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 20}, Width: 100, Height: 80, Grab: true})
		if err != nil {
			t.Fatal(err)
		}
		if closed(poll(200*time.Millisecond), m) {
			t.Fatal("popup dismissed on opening")
		}
		return m
	}

	// Focus loss.
	ctl.SetInputFocus(id)
	ctl.Sync()
	poll(200 * time.Millisecond)
	m := open()
	other, err := ctl.NewID()
	if err != nil {
		t.Fatal(err)
	}
	ctl.CreateWindow(other, ctl.Screen().Root, 600, 400, 50, 50, 0, 0, nil)
	ctl.MapWindow(other)
	ctl.Sync()
	ctl.SetInputFocus(other)
	ctl.Sync()
	if !closed(poll(300*time.Millisecond), m) {
		t.Error("focus loss did not dismiss the popup")
	}
	if xb.grabber != nil {
		t.Error("grab kept after focus loss")
	}
	m.Close()

	// The top-level moves.
	m = open()
	ctl.ConfigureWindow(id, x11.Values{{Bit: x11.ConfigX, Val: 180}, {Bit: x11.ConfigY, Val: 130}})
	ctl.Sync()
	if !closed(poll(300*time.Millisecond), m) {
		t.Error("moving the top-level did not dismiss the popup")
	}
	m.Close()

	// Another client holds the pointer and the keyboard.
	if st, err := ctl.GrabPointer(other, x11.ButtonPressMask); err != nil || st != x11.GrabSuccess {
		t.Fatalf("GrabPointer: %d %v", st, err)
	}
	if st, err := ctl.GrabKeyboard(other); err != nil || st != x11.GrabSuccess {
		t.Fatalf("GrabKeyboard: %d %v", st, err)
	}
	m = open()
	if xb.grabber != nil || xb.ptrGrab || xb.kbGrab {
		t.Errorf("grab state after a failed grab: grabber %v pointer %v keyboard %v", xb.grabber != nil, xb.ptrGrab, xb.kbGrab)
	}
	ctl.UngrabPointer()
	ctl.UngrabKeyboard()
	ctl.Sync()
	m.Close()
	poll(100 * time.Millisecond)
	if xb.c.AsyncErrors != 0 {
		t.Errorf("%d X errors, last %v", xb.c.AsyncErrors, xb.c.LastAsync)
	}
}

// TestX11ScaleOrderE2E: a new Xft.dpi scale reaches a window before its
// popup and the popup before its own popup, so each popup is placed
// against its parent's new size. With three windows map order can pass
// by chance; TestX11ParentsFirst checks the ordering itself.
func TestX11ScaleOrderE2E(t *testing.T) {
	a, w, _, poll := x11E2EWindow(t)
	xb := a.be.(*x11Backend)
	p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 20, W: 40, H: 20}, Width: 100, Height: 80})
	if err != nil {
		t.Fatal(err)
	}
	q, err := p.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10, W: 40, H: 20}, Side: PopupRight, Width: 60, Height: 50})
	if err != nil {
		t.Fatal(err)
	}
	poll(100 * time.Millisecond)
	names := map[*Window]string{w: "window", p: "popup", q: "sub-popup"}
	for _, s := range []float64{2, 1.5, 1, 1.25} {
		xb.setScale(s)
		var order []string
		for _, e := range poll(50 * time.Millisecond) {
			if se, ok := e.(ScaleEvent); ok && se.Scale == s {
				order = append(order, names[se.Window])
			}
		}
		if got := strings.Join(order, ","); got != "window,popup,sub-popup" {
			t.Fatalf("scale %v: ScaleEvent order %s", s, got)
		}
	}
}
