//go:build linux

package window

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// titleBarWlFake adds a seat with a pointer and, with deco, an
// xdg-decoration manager to the fake compositor.
type titleBarWlFake struct {
	mu      sync.Mutex
	pointer uint32
}

func (f *titleBarWlFake) hook(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
	u := func(i int) uint32 { return wle.Uint32(a[4*i:]) }
	switch iface {
	case "wl_registry":
		ifc, rest := str(a[4:])
		nid := wle.Uint32(rest[4:])
		s.bind(nid, ifc)
		if ifc == "wl_seat" {
			s.send(nid, 0, uint32(wayland.SeatPointer))
		}
		return true
	case "wl_seat":
		if op == 0 {
			s.bind(u(0), "wl_pointer")
			f.mu.Lock()
			f.pointer = u(0)
			f.mu.Unlock()
		}
		return true
	case "zxdg_decoration_manager_v1":
		if op == 1 {
			s.bind(u(0), "zxdg_toplevel_decoration_v1")
		}
		return true
	}
	return false
}

func (f *titleBarWlFake) ptr() uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pointer
}

func titleBarWlCount(s *wlFake, iface string, op uint16) int {
	n := 0
	for _, r := range s.requests(iface) {
		if r.op == op {
			n++
		}
	}
	return n
}

func TestWaylandFakeCustomTitleBar(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	f := &titleBarWlFake{}
	s := newWlFake(t, wlFakeOptions{
		Globals: []wlFakeGlobal{{"wl_seat", 9}, {"zxdg_decoration_manager_v1", 1}},
		Hook:    f.hook,
	})
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "custom", Width: 300, Height: 200, CustomTitleBar: true})
	if err != nil {
		t.Fatal(err)
	}
	ww := w.be.(*wlWindow)
	wlPump(t, a, "pointer", func() bool { return f.ptr() != 0 })
	modes := []uint32{}
	for _, r := range s.requests("zxdg_toplevel_decoration_v1") {
		if r.op == 1 {
			modes = append(modes, wle.Uint32(r.args))
		}
	}
	if len(modes) != 1 || modes[0] != wayland.DecorationClientSide {
		t.Errorf("set_mode %v, want client-side", modes)
	}
	// The compositor agrees: no title bar of the backend's own, the
	// resize margin stays.
	for _, r := range s.requests("zxdg_toplevel_decoration_v1") {
		s.send(r.id, 0, uint32(wayland.DecorationClientSide))
		break
	}
	wlPump(t, a, "client-side", func() bool { return ww.csd })
	if ww.titleH() != 0 || ww.marginW() == 0 {
		t.Errorf("title %d margin %d, want 0 and the resize margin", ww.titleH(), ww.marginW())
	}
	w.SetTitleBarAreas(
		TitleBarArea{gfx.Rect{W: 300, H: 30}, TitleBarDrag},
		TitleBarArea{gfx.Rect{X: 10, W: 50, H: 30}, TitleBarClient},
	)
	m := float64(ww.marginW())
	surf := ww.surface.ID()
	ptr := f.ptr()
	at := func(serial uint32, x, y float64) {
		s.send(ptr, 0, serial, surf, fx(x+m), fx(y+m)) // enter
		s.send(ptr, 5)
	}
	press := func(serial, button uint32) {
		s.send(ptr, 3, serial, uint32(0), button, uint32(1))
		s.send(ptr, 3, serial+1, uint32(0), button, uint32(0))
		s.send(ptr, 5)
	}
	buttons := func(evs []Event) int {
		n := 0
		for _, e := range evs {
			if _, ok := e.(ButtonEvent); ok {
				n++
			}
		}
		return n
	}

	// Empty title bar space moves the window; the app sees no press.
	at(10, 150, 10)
	press(11, wayland.BtnLeft)
	evs := wlPump(t, a, "move", func() bool { return titleBarWlCount(s, "xdg_toplevel", 5) == 1 })
	if n := buttons(evs); n != 0 {
		t.Errorf("%d button events on the drag area", n)
	}
	// A right click there opens the window menu.
	press(13, wayland.BtnRight)
	wlPump(t, a, "window menu", func() bool { return titleBarWlCount(s, "xdg_toplevel", 4) == 1 })
	// A double click maximizes.
	press(15, wayland.BtnLeft)
	wlPump(t, a, "maximize", func() bool { return titleBarWlCount(s, "xdg_toplevel", 9) == 1 })
	// A control in the title bar gets its click.
	s.send(ptr, 2, uint32(0), fx(20+m), fx(10+m)) // motion
	s.send(ptr, 5)
	press(17, wayland.BtnLeft)
	clicks := func(what string) {
		t.Helper()
		var got []Event
		for i := 0; i < 200 && buttons(got) < 2; i++ {
			got = append(got, titleBarWlPumpFor(a, 10)...)
		}
		if buttons(got) != 2 {
			t.Fatalf("%s: events %#v, want a press and a release", what, got)
		}
	}
	clicks("control click")
	// Below the title bar is content.
	s.send(ptr, 2, uint32(0), fx(150+m), fx(100+m))
	s.send(ptr, 5)
	press(19, wayland.BtnLeft)
	clicks("content click")
	if n := titleBarWlCount(s, "xdg_toplevel", 5); n != 1 {
		t.Errorf("%d moves, want 1", n)
	}
	// Areas changed under a still pointer take effect at the next press.
	w.SetTitleBarAreas(TitleBarArea{gfx.Rect{W: 300, H: 200}, TitleBarDrag})
	press(21, wayland.BtnLeft)
	wlPump(t, a, "move after SetTitleBarAreas", func() bool { return titleBarWlCount(s, "xdg_toplevel", 5) == 2 })
	if err := a.Err(); err != nil {
		t.Fatal(err)
	}
}

