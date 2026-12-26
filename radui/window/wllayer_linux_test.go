//go:build linux

package window

import (
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

const layerAll = LayerEdgeTop | LayerEdgeBottom | LayerEdgeLeft | LayerEdgeRight

// layerFake is a wlFake with zwlr_layer_shell_v1. It configures each layer
// surface with size on its first commit.
type layerFake struct {
	*wlFake
	size  [2]uint32
	layer atomic.Uint32 // the latest zwlr_layer_surface_v1
	mute  atomic.Bool   // answers the first commit with closed, not configure
	first bool          // the surface's next commit is its first

	placePopups  atomic.Bool  // configures each popup at 100,100
	closeOnPopup atomic.Bool  // answers get_popup with closed for the layer surface
	scale        atomic.Int32 // preferred_buffer_scale to send before the configure, 0 none
}

func newLayerFake(t *testing.T, version uint32, w, h uint32) *layerFake {
	f := &layerFake{size: [2]uint32{w, h}}
	f.wlFake = newWlFake(t, wlFakeOptions{
		Globals: []wlFakeGlobal{{"zwlr_layer_shell_v1", version}},
		Hook: func(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
			switch {
			case iface == "zwlr_layer_shell_v1" && op == 0:
				s.bind(wle.Uint32(a), "zwlr_layer_surface_v1")
				f.layer.Store(wle.Uint32(a))
				f.first = true
				return true
			case iface == "wl_surface" && op == 6 && f.first:
				f.first = false
				if f.mute.Load() {
					s.send(f.layer.Load(), 1)
				} else {
					if n := f.scale.Load(); n > 0 {
						s.send(id, 2, uint32(n))
					}
					s.send(f.layer.Load(), 0, uint32(5), f.size[0], f.size[1])
				}
				return true
			case iface == "wl_surface" && op == 6:
				return true // no toplevel to configure
			case iface == "xdg_surface" && op == 2:
				s.bind(wle.Uint32(a), "xdg_popup")
				if f.placePopups.Load() {
					s.send(wle.Uint32(a), 0, uint32(100), uint32(100), uint32(50), uint32(40))
					s.send(id, 0, uint32(7))
				}
				return true
			case iface == "zwlr_layer_surface_v1" && op == 5 && f.closeOnPopup.Swap(false):
				s.send(f.layer.Load(), 1)
				return true
			}
			return false
		},
	})
	return f
}

func newLayerApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("RADUI_BACKEND", "wayland")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	t.Cleanup(a.Close)
	return a
}

func (f *layerFake) sent(op uint16) (args [][]uint32) {
	for _, r := range f.requests("zwlr_layer_surface_v1") {
		if r.op == op {
			var a []uint32
			for i := 0; i+4 <= len(r.args); i += 4 {
				a = append(a, wle.Uint32(r.args[i:]))
			}
			args = append(args, a)
		}
	}
	return args
}

