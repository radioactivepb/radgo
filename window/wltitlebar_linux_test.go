//go:build linux

package window

import (
	"sync"
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/platform/wayland"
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
