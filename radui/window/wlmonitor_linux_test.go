//go:build linux

package window

import (
	"image"
	"image/color"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

func TestWlMonitor(t *testing.T) {
	out := wayland.OutputInfo{X: 10, Y: 20, Width: 3840, Height: 2160, RefreshMilliHz: 59940, Scale: 2, Name: "DP-1", Model: "U2720Q"}
	// wl_output only: the mode divided by the integer scale.
	m := wlMonitor(out, nil)
	want := Monitor{Name: "DP-1", Bounds: gfx.Rect{X: 10, Y: 20, W: 1920, H: 1080}, Scale: 2, RefreshHz: 59.94}
	want.WorkArea = want.Bounds
	if m != want {
		t.Errorf("wl_output only:\n got %+v\nwant %+v", m, want)
	}
	// xdg-output: logical geometry, fractional scale from it.
	m = wlMonitor(out, &wayland.XdgOutputInfo{X: -2560, Y: 0, Width: 2560, Height: 1440, Name: "x"})
	if m.Bounds != (gfx.Rect{X: -2560, W: 2560, H: 1440}) || m.Scale != 1.5 || m.Name != "DP-1" {
		t.Errorf("xdg-output: %+v", m)
	}
	// Rotated: the mode's width is the logical height.
	out.Transform = wayland.Transform90
	m = wlMonitor(out, &wayland.XdgOutputInfo{Width: 1440, Height: 2560})
	if m.Scale != 1.5 {
		t.Errorf("rotated scale %v", m.Scale)
	}
	m = wlMonitor(out, nil)
	if m.Bounds.W != 1080 || m.Bounds.H != 1920 {
		t.Errorf("rotated wl_output bounds %+v", m.Bounds)
	}
	// Names: wl_output's, then xdg-output's, then the model.
	out.Name = ""
	if m := wlMonitor(out, &wayland.XdgOutputInfo{Width: 1, Height: 1, Name: "HDMI-A-1"}); m.Name != "HDMI-A-1" {
		t.Errorf("name %q", m.Name)
	}
	if m := wlMonitor(out, nil); m.Name != "U2720Q" || m.Scale != 2 {
		t.Errorf("name %q", m.Name)
	}
	out.Scale, out.RefreshMilliHz = 0, 0
	if m := wlMonitor(out, nil); m.Scale != 1 || m.RefreshHz != 0 {
		t.Errorf("zero scale and refresh: %+v", m)
	}
}

func TestWlMonitorList(t *testing.T) {
	b := &wlBackend{app: &App{}, outputs: map[uint32]*wayland.Output{}, xdgOutputs: map[uint32]*wayland.XdgOutput{},
		outGlobals: map[uint32]uint32{}, windows: map[uint32]*wlWindow{}}
	add := func(global, id uint32, info wayland.OutputInfo) {
		b.outputs[id] = &wayland.Output{Info: info}
		b.outGlobals[global] = id
	}
	add(7, 30, wayland.OutputInfo{Width: 800, Height: 600, Scale: 1, Name: "B"})
	add(3, 40, wayland.OutputInfo{Width: 1024, Height: 768, Scale: 1, Name: "A"})
	add(9, 50, wayland.OutputInfo{}) // not yet described: left out
	ms := b.monitorList()
	if len(ms) != 2 || ms[0].Name != "A" || ms[1].Name != "B" {
		t.Fatalf("list %+v", ms)
	}

	ww := &wlWindow{b: b, w: &Window{app: b.app}, entered: map[uint32]bool{}, top: &wayland.Toplevel{}}
	b.windows[1] = ww
	if _, ok := ww.monitor(); ok {
		t.Error("monitor before enter")
	}
	b.ready = true
	ww.entered[30], ww.entered[40] = true, true
	ww.updateMonitor()
	if m, ok := ww.monitor(); !ok || m.Name != "B" { // equal scales: the lower id
		t.Errorf("monitor %+v %v", m, ok)
	}
	b.outputs[40].Info.Scale = 2
	b.outputsChanged()
	if m, _ := ww.monitor(); m.Name != "A" {
		t.Errorf("monitor %+v after a scale change", m)
	}
	var evs []MonitorEvent
	for _, e := range b.app.queue {
		if me, ok := e.(MonitorEvent); ok {
			evs = append(evs, me)
		}
	}
	if !slices.Equal(evs, []MonitorEvent{{ww.w}, {ww.w}, {nil}}) {
		t.Errorf("events %+v", evs)
	}

	// The output goes away.
	b.app.queue = nil
	b.globalRemoved(3)
	if len(b.monitorList()) != 1 || ww.entered[40] {
		t.Error("removed output still listed or entered")
	}
	if m, _ := ww.monitor(); m.Name != "B" {
		t.Errorf("monitor %+v after removal", m)
	}
	b.globalRemoved(12345) // not an output
}

func TestWlKeepSetSize(t *testing.T) {
	ww := &wlWindow{}
	step := func(pw, ph int, want bool) {
		t.Helper()
		ww.pendW, ww.pendH = pw, ph
		if got := ww.keepSetSize(); got != want {
			t.Errorf("configure %dx%d: keep %v, want %v", pw, ph, got, want)
		}
	}
	step(640, 480, false) // first configure
	ww.sizeSet = true     // SetSize(800, 600)
	step(640, 480, true)  // the compositor repeats its old size
	step(640, 480, true)
	step(800, 600, false) // it took our size
	ww.sizeSet = true
	step(1000, 700, false) // an interactive resize wins
	if ww.sizeSet {
		t.Error("sizeSet kept after a new size")
	}
	ww.sizeSet, ww.maximized = true, true
	step(1000, 700, false) // a state change wins
}

func TestWlSetSizeStates(t *testing.T) {
	a := &App{}
	w := &Window{app: a, width: 300, height: 200, scale: 1}
	ww := &wlWindow{w: w, b: &wlBackend{app: a}, maximized: true}
	if err := ww.setSize(500, 400); err != nil || w.width != 300 || ww.sizeSet {
		t.Errorf("maximized: %v, width %d", err, w.width)
	}
	ww.maximized, ww.top = false, nil // a popup
	if err := ww.setSize(500, 400); err != nil || w.width != 300 {
		t.Errorf("popup: %v, width %d", err, w.width)
	}
	if err := ww.setIcon(nil); err != ErrIconUnsupported {
		t.Errorf("icon without the protocol: %v", err)
	}
}

func TestX11IconData(t *testing.T) {
	im := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	im.SetNRGBA(0, 0, color.NRGBA{0x11, 0x22, 0x33, 0x80})
	im.SetNRGBA(1, 0, color.NRGBA{0xff, 0, 0, 0xff})
	small := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	got := x11IconData([]*image.NRGBA{im, small})
	want := []uint32{2, 1, 0x80112233, 0xffff0000, 1, 1, 0}
	if !slices.Equal(got, want) {
		t.Errorf("got %x, want %x", got, want)
	}
	if n := x11IconBytes([]*image.NRGBA{im, small}); n != 4*len(want) {
		t.Errorf("bytes %d", n)
	}
}

func TestX11WorkArea(t *testing.T) {
	v := []uint32{0, 0, 1920, 1050, 0, 30, 1920, 1050}
	if r, ok := x11WorkArea(v, 1); !ok || r != (gfx.Rect{Y: 30, W: 1920, H: 1050}) {
		t.Errorf("desktop 1: %+v %v", r, ok)
	}
	if r, ok := x11WorkArea(v, 5); !ok || r.Y != 0 {
		t.Errorf("desktop out of range: %+v %v", r, ok)
	}
	if _, ok := x11WorkArea(v[:3], 0); ok {
		t.Error("short property")
	}
	if _, ok := x11WorkArea([]uint32{0, 0, 0, 0}, 0); ok {
		t.Error("empty area")
	}
}

// TestX11WorkAreaDesk: a huge _NET_CURRENT_DESKTOP falls back to the
// first desktop instead of overflowing 4*desk on 32-bit (#304).
func TestX11WorkAreaDesk(t *testing.T) {
	for _, desk := range []int{0x20000000, 0x3fffffff, 0x40000000, -1, 1 << 30, int(^uint(0) >> 1)} {
		if r, ok := x11WorkArea([]uint32{0, 0, 10, 10}, desk); !ok || r.W != 10 {
			t.Errorf("desk %#x: %+v %v", desk, r, ok)
		}
	}
}
