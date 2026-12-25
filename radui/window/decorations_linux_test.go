//go:build linux

package window

import (
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// decoWl is a window on a fake compositor, with xdg-decoration if deco is
// set. The test answers set_mode itself.
type decoWl struct {
	t    *testing.T
	s    *wlFake
	a    *App
	w    *Window
	ww   *wlWindow
	evs  []bool // Custom of the TitleBarEvents
	last uint32
}

func newDecoWl(t *testing.T, deco bool, first uint32, o Options) *decoWl {
	t.Helper()
	t.Setenv("RADUI_BACKEND", "wayland")
	f := &titleBarWlFake{}
	var gs []wlFakeGlobal
	if deco {
		gs = []wlFakeGlobal{{"zxdg_decoration_manager_v1", 1}}
	}
	n := 0
	d := &decoWl{t: t}
	d.s = newWlFake(t, wlFakeOptions{Globals: gs, Hook: func(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
		if iface == "zxdg_toplevel_decoration_v1" && op == 1 {
			if n++; n == 1 {
				s.send(id, 0, first) // before the first configure
			}
		}
		if iface == "xdg_surface" && op == 1 {
			s.mu.Lock()
			clear(s.conf) // a toplevel after Show gets a first configure too
			s.mu.Unlock()
		}
		return f.hook(s, iface, id, op, a)
	}})
	d.a = NewApp()
	t.Cleanup(d.a.Close)
	w, err := d.a.NewWindow(o)
	if err != nil {
		t.Fatal(err)
	}
	d.w, d.ww = w, w.be.(*wlWindow)
	return d
}

func (d *decoWl) pump() {
	d.t.Helper()
	d.a.be.(*wlBackend).conn.Roundtrip()
	for e := range d.a.PollTimeout(0) {
		if e, ok := e.(TitleBarEvent); ok {
			d.evs = append(d.evs, e.Custom)
		}
	}
	if err := d.a.Err(); err != nil {
		d.t.Fatal(err)
	}
}

// modes are the modes asked for so far.
func (d *decoWl) modes() (l []uint32) {
	for _, r := range d.s.requests("zxdg_toplevel_decoration_v1") {
		if r.op == 1 {
			l = append(l, wle.Uint32(r.args))
		}
	}
	return l
}

func (d *decoWl) answer(mode uint32, w, h int32, states ...uint32) {
	d.t.Helper()
	d.s.send(d.s.requests("zxdg_toplevel_decoration_v1")[0].id, 0, mode)
	d.configure(w, h, states...)
}

func (d *decoWl) configure(w, h int32, states ...uint32) {
	d.t.Helper()
	d.s.mu.Lock()
	top, xs := d.s.top, d.s.xsurf
	d.s.mu.Unlock()
	if states == nil {
		states = []uint32{}
	}
	d.last++
	d.s.send(top, 0, w, h, states)
	d.s.send(xs, 0, 100+d.last)
	d.pump()
}

// settle draws the frame that answers the last configure, and lets the time
// pass in which the compositor's sizes don't count (wlWindow.holdSize).
func (d *decoWl) settle() {
	d.t.Helper()
	d.w.Framebuffer()
	if err := d.w.Present(); err != nil {
		d.t.Fatal(err)
	}
	for range 3 {
		d.pump()
	}
	if d.ww.frame.settle != frameSettled {
		d.t.Fatalf("not settled after its frame: %v", d.ww.frame.settle)
	}
	d.ww.frame.late = time.Time{}
}

// want checks who draws the title bar, the content's size, the frame that
// this package draws and the geometry sent last, and that no events but evs
// came.
func (d *decoWl) want(what string, custom bool, w, h, margin, title int, evs ...bool) {
	d.t.Helper()
	d.pump()
	if d.w.CustomTitleBar() != custom {
		d.t.Errorf("%s: CustomTitleBar %v", what, !custom)
	}
	if gw, gh := d.w.Size(); gw != w || gh != h {
		d.t.Errorf("%s: content %dx%d, want %dx%d", what, gw, gh, w, h)
	}
	if m, t := d.ww.marginW(), d.ww.titleH(); m != margin || t != title {
		d.t.Errorf("%s: margin %d title %d, want %d and %d", what, m, t, margin, title)
	}
	var geo []uint32
	for _, r := range d.s.requests("xdg_surface") {
		if r.op == 3 {
			geo = []uint32{wle.Uint32(r.args), wle.Uint32(r.args[4:]), wle.Uint32(r.args[8:]), wle.Uint32(r.args[12:])}
		}
	}
	if g := []uint32{uint32(margin), uint32(margin), uint32(w), uint32(h + title)}; !slices.Equal(geo, g) {
		d.t.Errorf("%s: geometry %v, want %v", what, geo, g)
	}
	if !slices.Equal(d.evs, evs) {
		d.t.Errorf("%s: title bar events %v, want %v", what, d.evs, evs)
	}
	d.evs = nil
}

// Without xdg-decoration, as under GNOME, the frame is RadUI's or the app's.
func TestWaylandDecorationsOwn(t *testing.T) {
	const m, tt = decoMargin, decoTitle
	d := newDecoWl(t, false, 0, Options{Width: 300, Height: 200})
	d.want("plain", false, 300, 200, m, tt)
	if !d.w.Decorated() || !d.w.SetDecorated(false) || d.w.Decorated() {
		t.Error("SetDecorated(false) refused")
	}
	if !d.w.NeedsFrame() {
		t.Error("no new frame")
	}
	d.want("off", false, 300, 200, 0, 0)
	d.w.Framebuffer().Clear(gfx.RGB(1, 2, 3))
	if err := d.w.Present(); err != nil {
		t.Fatal(err)
	}
	if sb := d.ww.buffers[0]; sb.w != 300 || sb.h != 200 || sb.hasDec {
		t.Errorf("buffer %dx%d, decorated %v", sb.w, sb.h, sb.hasDec)
	}
	d.configure(300, 200+tt, wayland.StateActivated) // the size it had, after a click
	d.want("activated", false, 300, 200+tt, 0, 0)
	d.w.SetSize(300, 200)
	d.w.SetDecorated(true)
	d.w.SetDecorated(true)
	d.want("on", false, 300, 200, m, tt)
	d.configure(800, 600, wayland.StateMaximized)
	d.want("maximized", false, 800, 600-tt, 0, tt)
	d.w.SetDecorated(false)
	d.want("maximized off", false, 800, 600, 0, 0)
	d.w.SetDecorated(true)
	d.want("maximized on", false, 800, 600-tt, 0, tt)
	d.w.SetDecorated(false)
	d.configure(300, 200+tt) // Mutter gives the size with the old frame
	d.want("restored", false, 300, 200, 0, 0)
	d.configure(300, 200+tt, wayland.StateActivated)
	d.want("restored, activated", false, 300, 200, 0, 0)
	d.configure(800, 600, wayland.StateMaximized)
	d.w.Hide()
	d.w.Show()
	d.want("shown, not maximized", false, 300, 200, 0, 0)
	d.configure(800, 600, wayland.StateMaximized)
	d.want("shown", false, 800, 600, 0, 0)

	// The app's own bar.
	d = newDecoWl(t, false, 0, Options{Width: 300, Height: 200, CustomTitleBar: true, PreferSystemTitleBar: true})
	d.want("custom", true, 300, 200, m, 0)
	d.w.SetTitleBarAreas(TitleBarArea{gfx.Rect{W: 300, H: 30}, TitleBarDrag})
	d.w.SetDecorated(false)
	if d.w.titleBarPart(5, 5) != TitleBarClient {
		t.Error("the areas count without a title bar")
	}
	d.want("custom off", false, 300, 200, 0, 0, false)
	d.w.SetDecorated(true)
	if d.w.titleBarPart(5, 5) != TitleBarDrag {
		t.Error("the areas are lost")
	}
	d.want("custom on", true, 300, 200, m, 0, true)

	d = newDecoWl(t, false, 0, Options{Width: 300, Height: 200, CustomTitleBar: true, Undecorated: true})
	d.want("opened without", false, 300, 200, 0, 0)
	d.w.Hide()
	d.w.SetDecorated(true)
	d.w.Show()
	d.want("on while hidden", true, 300, 200, m, 0, true)
}

// sway answers modes that change again at once only with sizes, or late, and
// these have the size of neither frame around the content.
func TestWaylandDecorationsTwice(t *testing.T) {
	const client, server = wayland.DecorationClientSide, wayland.DecorationServerSide
	d := newDecoWl(t, true, server, Options{Width: 300, Height: 200})
	for range 3 {
		d.w.SetDecorated(false)
		d.w.SetDecorated(true)
		d.configure(304, 227, wayland.StateActivated)
		d.want("a size alone", false, 300, 200, 0, 0)
		d.configure(300, 232, wayland.StateActivated)
		d.want("another one", false, 300, 200, 0, 0)
	}
	d.w.SetDecorated(false)
	d.answer(client, 304, 227)
	d.want("off", false, 300, 200, 0, 0)
	d.w.Framebuffer()
	if err := d.w.Present(); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		d.pump()
	}
	if d.ww.frame.settle != frameSettled {
		t.Error("not settled after its frame")
	}
	d.configure(296, 173, wayland.StateActivated)
	d.want("a late one", false, 300, 200, 0, 0)

	// The user's resizing counts at once, and so does its last size.
	d.configure(350, 250, wayland.StateActivated, wayland.StateResizing)
	d.want("resizing", false, 350, 250, 0, 0)
	d.configure(360, 260, wayland.StateActivated)
	d.want("resized", false, 360, 260, 0, 0)

	// The answers that never came don't keep a later mode from counting.
	d.w.SetDecorated(true)
	d.w.SetDecorated(false)
	d.w.SetDecorated(true)
	d.settle()
	d.answer(client, 360, 260)
	d.want("the compositor's own change", false, 360, 260, decoMargin, decoTitle)
}