func TestLayerSurface(t *testing.T) {
	f := newLayerFake(t, 4, 1920, 1080)
	a := newLayerApp(t)
	o := LayerOptions{Layer: LayerOverlay, Anchor: layerAll, ExclusiveZone: -1, Keyboard: LayerKeyboardOnDemand}
	w, err := a.NewWindow(Options{AppID: "test.app", Layer: &o, CustomTitleBar: true, Maximized: true, SessionName: "x",
		MinWidth: 3000, MaxHeight: 10})
	if err != nil {
		t.Fatal(err)
	}
	o.Layer = LayerBottom // the window has its own copy
	if gw, gh := w.Size(); gw != 1920 || gh != 1080 || w.layer.Layer != LayerOverlay {
		t.Errorf("size %dx%d, layer %v", gw, gh, w.layer.Layer)
	}
	if w.CustomTitleBar() || w.Decorated() {
		t.Error("it has a title bar")
	}
	a.be.(*wlBackend).conn.Roundtrip() // the fake has read all of it
	reqs := f.requests("zwlr_layer_shell_v1")
	if len(reqs) != 1 {
		t.Fatalf("%d get_layer_surface requests", len(reqs))
	}
	if ns, _ := str(reqs[0].args[16:]); wle.Uint32(reqs[0].args[12:]) != 3 || ns != "test.app" {
		t.Errorf("layer %d, namespace %q", wle.Uint32(reqs[0].args[12:]), ns)
	}
	for _, c := range []struct {
		name string
		op   uint16
		want []uint32
	}{
		{"set_size", 0, []uint32{0, 0}}, {"set_anchor", 1, []uint32{15}},
		{"set_exclusive_zone", 2, []uint32{0xffffffff}},
		{"set_keyboard_interactivity", 4, []uint32{2}}, {"ack_configure", 6, []uint32{5}},
	} {
		if got := f.sent(c.op); len(got) != 1 || !slices.Equal(got[0], c.want) {
			t.Errorf("%s: %v, want one with %v", c.name, got, c.want)
		}
	}
	if n := len(f.requests("xdg_surface")) + len(f.requests("xdg_toplevel")); n != 0 {
		t.Errorf("%d requests on an xdg_surface or toplevel", n)
	}
	w.Framebuffer().Clear(gfxWhite)
	if err := w.Present(); err != nil {
		t.Fatal(err)
	}
	// What a toplevel has does nothing here, shown or hidden.
	for range 2 {
		w.SetMaximized(true)
		w.SetFullscreen(true)
		w.Minimize()
		w.SetTitle("t")
		w.SetMinSize(1, 1)
		w.SetMaxSize(2, 2)
		if w.SetDecorated(true) || w.SetKeepAbove(true) {
			t.Error("SetDecorated or SetKeepAbove is true")
		}
		if h := w.PortalHandle(); h != "" {
			t.Errorf("portal handle %q", h)
		}
		w.Hide()
	}
	w.Show()
	wlPump(t, a, "a new layer surface", func() bool { return len(f.requests("zwlr_layer_shell_v1")) == 2 && len(f.sent(6)) == 2 })
	if len(f.sent(7)) != 1 {
		t.Errorf("Hide sent %d destroys", len(f.sent(7)))
	}
	w.Framebuffer().Clear(gfxWhite)
	w.Present()
	if err := a.Err(); err != nil {
		t.Fatal(err)
	}
}

// An unanchored surface has a size of its own, which SetSize changes, and the
// compositor may leave the size to it.
func TestLayerSize(t *testing.T) {
	f := newLayerFake(t, 3, 0, 0)
	a := newLayerApp(t)
	w, err := a.NewWindow(Options{Width: 300, Layer: &LayerOptions{Anchor: LayerEdgeTop, Keyboard: LayerKeyboardOnDemand}})
	if err != nil {
		t.Fatal(err)
	}
	if gw, gh := w.Size(); gw != 300 || gh != 480 {
		t.Errorf("size %dx%d, want 300x480", gw, gh)
	}
	if got := f.sent(4); len(got) != 0 {
		t.Errorf("on demand before version 4: %v, want none", got)
	}
	w.Framebuffer()
	w.Present()
	w.SetSize(200, 100)
	wlPump(t, a, "set_size", func() bool { return len(f.sent(0)) == 2 })
	if got := f.sent(0)[1]; got[0] != 200 || got[1] != 100 {
		t.Errorf("set_size %v", got)
	}
	f.send(f.layer.Load(), 0, uint32(6), uint32(0), uint32(0))
	wlPump(t, a, "the new size", func() bool { gw, gh := w.Size(); return gw == 200 && gh == 100 })
	w.Hide()
	w.SetSize(210, 110)
	w.Show()
	if gw, gh := w.Size(); gw != 210 || gh != 110 {
		t.Errorf("size %dx%d after Show, want 210x110", gw, gh)
	}
}