// Areas that change under a still pointer move it between the content
// and the title bar at once: the compositor sends no motion to say so,
// and a press, a scroll and the cursor's shape all depend on it (#466).
func TestWaylandFakeTitleBarAreasUnderStillPointer(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	f := &titleBarWlFake{}
	s := newWlFake(t, wlFakeOptions{
		Globals: []wlFakeGlobal{{"wl_seat", 9}, {"zxdg_decoration_manager_v1", 1}},
		Hook:    f.hook,
	})
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	// PreferSystemTitleBar, so that the compositor can take the title bar
	// over further down.
	w, err := a.NewWindow(Options{Title: "custom", Width: 300, Height: 200, CustomTitleBar: true, PreferSystemTitleBar: true})
	if err != nil {
		t.Fatal(err)
	}
	ww := w.be.(*wlWindow)
	wlPump(t, a, "pointer", func() bool { return f.ptr() != 0 && len(s.requests("zxdg_toplevel_decoration_v1")) > 0 })
	w.SetCursor(CursorCrosshair)
	drag := TitleBarArea{gfx.Rect{W: 300, H: 30}, TitleBarDrag}
	deco := s.requests("zxdg_toplevel_decoration_v1")[0].id
	s.send(deco, 0, uint32(wayland.DecorationClientSide))
	wlPump(t, a, "client-side", func() bool { return ww.csd })
	w.SetTitleBarAreas(drag)
	m := float64(ww.marginW())
	if m == 0 {
		t.Fatal("no resize margin, want the app's own frame")
	}
	surf, ptr := ww.surface.ID(), f.ptr()

	// words are the input events among evs, one word each.
	words := func(evs []Event) (out []string) {
		for _, e := range evs {
			switch e := e.(type) {
			case PointerEvent:
				out = append(out, fmt.Sprintf("%s(%g,%g)", map[PointerKind]string{PointerEnter: "enter", PointerLeave: "leave", PointerMove: "move"}[e.Kind], e.X, e.Y))
			case ButtonEvent:
				out = append(out, map[bool]string{true: "down", false: "up"}[e.Pressed])
			case ScrollEvent:
				out = append(out, "scroll")
			}
		}
		return out
	}
	// want waits for the app to have been given events, then a moment
	// longer for any that should not come.
	want := func(what, events string) {
		t.Helper()
		var got []string
		for end := time.Now().Add(2 * time.Second); len(got) < len(strings.Fields(events)) && time.Now().Before(end); {
			got = append(got, words(titleBarWlPumpFor(a, 10))...)
		}
		got = append(got, words(titleBarWlPumpFor(a, 50))...)
		if g := strings.Join(got, " "); g != events {
			t.Errorf("%s: the app got %q, want %q", what, g, events)
		}
	}
	button := func(serial, state uint32) {
		s.send(ptr, 3, serial, uint32(0), uint32(wayland.BtnLeft), state)
		s.send(ptr, 5)
	}
	press := func(serial uint32) {
		button(serial, 1)
		button(serial+1, 0)
	}
	scroll := func() {
		s.send(ptr, 4, uint32(0), uint32(0), fx(10)) // axis, vertical
		s.send(ptr, 5)
	}
	moves := func() int { return titleBarWlCount(s, "xdg_toplevel", 5) }

	titleBarWlPumpFor(a, 50)                             // what opening the window queued
	s.send(ptr, 0, uint32(10), surf, fx(10+m), fx(10+m)) // enter
	s.send(ptr, 5)
	want("on the drag area", "")
	if c := ww.effectiveCursor(); c != CursorDefault {
		t.Errorf("cursor %v on the drag area, want the default", c)
	}

	// The area is taken away, as when a menu opens.
	w.SetTitleBarAreas()
	want("area taken away", "enter(10,10)")
	if c := ww.effectiveCursor(); c != CursorCrosshair {
		t.Errorf("cursor %v over the content, want the app's", c)
	}
	press(11)
	want("press where the area was", "down up move(10,10)") // the release looks again
	scroll()
	want("scroll where the area was", "scroll")
	w.SetTitleBarAreas()
	want("the same areas again", "")

	// And put back.
	w.SetTitleBarAreas(drag)
	want("area put back", "leave(10,10)")
	if c := ww.effectiveCursor(); c != CursorDefault {
		t.Errorf("cursor %v back on the drag area, want the default", c)
	}
	n := moves()
	press(13)
	evs := wlPump(t, a, "move from the area put back", func() bool { return moves() == n+1 })
	if g := words(evs); len(g) != 0 {
		t.Errorf("press on the area: the app got %q, want nothing", g)
	}
	want("press on the area", "")

	// A button held on the content stays the app's, whatever the areas
	// become, until it is released.
	w.SetTitleBarAreas()
	want("area taken away again", "enter(10,10)")
	button(15, 1)
	want("button down", "down")
	w.SetTitleBarAreas(drag)
	want("area put back under a held button", "")
	button(16, 0)
	want("button up", "up leave(10,10)")

	// The compositor takes the title bar over: the areas stop applying,
	// then apply again when it hands it back.
	s.send(deco, 0, uint32(wayland.DecorationServerSide))
	want("title bar the compositor's", fmt.Sprintf("enter(%g,%g)", 10+m, 10+m)) // no margin now
	press(19)
	want("press with the compositor's title bar", fmt.Sprintf("down up move(%g,%g)", 10+m, 10+m))
	s.send(deco, 0, uint32(wayland.DecorationClientSide))
	want("title bar the app's again", "leave(10,10)")

	// No pointer on the window, nothing to report.
	s.send(ptr, 1, uint32(17), surf) // leave
	s.send(ptr, 5)
	want("pointer gone", "")
	w.SetTitleBarAreas()
	want("areas changed with the pointer elsewhere", "")
	if err := a.Err(); err != nil {
		t.Fatal(err)
	}
}

// titleBarWlPumpFor polls a for about ms milliseconds and returns the events.
func titleBarWlPumpFor(a *App, ms int) []Event {
	var evs []Event
	for range max(ms/10, 1) {
		for e := range a.PollTimeout(10 * 1e6) {
			evs = append(evs, e)
		}
	}
	return evs
}