// With xdg-decoration the compositor is asked, and nothing changes before it
// has answered.
func TestWaylandDecorationsCompositor(t *testing.T) {
	const client, server = wayland.DecorationClientSide, wayland.DecorationServerSide
	const m, tt = decoMargin, decoTitle
	d := newDecoWl(t, true, server, Options{Width: 300, Height: 200, CustomTitleBar: true, PreferSystemTitleBar: true})
	d.want("the desktop's", false, 300, 200, 0, 0)
	d.answer(client, 0, 0) // it changes its mind
	d.want("the app's", true, 300, 200, m, 0, true)
	d.answer(server, 0, 0)
	d.want("the desktop's again", false, 300, 200, 0, 0, false)

	d.w.SetDecorated(false)
	d.want("asked", false, 300, 200, 0, 0)
	// The frame's room is given to the content, which floats and keeps its
	// size, also when the compositor repeats that.
	d.answer(client, 300, 230)
	d.want("off", false, 300, 200, 0, 0)
	d.configure(300, 230, wayland.StateActivated)
	d.want("activated", false, 300, 200, 0, 0)
	d.settle()
	d.configure(310, 240)
	d.want("resized", false, 310, 240, 0, 0)
	d.w.SetDecorated(true)
	if d.ww.marginW() != 0 {
		t.Error("RadUI's frame shows until the desktop's is there")
	}
	d.answer(server, 310, 210)
	d.want("on", false, 310, 240, 0, 0)
	if l := d.modes(); !slices.Equal(l, []uint32{server, client, server}) {
		t.Errorf("modes %v", l)
	}

	// Off and on again before it answers.
	d.w.SetDecorated(false)
	d.w.SetDecorated(true)
	d.answer(client, 310, 270)
	d.want("the first answer", false, 310, 240, 0, 0)
	d.answer(server, 310, 240)
	d.want("the second answer", false, 310, 240, 0, 0)

	d.configure(800, 570, wayland.StateMaximized)
	d.w.SetDecorated(false)
	d.answer(client, 800, 600, wayland.StateMaximized)
	d.want("maximized off", false, 800, 600, 0, 0)

	// A window with the app's bar asks for client-side ones either way.
	d = newDecoWl(t, true, client, Options{Width: 300, Height: 200, CustomTitleBar: true})
	d.want("custom", true, 300, 200, m, 0)
	d.w.SetDecorated(false)
	d.want("custom off", false, 300, 200, 0, 0, false)
	if l := d.modes(); !slices.Equal(l, []uint32{client}) {
		t.Errorf("modes %v", l)
	}

	// A desktop that draws none itself gets RadUI's.
	d = newDecoWl(t, true, client, Options{Width: 300, Height: 200, Undecorated: true})
	d.want("opened without", false, 300, 200, 0, 0)
	d.w.SetDecorated(true)
	d.answer(client, 0, 0)
	d.want("RadUI's", false, 300, 200, m, tt)
}

// A window leaves fullscreen and loses its title bar at once. The sizes that
// come then don't count (holdSize), but it must not keep the screen's either.
func TestWaylandDecorationsLeaveFullscreen(t *testing.T) {
	const ssd, csd = wayland.DecorationServerSide, wayland.DecorationClientSide
	d := newDecoWl(t, true, ssd, Options{Width: 300, Height: 200})
	d.configure(1024, 768, wayland.StateFullscreen)
	d.settle()
	d.w.SetFullscreen(false)
	d.w.SetDecorated(false)
	d.configure(300, 200) // as sway answers
	d.answer(csd, 300, 200)
	d.configure(304, 227)
	d.want("left fullscreen", false, 300, 200, 0, 0)

	// Opened maximized, it has no size to go back to but the compositor's.
	d = newDecoWl(t, true, ssd, Options{Width: 300, Height: 200, Maximized: true})
	d.ww.place.floatW, d.ww.place.floatH = 0, 0
	d.ww.w.setState(WindowState{Maximized: true})
	d.w.SetMaximized(false)
	d.w.SetDecorated(false)
	d.configure(500, 400)
	d.answer(csd, 500, 400)
	d.want("opened maximized", false, 500, 400, 0, 0)
}