// The compositor closes a surface with its monitor: the window is hidden, the
// app gets a CloseEvent, also for a popup, and Show makes a new surface.
func TestLayerClosed(t *testing.T) {
	f := newLayerFake(t, 4, 100, 100)
	a := newLayerApp(t)
	w, err := a.NewWindow(Options{Layer: &LayerOptions{Anchor: layerAll}})
	if err != nil {
		t.Fatal(err)
	}
	// Over a surface that has no frame yet, so NewPopup doesn't wait.
	p, err := w.NewPopup(PopupOptions{Width: 50, Height: 40, Passive: true})
	if err != nil {
		t.Fatal(err)
	}
	w.Framebuffer()
	w.Present()
	f.send(f.layer.Load(), 1)
	evs := wlPump(t, a, "closed", func() bool { return !w.Visible() })
	if got := closes(evs); len(got) != 2 || got[0] != p || got[1] != w {
		t.Errorf("CloseEvents %v, want the popup's and the window's", got)
	}
	p.Close()
	conn := a.be.(*wlBackend).conn
	conn.Roundtrip() // the fake has read all of it
	if n := len(f.sent(7)); n != 1 {
		t.Errorf("%d destroys of the layer surface", n)
	}
	before := len(f.requests("wl_surface"))
	w.Framebuffer()
	w.Present()
	conn.Roundtrip()
	if n := len(f.requests("wl_surface")); n != before {
		t.Errorf("a frame after closed sent %d surface requests", n-before)
	}
	w.Show()
	if !w.Visible() || w.be.(*wlWindow).layer.surf == nil || a.Err() != nil {
		t.Errorf("visible %v after Show, err %v", w.Visible(), a.Err())
	}
}

// Without a monitor the compositor closes a surface instead of configuring it.
func TestLayerClosedAtOnce(t *testing.T) {
	f := newLayerFake(t, 4, 100, 100)
	a := newLayerApp(t)
	o := Options{Layer: &LayerOptions{Anchor: layerAll}}
	w, err := a.NewWindow(o)
	if err != nil {
		t.Fatal(err)
	}
	w.Hide()
	f.mute.Store(true)
	w.Show()
	if w.Visible() {
		t.Error("visible without a surface")
	}
	evs := wlPump(t, a, "the CloseEvent", func() bool { return true })
	if n := len(closes(evs)); n != 1 {
		t.Errorf("%d CloseEvents after Show, want 1", n)
	}
	if w2, err := a.NewWindow(o); err != errLayerClosed || w2 != nil {
		t.Errorf("NewWindow: %v, %v", w2, err)
	}
	if n := len(a.be.(*wlBackend).windows); n != 1 || a.Err() != nil {
		t.Errorf("%d windows in the backend, want 1; err %v", n, a.Err())
	}
	f.mute.Store(false)
	w.Show()
	if !w.Visible() || a.Err() != nil {
		t.Errorf("visible %v with a monitor again, err %v", w.Visible(), a.Err())
	}
}

// The surface is closed while NewPopup waits for the popup's first configure.
// The fake never sends popup_done, so NewPopup must not wait for it.
func TestLayerClosedUnderNewPopup(t *testing.T) {
	f := newLayerFake(t, 4, 800, 600)
	a := newLayerApp(t)
	w, err := a.NewWindow(Options{Layer: &LayerOptions{Anchor: layerAll}})
	if err != nil {
		t.Fatal(err)
	}
	w.Framebuffer()
	w.Present()
	f.closeOnPopup.Store(true)
	p, err := w.NewPopup(PopupOptions{Width: 50, Height: 40})
	if err != nil {
		t.Fatal(err)
	}
	if w.Visible() {
		t.Error("visible after closed")
	}
	evs := wlPump(t, a, "the CloseEvents", func() bool { return true })
	if got := closes(evs); len(got) != 2 || got[0] != p || got[1] != w {
		t.Errorf("CloseEvents %v, want the popup's and the window's", got)
	}
	p.Close()
	w.Show()
	if !w.Visible() || a.Err() != nil {
		t.Errorf("visible %v after Show, err %v", w.Visible(), a.Err())
	}
}

