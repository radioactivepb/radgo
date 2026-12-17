//go:build linux

package window

import (
	"errors"
	"image"
	"testing"
)

func TestWaylandFakeSizeIconMonitors(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	s := newWlFake(t, wlFakeOptions{Icons: true, XdgOutput: true, Outputs: []wlFakeOutput{
		{name: 20, w: 3840, h: 2160, scale: 2, lw: 2560, lh: 1440, refresh: 60000, model: "Wide", output: "DP-1"},
		{name: 21, w: 1920, h: 1080, scale: 1, lx: 2560, lw: 1920, lh: 1080, refresh: 144000, model: "Fast", output: "HDMI-A-1"},
	}})
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	ms, err := a.Monitors()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].Name != "DP-1" || !ms[0].Primary || ms[0].Scale != 1.5 || ms[0].Bounds.W != 2560 ||
		ms[1].Name != "HDMI-A-1" || ms[1].Bounds.X != 2560 || ms[1].RefreshHz != 144 {
		t.Fatalf("monitors %+v", ms)
	}
	w, err := a.NewWindow(Options{Title: "fake", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	ww := w.be.(*wlWindow) // client-side decorations: the fake has no decoration manager
	if _, ok := w.Monitor(); ok {
		t.Error("monitor before wl_surface.enter")
	}
	s.send(ww.surface.ID(), 0, s.boundOutput(21)) // wl_surface.enter
	wlPump(t, a, "enter", func() bool { _, ok := w.Monitor(); return ok })
	if m, _ := w.Monitor(); m.Name != "HDMI-A-1" {
		t.Errorf("window monitor %+v", m)
	}

	// The compositor picks a size first.
	configure := func(width, height int32, serial uint32) {
		s.send(s.top, 0, width, height, []uint32{4}) // activated
		s.send(s.xsurf, 0, serial)
	}
	configure(640, 480, 2)
	wlPump(t, a, "first size", func() bool { gw, _ := w.Size(); return gw == 640 })

	// SetSize: a new window geometry and a ResizeEvent.
	for range a.PollTimeout(0) {
	}
	if err := w.SetSize(500, 400); err != nil {
		t.Fatal(err)
	}
	if gw, gh := w.Size(); gw != 500 || gh != 400 {
		t.Fatalf("size %dx%d", gw, gh)
	}
	evs := wlPump(t, a, "geometry", func() bool {
		for _, r := range s.requests("xdg_surface") {
			if r.op == 3 && int32(wle.Uint32(r.args[8:])) == 500 {
				return true
			}
		}
		return false
	})
	if len(evs) == 0 {
		t.Error("no ResizeEvent after SetSize")
	} else if r, ok := evs[0].(ResizeEvent); !ok || r.Width != 500 || r.Height != 400 {
		t.Errorf("first event %#v", evs[0])
	}
	// The compositor repeats its last size (on a focus change): kept.
	configure(640, 480, 3)
	wlPump(t, a, "repeated configure", func() bool { return s.acked(3) })
	if gw, gh := w.Size(); gw != 500 || gh != 400 {
		t.Errorf("size %dx%d after a repeated configure, want 500x400", gw, gh)
	}
	// An interactive resize wins.
	configure(700, 520, 4)
	wlPump(t, a, "resize", func() bool { gw, _ := w.Size(); return gw == 700 })
	// Maximized: SetSize is dropped.
	s.send(s.top, 0, int32(1000), int32(800), []uint32{1, 4})
	s.send(s.xsurf, 0, uint32(5))
	wlPump(t, a, "maximize", func() bool { return w.State().Maximized })
	if err := w.SetSize(300, 300); err != nil {
		t.Fatal(err)
	}
	if gw, _ := w.Size(); gw != 1000 {
		t.Errorf("maximized window resized to width %d", gw)
	}

	// SetIcon: create_icon, two add_buffers, set_icon.
	if err := w.SetIcon(demoIconImage(16), demoIconImage(32)); err != nil {
		t.Fatal(err)
	}
	wlPump(t, a, "icon", func() bool {
		return len(s.requests("xdg_toplevel_icon_v1")) >= 3 && len(s.requests("xdg_toplevel_icon_manager_v1")) >= 2
	})
	var adds int
	for _, r := range s.requests("xdg_toplevel_icon_v1") {
		if r.op == 2 {
			adds++
		}
	}
	if adds != 2 {
		t.Errorf("%d add_buffer requests", adds)
	}

	// The output goes away: a MonitorEvent, and the window's monitor goes.
	for range a.PollTimeout(0) {
	}
	s.send(2, 1, uint32(21)) // wl_registry.global_remove; the registry is id 2
	evs = wlPump(t, a, "removal", func() bool { ms, _ := a.Monitors(); return len(ms) == 1 })
	var list, win bool
	for _, e := range evs {
		if me, ok := e.(MonitorEvent); ok {
			list = list || me.Window == nil
			win = win || me.Window == w
		}
	}
	if !list || !win {
		t.Errorf("events %#v", evs)
	}
	if _, ok := w.Monitor(); ok {
		t.Error("window still on the removed output")
	}
}

func TestWaylandFakeNoIconProtocol(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	newWlFake(t, wlFakeOptions{Outputs: []wlFakeOutput{{name: 9, w: 2048, h: 1536, scale: 2, output: "eDP-1"}}})
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetIcon(demoIconImage(16)); !errors.Is(err, ErrIconUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("SetIcon without xdg-toplevel-icon: %v", err)
	}
	// wl_output only: the mode over the scale.
	ms, _ := a.Monitors()
	if len(ms) != 1 || ms[0].Bounds.W != 1024 || ms[0].Bounds.H != 768 || ms[0].Scale != 2 {
		t.Errorf("monitors %+v", ms)
	}
}

func demoIconImage(n int) image.Image { return image.NewNRGBA(image.Rect(0, 0, n, n)) }