// A scale that comes before the first configure gives no ResizeEvent with the
// size of 0 that a surface filling the screen asks for.
func TestLayerScaleFirst(t *testing.T) {
	f := newLayerFake(t, 4, 1000, 800)
	f.scale.Store(2)
	a := newLayerApp(t)
	w, err := a.NewWindow(Options{Layer: &LayerOptions{Anchor: layerAll}})
	if err != nil {
		t.Fatal(err)
	}
	if w.Scale() != 2 {
		t.Errorf("scale %v, want 2", w.Scale())
	}
	n := 0
	for _, e := range wlPump(t, a, "the events", func() bool { return true }) {
		if e, ok := e.(ResizeEvent); ok {
			n++
			if e.Width != 1000 || e.Height != 800 || e.FramebufferWidth != 2000 || e.FramebufferHeight != 1600 {
				t.Errorf("%+v", e)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d ResizeEvents, want 1", n)
	}
}

func TestLayerOwner(t *testing.T) {
	newLayerFake(t, 4, 100, 100)
	a := newLayerApp(t)
	l, err := a.NewWindow(Options{Layer: &LayerOptions{Anchor: layerAll}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.NewWindow(Options{Owner: l}); err != ErrBadOwner {
		t.Errorf("a layer surface as owner: %v", err)
	}
	if _, err := a.NewWindow(Options{Owner: l, Layer: &LayerOptions{}}); err != ErrBadOwner {
		t.Errorf("a layer surface with an owner: %v", err)
	}
}

func TestLayerOptionsSize(t *testing.T) {
	const across = LayerEdgeLeft | LayerEdgeRight
	for _, c := range []struct {
		anchor       LayerEdges
		w, h, ww, wh int
	}{
		{0, 0, 0, 640, 480},
		{layerAll, 0, 0, 0, 0},
		{layerAll, 30, -1, 30, 0},
		{LayerEdgeTop | across, 0, 24, 0, 24},
		{LayerEdgeTop | across, 0, 0, 0, 480},
		{LayerEdgeTop | LayerEdgeLeft, 0, 1 << 20, 640, maxWindowSide},
	} {
		l := LayerOptions{Anchor: c.anchor}
		if w, h := l.size(c.w, c.h, defaultWidth, defaultHeight); w != c.ww || h != c.wh {
			t.Errorf("anchor %b, %dx%d: %dx%d, want %dx%d", c.anchor, c.w, c.h, w, h, c.ww, c.wh)
		}
	}
}

func TestLayerPopup(t *testing.T) {
	f := newLayerFake(t, 4, 800, 600)
	a := newLayerApp(t)
	w, err := a.NewWindow(Options{Layer: &LayerOptions{Anchor: layerAll}})
	if err != nil {
		t.Fatal(err)
	}
	// Over a surface that has no frame yet, so NewPopup doesn't wait.
	if _, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 5, Y: 5}, Width: 50, Height: 40}); err != nil {
		t.Fatal(err)
	}
	w.Framebuffer()
	w.Present()
	wlPump(t, a, "get_popup", func() bool { return len(f.sent(5)) == 1 })
	var parent, id uint32 = 1, 0
	for _, r := range f.requests("xdg_surface") {
		if r.op == 2 {
			id, parent = wle.Uint32(r.args), wle.Uint32(r.args[4:])
		}
	}
	if parent != 0 || f.sent(5)[0][0] != id {
		t.Errorf("popup %d with parent %d; the layer surface has popup %v", id, parent, f.sent(5))
	}
}

// A menu over a layer surface stays when it is drawn with a submenu open.
func TestLayerSubmenu(t *testing.T) {
	f := newLayerFake(t, 4, 800, 600)
	f.placePopups.Store(true)
	a := newLayerApp(t)
	w, err := a.NewWindow(Options{Layer: &LayerOptions{Anchor: layerAll}})
	if err != nil {
		t.Fatal(err)
	}
	draw := func(w *Window) {
		w.Framebuffer()
		if err := w.Present(); err != nil {
			t.Fatal(err)
		}
	}
	draw(w)
	parent := w
	for range 2 {
		p, err := parent.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 5, Y: 5}, Width: 50, Height: 40})
		if err != nil {
			t.Fatal(err)
		}
		draw(p)
		parent = p
	}
	draw(parent.Parent())
	for e := range a.PollTimeout(0) {
		if e, ok := e.(CloseEvent); ok {
			t.Errorf("popup closed: the submenu %v, the menu %v", e.Window == parent, e.Window == parent.Parent())
		}
	}
}

func TestNoLayerShell(t *testing.T) {
	newWlFake(t, wlFakeOptions{})
	a := newLayerApp(t)
	_, err := a.NewWindow(Options{Layer: &LayerOptions{}})
	if err != ErrNoLayerShell || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("err = %v", err)
	}
	if a.Err() != nil {
		t.Errorf("the app failed: %v", a.Err())
	}
}
