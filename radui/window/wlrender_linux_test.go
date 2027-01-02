//go:build linux

package window

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11/x11test"
	"git.radon.win/radon/radgo/radlib/sys/memfd"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// The tests of windows with a Renderer: a fake Renderer that draws on a
// gfx.Surface and attaches wl_buffers of its own, over the fake
// compositor.

// renderWl is what the fake compositor does beyond wlFake: it configures
// popups, answers frame callbacks and releases replaced buffers. It ends
// the connection over a popup whose parent has no buffer.
type renderWl struct {
	mu      sync.Mutex
	opts    renderWlOptions
	xsurfs  map[uint32]uint32    // xdg_surface -> wl_surface
	popups  map[uint32][2]uint32 // wl_surface -> {xdg_popup, xdg_surface}
	sizes   map[uint32][2]int32  // xdg_positioner -> size
	popupOf map[uint32][2]int32  // wl_surface -> popup size
	mapped  map[uint32]bool
	frac    map[uint32]uint32 // wl_surface -> wp_fractional_scale_v1
	cbs     map[uint32]uint32 // wl_surface -> frame callback not yet done
	next    map[uint32]uint32 // wl_surface -> attached buffer
	refused map[uint32]bool   // xdg_popup whose grab had a serial that isn't taken
	shown   map[uint32]uint32 // wl_surface -> committed buffer
}

type renderWlOptions struct {
	fractional bool   // offer wp_fractional_scale_manager_v1
	serverDeco bool   // offer server-side decorations; else the window draws its own
	noRelease  bool   // keep the buffers that were shown
	takeGrab   uint32 // the only serial a popup's grab may have, if not 0
	globals    []wlFakeGlobal
}

func newRenderWl(t *testing.T, o renderWlOptions) (*wlFake, *renderWl) {
	t.Helper()
	t.Setenv("RADUI_BACKEND", "wayland")
	f := &renderWl{opts: o, xsurfs: map[uint32]uint32{}, popups: map[uint32][2]uint32{}, sizes: map[uint32][2]int32{},
		popupOf: map[uint32][2]int32{}, refused: map[uint32]bool{}, mapped: map[uint32]bool{}, frac: map[uint32]uint32{}, cbs: map[uint32]uint32{},
		next: map[uint32]uint32{}, shown: map[uint32]uint32{}}
	var gs []wlFakeGlobal
	if o.fractional {
		gs = append(gs, wlFakeGlobal{"wp_fractional_scale_manager_v1", 1}, wlFakeGlobal{"wp_viewporter", 1})
	}
	if o.serverDeco {
		gs = append(gs, wlFakeGlobal{"zxdg_decoration_manager_v1", 1})
	}
	return newWlFake(t, wlFakeOptions{Globals: append(gs, o.globals...), Hook: f.hook}), f
}

func (f *renderWl) hook(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
	u := func(i int) uint32 { return wle.Uint32(a[4*i:]) }
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case iface == "xdg_wm_base" && op == 2: // get_xdg_surface
		f.xsurfs[u(0)] = u(1)
	case iface == "xdg_wm_base" && op == 1: // create_positioner
		s.bind(u(0), "xdg_positioner")
		return true
	case iface == "xdg_positioner" && op == 1: // set_size
		f.sizes[id] = [2]int32{int32(u(0)), int32(u(1))}
	case iface == "xdg_surface" && op == 1: // get_toplevel: configure on its next commit
		s.mu.Lock()
		delete(s.conf, f.xsurfs[id])
		s.mu.Unlock()
	case iface == "xdg_surface" && op == 2: // get_popup(id, parent, positioner)
		s.bind(u(0), "xdg_popup")
		if f.shown[f.xsurfs[u(1)]] == 0 { // as Mutter does (#353)
			s.send(1, 0, id, uint32(3), "Invalid popup parent window")
			return true
		}
		f.popups[f.xsurfs[id]] = [2]uint32{u(0), id}
		f.popupOf[f.xsurfs[id]] = f.sizes[u(2)]
		return true
	case iface == "xdg_popup" && op == 1 && f.opts.takeGrab != 0 && u(1) != f.opts.takeGrab: // grab(seat, serial)
		f.refused[id] = true
	case iface == "zxdg_decoration_manager_v1" && op == 1:
		s.bind(u(0), "zxdg_toplevel_decoration_v1")
		return true
	case iface == "zxdg_toplevel_decoration_v1" && op == 1: // set_mode
		s.send(id, 0, uint32(wayland.DecorationServerSide))
		return true
	case iface == "wp_fractional_scale_manager_v1" && op == 1:
		s.bind(u(0), "wp_fractional_scale_v1")
		f.frac[u(1)] = u(0)
		return true
	case iface == "wl_surface" && op == 1: // attach
		f.next[id] = u(0)
	case iface == "wl_surface" && op == 3: // frame
		f.cbs[id] = u(0)
		return true
	case iface == "wl_surface" && op == 6: // commit
		if b, ok := f.next[id]; ok {
			delete(f.next, id)
			if old := f.shown[id]; old != 0 && old != b && !f.opts.noRelease {
				s.send(old, 0) // wl_buffer.release
			}
			f.shown[id] = b
		}
		if cb := f.cbs[id]; cb != 0 {
			delete(f.cbs, id)
			s.send(cb, 0, uint32(0))
		}
		if p, ok := f.popups[id]; ok {
			if f.refused[p[0]] {
				s.send(p[0], 1) // popup_done
				return true
			}
			if !f.mapped[id] {
				f.mapped[id] = true
				z := f.popupOf[id]
				s.send(p[0], 0, int32(10), int32(20), z[0], z[1])
				s.send(p[1], 0, uint32(2))
			}
			return true // not the toplevel's configure
		}
	}
	return false
}

// fracID returns the fractional scale object of surface.
func (f *renderWl) fracID(surface uint32) uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.frac[surface]
}

// fakeRenderer is a window.Renderer.
type fakeRenderer struct {
	inside render.Renderer
	t      *testing.T

	// What the display does.
	opening bool // the card is still being opened
	newErr  error
	// What its windows do from now on.
	readyErr, beginErr, endErr error
	lost                       error // Err
	notReady                   atomic.Bool
	again, hdr                 bool // Again, once, and HDR

	displays []*fakeDisplay
}

func newFakeRenderer(t *testing.T) *fakeRenderer {
	r := &fakeRenderer{t: t}
	r.inside.Wayland = func(reg *wayland.Registry) render.Display {
		d := &fakeDisplay{r: r, wake: reg.Conn().Wake, shm: &wayland.Shm{}}
		g, _ := reg.Find("wl_shm")
		if err := reg.Bind(g, 1, &d.shm.Proxy, d.shm); err != nil {
			t.Error(err)
		}
		r.displays = append(r.displays, d)
		return d
	}
	return r
}

func (r *fakeRenderer) WindowRenderer() *render.Renderer { return &r.inside }

// window returns the last render.Window made.
func (r *fakeRenderer) window() *fakeRWindow {
	r.t.Helper()
	if len(r.displays) == 0 || len(r.displays[0].windows) == 0 {
		r.t.Fatal("no window was made")
	}
	ws := r.displays[0].windows
	return ws[len(ws)-1]
}

func (r *fakeRenderer) made() int {
	n := 0
	for _, d := range r.displays {
		n += len(d.windows)
	}
	return n
}

type fakeDisplay struct {
	r       *fakeRenderer
	shm     *wayland.Shm
	wake    func()
	windows []*fakeRWindow
	news    int // calls of NewWindow
	closes  int

	mu  sync.Mutex
	ids map[uint32]bool // of all the renderer's buffers
}

var errFakeHelper = errors.New("no helper here")

func (d *fakeDisplay) Card() render.Card {
	if d.r.opening {
		return render.Card{}
	}
	return render.Card{Name: "fake card", NoHelper: errFakeHelper}
}

func (d *fakeDisplay) Close() { d.closes++ }

func (d *fakeDisplay) NewWindow(s *wayland.Surface, o render.WindowOptions) (render.Window, error) {
	d.news++
	if d.r.newErr != nil {
		return nil, d.r.newErr
	}
	if d.r.opening {
		return nil, nil
	}
	w := &fakeRWindow{d: d, s: s, options: o}
	w.marker = d.buffer(1, 1) // lives as long as the renderer has the surface
	d.windows = append(d.windows, w)
	return w, nil
}

func (d *fakeDisplay) buffer(w, h int) *wayland.Buffer {
	f, err := memfd.Create("fake-gpu", w*h*4)
	if err != nil {
		d.r.t.Fatal(err)
	}
	defer f.Close()
	pool, err := d.shm.CreatePool(f.FD, int32(w*h*4))
	if err != nil {
		d.r.t.Fatal(err)
	}
	b, err := pool.CreateBuffer(0, int32(w), int32(h), int32(w*4), wayland.FormatARGB8888)
	if err != nil {
		d.r.t.Fatal(err)
	}
	pool.Destroy()
	d.mu.Lock()
	if d.ids == nil {
		d.ids = map[uint32]bool{}
	}
	d.ids[b.ID()] = true
	d.mu.Unlock()
	return b
}

type fakeEnd struct {
	damage  []image.Rectangle // nil stays nil
	border  *gfx.Surface      // a copy
	size    image.Point       // given to Begin
	content image.Rectangle
}

type fakeRWindow struct {
	d       *fakeDisplay
	s       *wayland.Surface
	options render.WindowOptions
	marker  *wayland.Buffer

	canvas  *fakeCanvas
	buffers []*wayland.Buffer // two, of bufSize
	bufSize image.Point
	turn    int
	size    image.Point // of the last Begin
	content image.Rectangle
	readyAt image.Point // the size Ready last said true for
	open    bool        // a frame
	failed  bool        // after an error only Close may be called
	corners []render.Corner

	readies, begins, drops, closes int
	ends                           []fakeEnd
}

func (w *fakeRWindow) use(what string) {
	if w.closes > 0 || w.failed {
		w.d.r.t.Errorf("%s after Close or an error", what)
	}
}

func (w *fakeRWindow) SetCorners(c []render.Corner) { w.corners = c }

func (w *fakeRWindow) Err() error {
	w.use("Err")
	w.failed = w.d.r.lost != nil
	return w.d.r.lost
}

func (w *fakeRWindow) Again() bool {
	w.use("Again")
	again := w.d.r.again
	w.d.r.again = false
	return again
}

func (w *fakeRWindow) HDR() bool { return w.d.r.hdr }

func (w *fakeRWindow) Ready(size image.Point) (bool, error) {
	w.use("Ready")
	w.readies++
	if err := w.d.r.readyErr; err != nil {
		w.failed = true
		return false, err
	}
	if w.d.r.notReady.Load() {
		return false, nil
	}
	w.readyAt = size
	return true, nil
}

func (w *fakeRWindow) Begin(size image.Point, content image.Rectangle) (render.Canvas, error) {
	w.use("Begin")
	if w.open {
		w.d.r.t.Error("Begin with a frame open")
	}
	if size != w.readyAt {
		w.d.r.t.Errorf("Begin(%v) after Ready for %v", size, w.readyAt)
	}
	if !content.In(image.Rectangle{Max: size}) || content.Empty() {
		w.d.r.t.Errorf("Begin: content %v in a buffer of %v", content, size)
	}
	if err := w.d.r.beginErr; err != nil {
		w.failed = true
		return nil, err
	}
	kept := w.canvas != nil && w.content == content && w.size == size && len(w.ends) > 0 && w.begins == len(w.ends)
	if w.canvas == nil || w.canvas.Surface.W != content.Dx() || w.canvas.Surface.H != content.Dy() {
		w.canvas = &fakeCanvas{Surface: gfx.NewSurface(content.Dx(), content.Dy())}
	}
	w.canvas.kept = kept
	w.canvas.ResetState()
	w.begins++
	w.size, w.content, w.open = size, content, true
	return w.canvas, nil
}

func (w *fakeRWindow) End(damage []image.Rectangle, border *gfx.Surface) error {
	w.use("End")
	if !w.open {
		w.d.r.t.Error("End without Begin")
	}
	w.open = false
	if err := w.d.r.endErr; err != nil {
		w.failed = true
		return err
	}
	e := fakeEnd{size: w.size, content: w.content}
	if damage != nil {
		e.damage = append([]image.Rectangle{}, damage...)
	}
	if border != nil {
		e.border = gfx.NewSurface(border.W, border.H)
		e.border.CopyFrom(border, 0, 0, border.W, border.H, 0, 0)
	}
	w.ends = append(w.ends, e)
	if w.bufSize != w.size {
		w.destroyBuffers()
		w.buffers = []*wayland.Buffer{w.d.buffer(w.size.X, w.size.Y), w.d.buffer(w.size.X, w.size.Y)}
		w.bufSize = w.size
	}
	w.turn++
	return w.s.Attach(w.buffers[w.turn%2], 0, 0)
}

func (w *fakeRWindow) Drop() {
	w.use("Drop")
	if !w.open {
		w.d.r.t.Error("Drop without Begin")
	}
	w.open = false
	w.drops++
}

func (w *fakeRWindow) destroyBuffers() {
	for _, b := range w.buffers {
		b.Destroy()
	}
	w.buffers = nil
}

func (w *fakeRWindow) Close() {
	if w.closes++; w.closes > 1 {
		w.d.r.t.Error("closed twice")
	}
	w.destroyBuffers()
	w.marker.Destroy()
}

type fakeCanvas struct {
	*gfx.Surface
	kept bool
}

func (c *fakeCanvas) Kept() bool    { return c.kept }
func (c *fakeCanvas) LCDText() bool { return true }
func (c *fakeCanvas) CopyArea(r image.Rectangle, to image.Point) {
	c.CopyFrom(c.Surface, r.Min.X, r.Min.Y, r.Dx(), r.Dy(), to.X, to.Y)
}

// renderFixture is an app with one window that has a fake Renderer.
type renderFixture struct {
	t  *testing.T
	s  *wlFake
	wl *renderWl
	r  *fakeRenderer
	a  *App
	w  *Window
	ww *wlWindow
}

func newRenderFixture(t *testing.T, wo renderWlOptions, o Options) *renderFixture {
	t.Helper()
	s, wl := newRenderWl(t, wo)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	t.Cleanup(a.Close)
	r := newFakeRenderer(t)
	if o.Renderer == nil {
		o.Renderer = r
	}
	if o.Width == 0 {
		o.Width, o.Height = 200, 100
	}
	w, err := a.NewWindow(o)
	if err != nil {
		t.Fatal(err)
	}
	f := &renderFixture{t: t, s: s, wl: wl, r: r, a: a, w: w, ww: w.be.(*wlWindow)}
	f.events()
	return f
}

// events handles what the compositor has sent so far and returns the
// app's events.
func (f *renderFixture) events() []Event {
	f.t.Helper()
	// The compositor's answers to what was sent are read before the
	// round trip ends.
	if err := f.ww.b.conn.Roundtrip(); err != nil {
		f.t.Fatal(err)
	}
	var evs []Event
	for e := range f.a.PollTimeout(0) {
		evs = append(evs, e)
	}
	return evs
}

func resized(evs []Event, w *Window) bool {
	return slices.ContainsFunc(evs, func(e Event) bool { r, ok := e.(ResizeEvent); return ok && r.Window == w })
}

// frame draws a frame on the Renderer and presents it.
func (f *renderFixture) frame(damage ...gfx.Rect) FrameCanvas {
	f.t.Helper()
	c := f.w.BeginFrame()
	if c == nil {
		f.t.Fatalf("BeginFrame = nil; %+v", f.w.RendererInfo())
	}
	var err error
	if damage == nil {
		err = f.w.Present()
	} else {
		err = f.w.PresentDamage(damage...)
	}
	if err != nil {
		f.t.Fatal(err)
	}
	f.events()
	return c
}

// cpu draws a frame on the framebuffer and presents it.
func (f *renderFixture) cpu() *gfx.Surface {
	f.t.Helper()
	fb := f.w.Framebuffer()
	fb.Clear(gfx.RGB(9, 8, 7))
	if err := f.w.Present(); err != nil {
		f.t.Fatal(err)
	}
	f.events()
	return fb
}

func (f *renderFixture) info(gpu bool, err string) {
	f.t.Helper()
	i := f.w.RendererInfo()
	got := ""
	if i.Err != nil {
		got = i.Err.Error()
	}
	if i.GPU != gpu || got != err {
		f.t.Errorf("RendererInfo = %+v, want GPU %v and error %q", i, gpu, err)
	}
}

// attach is one wl_surface.attach, and whose buffer it named.
type attach struct {
	surface uint32
	buffer  uint32
	kind    string // "gpu", "shm" or "null"
}

// attaches lists the attach requests so far. It reports a buffer that
// wasn't the Renderer's attached to a surface that the Renderer has, and
// a destroyed one.
func (f *renderFixture) attaches() []attach {
	f.t.Helper()
	if err := f.ww.b.conn.Roundtrip(); err != nil {
		f.t.Fatal(err)
	}
	ids := map[uint32]bool{}
	for _, d := range f.r.displays {
		d.mu.Lock()
		for id := range d.ids {
			ids[id] = true
		}
		d.mu.Unlock()
	}
	surfaceOf := map[uint32]uint32{} // marker -> surface
	for _, d := range f.r.displays {
		for _, w := range d.windows {
			surfaceOf[w.marker.ID()] = w.s.ID()
		}
	}
	f.s.mu.Lock()
	reqs := slices.Clone(f.s.reqs)
	f.s.mu.Unlock()
	has := map[uint32]int{} // surface -> live markers
	gone := map[uint32]bool{}
	var out []attach
	for _, q := range reqs {
		switch {
		case q.iface == "wl_shm_pool" && q.op == 0:
			if s, ok := surfaceOf[wle.Uint32(q.args)]; ok {
				has[s]++
			}
		case q.iface == "wl_buffer" && q.op == 0:
			gone[q.id] = true
			if s, ok := surfaceOf[q.id]; ok {
				has[s]--
			}
		case q.iface == "wl_surface" && q.op == 1:
			a := attach{surface: q.id, buffer: wle.Uint32(q.args), kind: "shm"}
			switch {
			case a.buffer == 0:
				a.kind = "null"
			case ids[a.buffer]:
				a.kind = "gpu"
			}
			if a.kind == "shm" && has[q.id] > 0 {
				f.t.Errorf("a buffer of the CPU renderer was attached while the Renderer had surface %d", q.id)
			}
			if gone[a.buffer] {
				f.t.Errorf("the destroyed buffer %d was attached", a.buffer)
			}
			out = append(out, a)
		}
	}
	return out
}

// kinds are the kinds of the attaches on the window's surface.
func (f *renderFixture) kinds() []string {
	f.t.Helper()
	var out []string
	for _, a := range f.attaches() {
		if a.surface == f.ww.surface.ID() {
			out = append(out, a.kind)
		}
	}
	return out
}

// damages returns the damage_buffer and damage requests since the n-th
// request, and the count now.
func (f *renderFixture) damages(since int) (rs []image.Rectangle, n int) {
	f.t.Helper()
	if err := f.ww.b.conn.Roundtrip(); err != nil {
		f.t.Fatal(err)
	}
	var all []image.Rectangle
	for _, q := range f.s.requests("wl_surface") {
		if q.id == f.ww.surface.ID() && (q.op == 2 || q.op == 9) {
			v := func(i int) int { return int(int32(wle.Uint32(q.args[4*i:]))) }
			all = append(all, image.Rect(v(0), v(1), v(0)+v(2), v(1)+v(3)))
		}
	}
	return all[since:], len(all)
}

// Until the card is open the window is drawn by the CPU; then the
// Renderer takes the surface over, and no buffer of the CPU renderer is
// attached from then on.
func TestRenderOpeningThenRenderer(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{Title: "open"})
	f.r.opening = true
	f.info(false, "")
	for range 3 {
		if c := f.w.BeginFrame(); c != nil {
			t.Fatal("a canvas while the card is opening")
		}
		if i := f.w.RendererInfo(); i != (RendererInfo{}) {
			t.Errorf("RendererInfo while opening = %+v", i)
		}
		f.cpu()
	}
	if f.r.made() != 0 {
		t.Fatal("a render window while opening")
	}
	f.r.opening = false
	c := f.w.BeginFrame()
	if c == nil {
		t.Fatal("no canvas after the card opened")
	}
	if fw, fh := f.w.FramebufferSize(); c.(*fakeCanvas).W != fw || c.(*fakeCanvas).H != fh {
		t.Errorf("canvas %dx%d, framebuffer %dx%d", c.(*fakeCanvas).W, c.(*fakeCanvas).H, fw, fh)
	}
	if err := f.w.Present(); err != nil {
		t.Fatal(err)
	}
	f.events()
	f.info(true, "")
	if i := f.w.RendererInfo(); i.Card != "fake card" || i.NoHelper != errFakeHelper {
		t.Errorf("card %q", i.Card)
	}
	if age := f.w.FramebufferAge(); age != 0 {
		t.Errorf("FramebufferAge = %d on the Renderer", age)
	}
	if p := f.w.PreviousFrame(); p != nil {
		t.Errorf("PreviousFrame = %dx%d on the Renderer", p.W, p.H)
	}
	for range 3 {
		f.frame()
	}
	k := f.kinds()
	if want := []string{"shm", "shm", "shm", "gpu", "gpu", "gpu", "gpu"}; !slices.Equal(k, want) {
		t.Errorf("attaches %v, want %v", k, want)
	}
	// The CPU renderer's buffers that the compositor has given back are
	// freed.
	for _, sb := range f.ww.buffers {
		if !sb.busy {
			t.Errorf("an idle buffer of %dx%d is kept", sb.w, sb.h)
		}
	}
}

func TestRenderSameCanvas(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	c := f.w.BeginFrame()
	if c == nil || f.w.BeginFrame() != c {
		t.Fatal("BeginFrame twice gave another canvas")
	}
	if n := f.r.window().begins; n != 1 {
		t.Errorf("%d Begins, want 1", n)
	}
	if err := f.w.Present(); err != nil {
		t.Fatal(err)
	}
	if n := len(f.r.window().ends); n != 1 {
		t.Errorf("%d Ends, want 1", n)
	}
}

// FramePending leaves a frame alone that was begun, also when the window has
// become translucent since, which its next frame needs another surface for.
func TestRenderPendingKeepsFrame(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	r := f.r.window()
	f.w.BeginFrame()
	f.w.SetTranslucent(true)
	f.w.FramePending()
	if r.closes != 0 {
		t.Fatal("FramePending gave up the frame")
	}
	if err := f.w.Present(); err != nil {
		t.Fatal(err)
	}
	if n := len(r.ends); n != 2 {
		t.Errorf("%d Ends, want 2", n)
	}
	if !f.w.NeedsFrame() {
		t.Error("no further frame is asked for, so the window stays opaque")
	}
	if f.frame(); r.closes != 1 || f.r.window() == r || !f.r.window().options.Translucent {
		t.Error("the next frame isn't translucent")
	}
}

// Kept is true only for frames after one that was presented, with the
// same size.
func TestRenderKept(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	if f.frame().Kept() {
		t.Error("the first frame is kept")
	}
	if !f.frame().Kept() {
		t.Error("the second frame isn't kept")
	}
}

// FramePending is true while the Renderer has no buffer, and Poll wakes
// when it has one, whether another goroutine says so through Conn.Wake or
// the compositor sends an event.
func TestRenderFramePending(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	f.r.notReady.Store(true)
	if !f.w.FramePending() {
		t.Fatal("not pending without a buffer")
	}
	start := time.Now()
	for range f.a.PollTimeout(100 * time.Millisecond) {
	}
	if d := time.Since(start); d < 90*time.Millisecond {
		t.Errorf("Poll returned after %v with nothing ready", d)
	}
	if !f.w.FramePending() {
		t.Fatal("not pending without a buffer")
	}
	// From another goroutine.
	wake := f.r.displays[0].wake
	timer := time.AfterFunc(50*time.Millisecond, func() { f.r.notReady.Store(false); wake() })
	defer timer.Stop()
	start = time.Now()
	for range f.a.PollTimeout(2 * time.Second) {
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("Poll took %v to wake", d)
	}
	if f.w.FramePending() {
		t.Error("still pending")
	}
	// By an event of the compositor.
	rw := f.r.window()
	f.r.notReady.Store(true)
	release := rw.buffers[rw.turn%2]
	release.OnRelease = func() { f.r.notReady.Store(false) }
	if !f.w.FramePending() {
		t.Fatal("not pending without a buffer")
	}
	timer2 := time.AfterFunc(50*time.Millisecond, func() { f.s.send(release.ID(), 0) })
	defer timer2.Stop()
	start = time.Now()
	for range f.a.PollTimeout(2 * time.Second) {
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("Poll took %v to wake on the release", d)
	}
	if f.w.FramePending() {
		t.Error("still pending")
	}
}

// The event that frees a buffer may be read by something else that reads
// the connection, such as closing a popup or asking for the clipboard.
// Poll must not wait for another one then.
func TestRenderPendingAfterDispatchElsewhere(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	f.events()
	rw := f.r.window()
	release := rw.buffers[rw.turn%2]
	release.OnRelease = func() { f.r.notReady.Store(false) }
	f.r.notReady.Store(true)
	if !f.w.FramePending() {
		t.Fatal("not pending without a buffer")
	}
	f.s.send(release.ID(), 0)
	if err := f.ww.b.conn.Roundtrip(); err != nil { // reads the release
		t.Fatal(err)
	}
	if f.r.notReady.Load() {
		t.Fatal("the release wasn't read")
	}
	start := time.Now()
	for range f.a.PollTimeout(2 * time.Second) {
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("Poll waited %v though the buffer was there", d)
	}
}

// BeginFrame waits for a buffer when the app didn't ask FramePending.
func TestRenderBeginWaits(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	f.r.notReady.Store(true)
	wake := f.r.displays[0].wake
	timer := time.AfterFunc(100*time.Millisecond, func() { f.r.notReady.Store(false); wake() })
	defer timer.Stop()
	start := time.Now()
	if f.w.BeginFrame() == nil {
		t.Fatalf("no canvas; %+v", f.w.RendererInfo())
	}
	if d := time.Since(start); d < 80*time.Millisecond || d > renderWait {
		t.Errorf("BeginFrame took %v", d)
	}
	f.info(true, "")
}

// Without a buffer for renderWait BeginFrame gives up, and the CPU draws.
func TestRenderBeginGivesUp(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	rw := f.r.window()
	f.r.notReady.Store(true)
	start := time.Now()
	if f.w.BeginFrame() != nil {
		t.Fatal("a canvas without a buffer")
	}
	if d := time.Since(start); d < renderWait || d > renderWait+time.Second {
		t.Errorf("BeginFrame gave up after %v", d)
	}
	if rw.closes != 1 {
		t.Errorf("the render window was closed %d times", rw.closes)
	}
	f.info(false, "window: the screen gives no picture back")
	if !resized(f.events(), f.w) {
		t.Error("no ResizeEvent asks for a new frame")
	}
	f.cpu()
	if k := f.kinds(); k[len(k)-1] != "shm" {
		t.Errorf("attaches %v", k)
	}
}

// Damage goes to the Renderer and to the compositor in device pixels.
func TestRenderDamage(t *testing.T) {
	for _, sc := range []float64{1, 1.25, 2} {
		t.Run(fmt.Sprint(sc), func(t *testing.T) {
			f := newRenderFixture(t, renderWlOptions{fractional: true}, Options{Width: 100, Height: 80})
			f.setScale(sc)
			f.frame() // the first frame passes the border and damages all
			rw := f.r.window()
			_, n := f.damages(0)
			at := rw.content
			if rw.ends[len(rw.ends)-1].border == nil {
				t.Fatal("no border with the first frame")
			}

			f.frame(gfx.Rect{X: 1, Y: 1, W: 3, H: 3}, gfx.Rect{X: 90, Y: 70, W: 50, H: 50}, gfx.Rect{X: 200, W: 5, H: 5})
			fw, fh := f.w.FramebufferSize()
			scale := func(x0, y0, x1, y1 float64) image.Rectangle {
				return image.Rect(int(x0*sc), int(y0*sc), int(x1*sc+0.999), int(y1*sc+0.999)).Intersect(image.Rect(0, 0, fw, fh))
			}
			want := []image.Rectangle{scale(1, 1, 4, 4), scale(90, 70, 140, 120)}
			e := rw.ends[len(rw.ends)-1]
			if !slices.Equal(e.damage, want) {
				t.Errorf("damage %v, want %v", e.damage, want)
			}
			var got []image.Rectangle
			got, n = f.damages(n)
			var shifted []image.Rectangle
			for _, r := range want {
				shifted = append(shifted, r.Add(at.Min))
			}
			if !slices.Equal(got, shifted) {
				t.Errorf("damage_buffer %v, want %v", got, shifted)
			}

			// Nothing changed.
			f.w.BeginFrame()
			if err := f.w.PresentDamage(); err != nil {
				t.Fatal(err)
			}
			e = rw.ends[len(rw.ends)-1]
			if e.damage == nil || len(e.damage) != 0 {
				t.Errorf("empty damage is %#v, want empty and not nil", e.damage)
			}
			got, n = f.damages(n)
			if len(got) != 0 {
				t.Errorf("damage_buffer %v for nothing", got)
			}

			// Everything may have.
			f.frame()
			e = rw.ends[len(rw.ends)-1]
			if e.damage != nil {
				t.Errorf("damage %v, want nil", e.damage)
			}
			got, _ = f.damages(n)
			if want := []image.Rectangle{{Max: e.size}}; !slices.Equal(got, want) {
				t.Errorf("damage_buffer %v, want %v", got, want)
			}
		})
	}
}

// setScale gives the window a fractional scale.
func (f *renderFixture) setScale(s float64) {
	f.t.Helper()
	id := f.wl.fracID(f.ww.surface.ID())
	if id == 0 {
		f.t.Fatal("no fractional scale object")
	}
	f.s.send(id, 0, uint32(s*120))
	wlPump(f.t, f.a, "scale", func() bool { return f.w.Scale() == s })
}

// checkLayout checks that a frame of a window with client-side decorations
// has a buffer and a content of the sizes they should be at its scale.
func checkLayout(t *testing.T, w *Window, e fakeEnd) {
	t.Helper()
	fw, fh := w.FramebufferSize()
	s := w.Scale()
	m, th := scaled(decoMargin, s), scaled(decoTitle, s)
	want := image.Rect(m, m+th, m+fw, m+th+fh)
	if e.content != want {
		t.Errorf("content %v, want %v", e.content, want)
	}
	width, height := w.Size()
	size := image.Pt(scaled(width+2*decoMargin, s), scaled(height+decoTitle+2*decoMargin, s))
	if e.size != size {
		t.Errorf("buffer %v, want %v", e.size, size)
	}
}

// With client-side decorations the border goes to the Renderer when it
// changes and only then, and it holds the title bar.
func TestRenderDecorations(t *testing.T) {
	for _, sc := range []float64{1, 1.25, 2} {
		t.Run(fmt.Sprint(sc), func(t *testing.T) {
			f := newRenderFixture(t, renderWlOptions{fractional: true}, Options{Title: "deco", Width: 160, Height: 90})
			f.setScale(sc)
			f.frame()
			rw := f.r.window()
			if !rw.options.Decorated || rw.options.Translucent {
				t.Errorf("options %+v", rw.options)
			}
			last := func() fakeEnd { return rw.ends[len(rw.ends)-1] }
			checkLayout(t, f.w, last())
			b := last().border
			if b == nil {
				t.Fatal("no border with the first frame")
			}
			if size := image.Pt(b.W, b.H); size != last().size {
				t.Errorf("border %v, buffer %v", size, last().size)
			}
			at := last().content
			// The title bar is above the content and opaque; the content
			// is left for the canvas; the corner is see-through.
			if p := b.Pix[(at.Min.Y-int(sc*10))*b.Stride+4*(at.Min.X+at.Dx()/2)+3]; p != 255 {
				t.Errorf("title bar alpha %d", p)
			}
			for _, q := range []image.Point{at.Min.Add(image.Pt(5, 5)), {0, 0}} {
				if p := b.Pix[q.Y*b.Stride+4*q.X+3]; p != 0 {
					t.Errorf("alpha %d at %v", p, q)
				}
			}

			for range 2 {
				f.frame()
				if last().border != nil {
					t.Fatal("the same border was passed again")
				}
			}
			f.w.SetTitle("another")
			f.frame()
			if last().border == nil {
				t.Error("no border after a new title")
			}
			if got, _ := f.damages(0); got[len(got)-1] != (image.Rectangle{Max: last().size}) {
				t.Errorf("damage with a new border: %v", got[len(got)-1])
			}
			f.frame(gfx.Rect{W: 1, H: 1})
			if last().border != nil {
				t.Error("the border again")
			}
		})
	}
}

// With server-side decorations the content is the whole buffer and there
// is no border.
func TestRenderServerDecorations(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{serverDeco: true}, Options{Width: 160, Height: 90, Translucent: true})
	f.frame()
	f.frame()
	rw := f.r.window()
	if rw.options.Decorated || !rw.options.Translucent {
		t.Errorf("options %+v", rw.options)
	}
	for i, e := range rw.ends {
		if e.border != nil || e.size != image.Pt(160, 90) || e.content != image.Rect(0, 0, 160, 90) {
			t.Errorf("frame %d: size %v content %v border %v", i, e.size, e.content, e.border != nil)
		}
	}
}

func TestRenderResize(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{Width: 120, Height: 70})
	f.frame()
	rw := f.r.window()
	for _, z := range []image.Point{{200, 150}, {60, 40}, {61, 41}} {
		if err := f.w.SetSize(z.X, z.Y); err != nil {
			t.Fatal(err)
		}
		f.events()
		c := f.frame()
		if c.Kept() {
			t.Errorf("%v: kept after a resize", z)
		}
		e := rw.ends[len(rw.ends)-1]
		checkLayout(t, f.w, e)
		if got := image.Pt(c.(*fakeCanvas).Surface.W, c.(*fakeCanvas).Surface.H); got != z {
			t.Errorf("canvas %v, want %v", got, z)
		}
		if e.border == nil || image.Pt(e.border.W, e.border.H) != e.size {
			t.Errorf("%v: border not passed with the new size", z)
		}
		f.frame()
		if rw.ends[len(rw.ends)-1].border != nil {
			t.Errorf("%v: border passed again", z)
		}
	}
}

// A size change between BeginFrame and Present: the frame has the old size
// and must not be shown as one of the new.
func TestRenderResizeDuringFrame(t *testing.T) {
	for _, deco := range []bool{true, false} {
		t.Run(fmt.Sprintf("serverDeco=%v", !deco), func(t *testing.T) {
			f := newRenderFixture(t, renderWlOptions{serverDeco: !deco}, Options{Width: 120, Height: 70})
			f.frame()
			rw := f.r.window()
			f.events()
			if f.w.BeginFrame() == nil {
				t.Fatal("no canvas")
			}
			if err := f.w.SetSize(200, 150); err != nil {
				t.Fatal(err)
			}
			ends := len(rw.ends)
			if err := f.w.Present(); err != nil {
				t.Fatal(err)
			}
			for _, e := range rw.ends[ends:] {
				if e.border != nil && image.Pt(e.border.W, e.border.H) != e.size {
					t.Errorf("a border of %v for a frame of %v", image.Pt(e.border.W, e.border.H), e.size)
				}
			}
			evs := f.events()
			if !resized(evs, f.w) {
				t.Error("no ResizeEvent asks for a new frame")
			}
			c := f.frame()
			if z := image.Pt(c.(*fakeCanvas).Surface.W, c.(*fakeCanvas).Surface.H); z != image.Pt(200, 150) {
				t.Errorf("canvas of %v after the resize", z)
			}
		})
	}
}

// BeginFrame again after a size change gives a canvas of the new size.
func TestRenderBeginAfterResizeDuringFrame(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{Width: 120, Height: 70})
	f.w.BeginFrame()
	if err := f.w.SetSize(200, 150); err != nil {
		t.Fatal(err)
	}
	f.events()
	c := f.w.BeginFrame()
	if c == nil {
		t.Fatal("no canvas")
	}
	if z := image.Pt(c.(*fakeCanvas).Surface.W, c.(*fakeCanvas).Surface.H); z != image.Pt(200, 150) {
		t.Errorf("canvas of %v after the resize", z)
	}
	if rw := f.r.window(); rw.drops != 1 {
		t.Errorf("the old frame was dropped %d times", rw.drops)
	}
	if err := f.w.Present(); err != nil {
		t.Fatal(err)
	}
}

// Hide with a frame open drops it; Show draws on the Renderer again.
func TestRenderHideShow(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{Title: "hide"})
	f.frame()
	rw := f.r.window()
	if f.w.BeginFrame() == nil {
		t.Fatal("no canvas")
	}
	f.w.Hide()
	ends, attaches := len(rw.ends), len(f.attaches())
	if err := f.w.Present(); err != nil {
		t.Fatal(err)
	}
	if rw.drops != 1 || len(rw.ends) != ends {
		t.Errorf("%d drops and %d ends for a frame of a hidden window", rw.drops, len(rw.ends)-ends)
	}
	if got := len(f.attaches()); got != attaches {
		t.Errorf("%d attaches while hidden", got-attaches)
	}
	f.events()
	if !f.w.FramePending() {
		t.Error("a hidden window isn't pending")
	}
	f.w.Show()
	f.events()
	_, n := f.damages(0)
	f.frame()
	got, _ := f.damages(n)
	if e := rw.ends[len(rw.ends)-1]; !slices.Equal(got, []image.Rectangle{{Max: e.size}}) {
		t.Errorf("the first frame after Show damages %v, want all", got)
	}
	f.info(true, "")
	if rw.closes != 0 {
		t.Error("the render window was closed by Hide")
	}
	if k := f.kinds(); k[len(k)-1] != "gpu" || slices.Contains(k, "shm") {
		t.Errorf("attaches %v", k)
	}
}

// An error of the Renderer: the window goes back to the CPU renderer, is
// asked to be drawn again, and tries the Renderer after a pause.
func TestRenderErrors(t *testing.T) {
	boom := errors.New("boom")
	for _, where := range []string{"new", "ready", "begin", "end"} {
		t.Run(where, func(t *testing.T) {
			f := newRenderFixture(t, renderWlOptions{}, Options{})
			if where != "new" {
				f.frame()
			}
			set := func(err error) {
				f.r.newErr, f.r.readyErr, f.r.beginErr, f.r.endErr = nil, nil, nil, nil
				switch where {
				case "new":
					f.r.newErr = err
				case "ready":
					f.r.readyErr = err
				case "begin":
					f.r.beginErr = err
				case "end":
					f.r.endErr = err
				}
			}
			set(boom)
			var old *fakeRWindow
			if where != "new" {
				old = f.r.window()
			}
			c := f.w.BeginFrame()
			if where == "end" {
				if c == nil {
					t.Fatal("no canvas")
				}
				if err := f.w.Present(); err != nil {
					t.Fatalf("Present = %v; an error of the Renderer isn't Present's", err)
				}
			} else if c != nil {
				t.Fatal("a canvas")
			}
			if f.a.Err() != nil {
				t.Fatal(f.a.Err())
			}
			f.info(false, "boom")
			evs := f.events()
			if where != "new" {
				if old.closes != 1 {
					t.Errorf("closed %d times", old.closes)
				}
				if !resized(evs, f.w) {
					t.Error("no ResizeEvent asks for a new frame")
				}
			}
			news := f.r.displays[0].news
			// The CPU draws, and not the Renderer while the pause lasts.
			set(nil)
			if f.w.BeginFrame() != nil || f.r.displays[0].news != news {
				t.Fatal("the Renderer was tried again at once")
			}
			f.cpu()
			if k := f.kinds(); k[len(k)-1] != "shm" {
				t.Errorf("attaches %v", k)
			}
			if f.ww.gpu.after.Before(time.Now().Add(renderPause - time.Second)) {
				t.Errorf("the pause ends at %v", time.Until(f.ww.gpu.after))
			}
			f.ww.gpu.after = time.Time{} // as if it had passed
			f.frame()
			f.info(true, "")
			if k := f.kinds(); k[len(k)-1] != "gpu" {
				t.Errorf("attaches %v", k)
			}
		})
	}
}

// After too many failures the Renderer is tried seldom, but still, and after
// one that is for good never.
func TestRenderGivesUp(t *testing.T) {
	t.Run("too many", func(t *testing.T) {
		f := newRenderFixture(t, renderWlOptions{}, Options{})
		f.r.beginErr = errors.New("boom")
		for i := range renderFails + 1 {
			f.ww.gpu.after = time.Now().Add(-time.Second)
			if f.w.BeginFrame() != nil {
				t.Fatal("a canvas")
			}
			if got := f.r.made(); got != i+1 {
				t.Fatalf("%d render windows after %d failures", got, i+1)
			}
			f.cpu()
		}
		for i := range 40 { // and the pause grows no more
			if left := time.Until(f.ww.gpu.after); left > renderRest || left < renderRest-time.Minute {
				t.Fatalf("a pause of %v after %d failures", left, renderFails+1+i)
			}
			n := f.r.made()
			if f.w.BeginFrame() != nil || f.r.made() != n {
				t.Fatal("tried again during the pause")
			}
			f.info(false, "boom")
			f.ww.gpu.after = time.Now().Add(-time.Second)
			if f.w.BeginFrame() != nil || f.r.made() != n+1 {
				t.Fatalf("not tried again after %d failures", renderFails+1+i)
			}
			f.cpu()
		}
		f.r.beginErr = nil
		f.ww.gpu.after = time.Now().Add(-time.Second)
		f.frame()
		f.info(true, "")
	})
	for _, where := range []string{"new", "end"} {
		t.Run("unsupported "+where, func(t *testing.T) {
			f := newRenderFixture(t, renderWlOptions{}, Options{})
			err := fmt.Errorf("%w: no layout", render.ErrUnsupported)
			if where == "new" {
				f.r.newErr = err
				if f.w.BeginFrame() != nil {
					t.Fatal("a canvas")
				}
			} else {
				f.r.endErr = err
				f.w.BeginFrame()
				if err := f.w.Present(); err != nil {
					t.Fatal(err)
				}
			}
			news := f.r.displays[0].news
			f.r.newErr, f.r.endErr = nil, nil
			f.ww.gpu.after = time.Now().Add(-time.Second)
			if f.w.BeginFrame() != nil || f.r.displays[0].news != news {
				t.Error("tried again after ErrUnsupported")
			}
			f.cpu()
			f.info(false, err.Error())
		})
	}
	t.Run("no Wayland", func(t *testing.T) {
		f := newRenderFixture(t, renderWlOptions{}, Options{Renderer: &fakeRenderer{}})
		if f.w.BeginFrame() != nil {
			t.Fatal("a canvas")
		}
		f.info(false, "window: the Renderer doesn't work on this system")
		f.cpu()
	})
}

// FramePending itself may meet the error: the window is not pending then,
// and Poll returns for the new frame.
func TestRenderErrorInFramePending(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	f.r.readyErr = errors.New("lost")
	if f.w.FramePending() {
		t.Error("pending after the error")
	}
	var evs []Event
	for e := range f.a.PollTimeout(2 * time.Second) {
		evs = append(evs, e)
	}
	if !resized(evs, f.w) {
		t.Errorf("no ResizeEvent; %#v", evs)
	}
	f.info(false, "lost")
}

// A window at rest is drawn again when the card is lost, by the CPU: its last
// frame may be lost too.
func TestRenderLostAtRest(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	f.events()
	f.r.lost = errors.New("crashed")
	f.r.displays[0].wake()
	var evs []Event
	for e := range f.a.PollTimeout(10 * time.Second) {
		if evs = append(evs, e); resized(evs, f.w) {
			break
		}
	}
	if !resized(evs, f.w) {
		t.Errorf("no ResizeEvent; %#v", evs)
	}
	f.info(false, "crashed")
	if n := f.r.window().closes; n != 1 {
		t.Errorf("the Renderer's window was closed %d times", n)
	}
	f.cpu()
}

// A window at rest is drawn again when its Renderer wants to change something,
// such as to HDR, and stays with it.
func TestRenderAgain(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	f.events()
	if f.w.RendererInfo().HDR {
		t.Error("HDR from the start")
	}
	f.r.again, f.r.hdr = true, true
	f.r.displays[0].wake()
	var evs []Event
	for e := range f.a.PollTimeout(10 * time.Second) {
		if evs = append(evs, e); resized(evs, f.w) {
			break
		}
	}
	if !resized(evs, f.w) {
		t.Errorf("no ResizeEvent; %#v", evs)
	}
	f.frame()
	f.info(true, "")
	if !f.w.RendererInfo().HDR || f.r.made() != 1 {
		t.Errorf("RendererInfo = %+v, %d render windows", f.w.RendererInfo(), f.r.made())
	}
	f.events()
	f.r.displays[0].wake()
	for e := range f.a.PollTimeout(50 * time.Millisecond) {
		if _, ok := e.(ResizeEvent); ok {
			t.Error("drawn again without an end")
		}
	}
}

// Framebuffer gives the surface back to the CPU renderer, which starts
// with new buffers of unknown contents, and BeginFrame takes it again.
func TestRenderFramebufferAfterCanvas(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{noRelease: true}, Options{})
	f.cpu() // the compositor keeps the buffer of this frame
	f.frame()
	f.frame()
	rw := f.r.window()
	if p := f.w.PreviousFrame(); p != nil {
		t.Error("PreviousFrame is a frame older than the last on the Renderer")
	}
	// Now the compositor gives the CPU renderer's buffer back.
	for _, sb := range f.ww.buffers {
		sb.busy = false
	}
	fb := f.w.Framebuffer()
	if rw.closes != 1 {
		t.Fatalf("Framebuffer closed the render window %d times", rw.closes)
	}
	if age := f.w.FramebufferAge(); age != 0 {
		t.Errorf("FramebufferAge = %d after frames of the Renderer", age)
	}
	fb.Clear(gfx.RGB(0, 0, 0))
	if err := f.w.Present(); err != nil {
		t.Fatal(err)
	}
	f.events()
	f.info(false, ErrNoBeginFrame.Error())
	f.frame()
	f.info(true, "")
	if f.r.made() != 2 {
		t.Errorf("%d render windows", f.r.made())
	}
	if want := []string{"shm", "gpu", "gpu", "shm", "gpu"}; !slices.Equal(f.kinds(), want) {
		t.Errorf("attaches %v, want %v", f.kinds(), want)
	}
}

// The Renderer's first frame is lost, after frames of the CPU renderer. The
// buffers that those left lack it, so none may claim an age: an app that
// redraws by the age would show a frame without what the lost one drew.
func TestRenderLostFrameAge(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{serverDeco: true}, Options{})
	f.r.opening = true
	for range 3 {
		if f.w.BeginFrame() != nil {
			t.Fatal("a canvas while the card is being opened")
		}
		f.cpu()
	}
	f.r.opening, f.r.endErr = false, errors.New("the card is lost")
	f.frame()
	if f.w.BeginFrame() != nil {
		t.Fatalf("a canvas after the loss; %+v", f.w.RendererInfo())
	}
	f.w.Framebuffer()
	if age := f.w.FramebufferAge(); age != 0 {
		t.Errorf("FramebufferAge %d after a lost frame, want 0", age)
	}
	if f.w.PreviousFrame() != nil {
		t.Error("PreviousFrame after a lost frame is older than the frame presented last")
	}
}

// A framebuffer that was asked for and never presented must not come back
// after frames of the Renderer, whose buffers are freed.
func TestRenderFramebufferHeld(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.w.Framebuffer()
	f.frame()
	f.info(true, "")
	f.cpu()
	for _, k := range f.kinds() {
		if k == "null" {
			t.Errorf("attaches %v: a buffer that was destroyed", f.kinds())
		}
	}
}

// The card may be there between Framebuffer and Present: what was asked
// for is shown, and the Renderer doesn't keep the surface.
func TestRenderReadyBetweenFramebufferAndPresent(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.r.opening = true
	if f.w.BeginFrame() != nil {
		t.Fatal("a canvas while opening")
	}
	fb := f.w.Framebuffer()
	f.r.opening = false
	f.w.FramePending() // makes the render window
	fb.Clear(gfx.RGB(0, 0, 0))
	if err := f.w.Present(); err != nil {
		t.Fatal(err)
	}
	f.events()
	f.attaches() // reports a buffer of the CPU renderer on the Renderer's surface
	f.frame()
	f.info(true, "")
}

// Popups have the Renderer of their window, and may be see-through.
func TestRenderPopup(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	p, err := f.w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10, W: 20, H: 10}, Width: 80, Height: 40, Margin: 6})
	if err != nil {
		t.Fatal(err)
	}
	f.events()
	c := p.BeginFrame()
	if c == nil {
		t.Fatalf("no canvas for the popup; %+v", p.RendererInfo())
	}
	rw := f.r.window()
	if rw.s.ID() != p.be.(*wlWindow).surface.ID() {
		t.Fatal("the render window isn't the popup's")
	}
	if !rw.options.Translucent || rw.options.Decorated {
		t.Errorf("popup options %+v", rw.options)
	}
	if err := p.Present(); err != nil {
		t.Fatal(err)
	}
	e := rw.ends[len(rw.ends)-1]
	if fw, fh := p.FramebufferSize(); e.border != nil || e.size != image.Pt(fw, fh) || e.content != image.Rect(0, 0, fw, fh) || fw != 92 || fh != 52 {
		t.Errorf("popup frame of %v, content %v, border %v", e.size, e.content, e.border != nil)
	}
	if !p.RendererInfo().GPU {
		t.Error("popup not drawn by the Renderer")
	}
	p.Close()
	if rw.closes != 1 {
		t.Errorf("the popup's render window was closed %d times", rw.closes)
	}
	// Closing the parent closes the popups' too.
	p2, err := f.w.NewPopup(PopupOptions{Anchor: gfx.Rect{W: 5, H: 5}, Width: 20, Height: 20})
	if err != nil {
		t.Fatal(err)
	}
	f.events()
	if p2.BeginFrame() == nil {
		t.Fatal("no canvas")
	}
	rw2 := f.r.window()
	f.w.Close()
	if rw2.closes != 1 || f.r.displays[0].windows[0].closes != 1 {
		t.Errorf("closed %d and %d times", rw2.closes, f.r.displays[0].windows[0].closes)
	}
	if rw2.drops != 0 || len(rw2.ends) != 0 {
		t.Error("the open frame of a closed popup was used")
	}
}

// Close with a frame open closes the render window, which drops it.
func TestRenderCloseWithFrame(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	rw := f.r.window()
	if f.w.BeginFrame() == nil {
		t.Fatal("no canvas")
	}
	ends := len(rw.ends)
	f.w.Close()
	if rw.closes != 1 || len(rw.ends) != ends {
		t.Errorf("closed %d times, %d ends", rw.closes, len(rw.ends)-ends)
	}
	if err := f.w.Present(); err != nil {
		t.Error(err)
	}
	if f.w.BeginFrame() != nil {
		t.Error("BeginFrame on a closed window")
	}
	if i := f.w.RendererInfo(); i != (RendererInfo{}) {
		t.Errorf("RendererInfo of a closed window = %+v", i)
	}
}

// Windows with the same Renderer share its display, which App.Close closes
// once; another Renderer has its own.
func TestRenderDisplays(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{Title: "one"})
	f.frame()
	other := newFakeRenderer(t)
	var ws []*Window
	for _, r := range []Renderer{f.r, other} {
		w, err := f.a.NewWindow(Options{Title: "two", Width: 50, Height: 40, Renderer: r})
		if err != nil {
			t.Fatal(err)
		}
		ws = append(ws, w)
		f.events()
		if w.BeginFrame() == nil {
			t.Fatalf("no canvas; %+v", w.RendererInfo())
		}
		if err := w.Present(); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.r.displays) != 1 || len(f.r.displays[0].windows) != 2 || len(other.displays) != 1 {
		t.Fatalf("%d displays and %d windows, %d displays of the other", len(f.r.displays), f.r.made(), len(other.displays))
	}
	a, b := f.r.displays[0].windows[0], f.r.displays[0].windows[1]
	if a.s == b.s || len(a.ends) != 1 || len(b.ends) != 1 {
		t.Error("the windows aren't apart")
	}
	ws[0].Close()
	if b.closes != 1 || a.closes != 0 || f.r.displays[0].closes != 0 {
		t.Errorf("closing one window: %d %d %d", b.closes, a.closes, f.r.displays[0].closes)
	}
	f.frame()
	f.a.Close()
	f.a.Close()
	for _, d := range []*fakeDisplay{f.r.displays[0], other.displays[0]} {
		if d.closes != 1 {
			t.Errorf("display closed %d times", d.closes)
		}
		for _, w := range d.windows {
			if w.closes != 1 {
				t.Errorf("window closed %d times", w.closes)
			}
		}
	}
}

// Without a Renderer there is nothing to report and no canvas.
func TestRenderNone(t *testing.T) {
	_, _ = newRenderWl(t, renderWlOptions{})
	a := NewApp()
	defer a.Close()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if w.BeginFrame() != nil {
		t.Error("a canvas without a Renderer")
	}
	if i := w.RendererInfo(); i != (RendererInfo{}) {
		t.Errorf("RendererInfo = %+v", i)
	}
}

// An app that only asks for the framebuffer never has a render window.
func TestRenderOnlyFramebuffer(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	for range 3 {
		f.cpu()
		f.w.FramePending()
	}
	if f.r.made() != 0 {
		t.Error("a render window was made")
	}
}

// A lost connection while BeginFrame waits.
func TestRenderConnectionLost(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	f.r.notReady.Store(true)
	timer := time.AfterFunc(50*time.Millisecond, func() { f.s.conn.Close() })
	defer timer.Stop()
	if f.w.BeginFrame() != nil {
		t.Fatal("a canvas")
	}
	if f.a.Err() == nil {
		t.Error("App.Err = nil")
	}
}

// X11 windows have no Renderer: BeginFrame is nil and RendererInfo says
// why.
func TestRenderX11(t *testing.T) {
	_, a, _ := x11Fake(t, x11test.Options{})
	r := newFakeRenderer(t)
	w, err := a.NewWindow(Options{Renderer: r})
	if err != nil {
		t.Fatal(err)
	}
	if w.BeginFrame() != nil {
		t.Error("a canvas on X11")
	}
	i := w.RendererInfo()
	if i.GPU || i.Card != "" || !errors.Is(i.Err, errNoRenderer) {
		t.Errorf("RendererInfo = %+v", i)
	}
	if len(r.displays) != 0 {
		t.Error("the Renderer was opened")
	}
}

// A dialog or tool window has the Renderer of the window that it belongs to.
func TestRenderOwned(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	d, err := f.w.App().NewWindow(Options{Title: "dialog", Width: 80, Height: 60, Owner: f.w, Modal: true})
	if err != nil {
		t.Fatal(err)
	}
	f.events()
	if d.BeginFrame() == nil {
		t.Fatalf("no canvas for the dialog; %+v", d.RendererInfo())
	}
	if rw := f.r.window(); rw.s.ID() != d.be.(*wlWindow).surface.ID() {
		t.Error("the render window isn't the dialog's")
	}
}

// When the compositor leaves the decorations to the app after all, or takes
// them over, the pictures must be of the other kind.
func TestRenderDecorationsChange(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{serverDeco: true}, Options{Width: 160, Height: 90})
	f.frame()
	ww := f.w.be.(*wlWindow)
	for i, csd := range []bool{true, false} {
		old := f.r.window()
		ww.csd = csd
		f.frame()
		rw := f.r.window()
		if old.closes != 1 || rw == old || rw.options.Decorated != csd {
			t.Fatalf("change %d: closed %d times, options %+v", i, old.closes, rw.options)
		}
		if e := rw.ends[len(rw.ends)-1]; (e.border != nil) != csd {
			t.Errorf("change %d: border %v", i, e.border != nil)
		}
	}
}

// Closing the last window with a Renderer lets go of the graphics card, and
// a window that comes later gets it again.
func TestRenderDisplayLeaves(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{Title: "main"})
	f.frame()
	r := newFakeRenderer(t)
	for i := range 2 {
		var ws []*Window
		for range 2 {
			w, err := f.a.NewWindow(Options{Title: "document", Renderer: r})
			if err != nil {
				t.Fatal(err)
			}
			f.events()
			if w.BeginFrame() == nil || w.Present() != nil {
				t.Fatal("no frame")
			}
			ws = append(ws, w)
		}
		ws[0].Close()
		if len(r.displays) != i+1 || r.displays[i].closes != 0 {
			t.Fatalf("round %d: %d displays, closed too early or opened again", i, len(r.displays))
		}
		ws[1].Close()
		if r.displays[i].closes != 1 {
			t.Errorf("round %d: closed %d times", i, r.displays[i].closes)
		}
	}
	if f.r.displays[0].closes != 0 {
		t.Error("the other Renderer's display was closed")
	}
}

// The renderers' pictures differ a little, and after a loss the last one may
// be half drawn, so the first frame of the other one damages everything.
func TestRenderDamageAtChange(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{serverDeco: true}, Options{Width: 100, Height: 80})
	small := gfx.Rect{X: 1, Y: 1, W: 2, H: 2}
	all := []image.Rectangle{image.Rect(0, 0, 100, 80)}
	f.r.opening = true
	f.w.BeginFrame()
	f.cpu()
	f.r.opening = false
	_, n := f.damages(0)
	f.frame(small)
	got, n := f.damages(n)
	if !slices.Equal(got, all) {
		t.Errorf("first frame of the card: damage %v, want %v", got, all)
	}
	f.frame(small)
	got, n = f.damages(n)
	if slices.Equal(got, all) {
		t.Error("the second damages everything too")
	}
	f.r.readyErr = errors.New("the card is lost")
	if f.w.BeginFrame() != nil {
		t.Fatal("a canvas")
	}
	f.w.Framebuffer()
	if err := f.w.PresentDamage(small); err != nil {
		t.Fatal(err)
	}
	f.events()
	if got, _ = f.damages(n); !slices.Equal(got, all) {
		t.Errorf("first frame of the CPU: damage %v, want %v", got, all)
	}
}

// Failures that are far apart, such as a card that is lost at every resume,
// don't add up. A busy card is none.
func TestRenderForgives(t *testing.T) {
	for _, z := range []struct {
		name string
		err  error
		ago  time.Duration
	}{{"far apart", errors.New("the card was lost"), renderForgive + time.Second}, {"busy", fmt.Errorf("%w now", render.ErrBusy), time.Second}} {
		f := newRenderFixture(t, renderWlOptions{}, Options{})
		for i := range renderFails + 3 {
			f.frame()
			f.r.beginErr = z.err
			if f.w.BeginFrame() != nil {
				t.Fatal("a canvas")
			}
			f.r.beginErr = nil
			f.cpu()
			if info := f.w.RendererInfo(); info.GPU || !errors.Is(info.Err, z.err) {
				t.Errorf("%s: info %+v", z.name, info)
			}
			f.ww.gpu.after = time.Now().Add(-z.ago)
			if c := f.w.BeginFrame(); c == nil {
				t.Fatalf("%s: given up after failure %d", z.name, i+1)
			}
			f.w.Present()
			f.events()
		}
	}
}

// What is wrong with popups is remembered beyond each of them.
func TestRenderPopupTrouble(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	made := 0
	for i := range 3 {
		p, err := f.w.NewPopup(PopupOptions{Anchor: gfx.Rect{W: 5, H: 5}, Width: 20, Height: 20})
		if err != nil {
			t.Fatal(err)
		}
		f.events()
		f.r.beginErr = render.ErrUnsupported
		if p.BeginFrame() != nil || p.RendererInfo().Err == nil {
			t.Errorf("popup %d: %+v", i, p.RendererInfo())
		}
		f.r.beginErr = nil
		if i == 0 {
			made = f.r.made()
		}
		p.Close()
	}
	if f.r.made() != made {
		t.Errorf("tried again: %d windows after %d", f.r.made(), made)
	}
	f.frame()
	if !f.w.RendererInfo().GPU {
		t.Error("the window itself lost its Renderer")
	}
}

// Popups that fail too often get the Renderer back later too.
func TestRenderPopupRests(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	popup := func(err error) (gpu bool) {
		t.Helper()
		p, e := f.w.NewPopup(PopupOptions{Anchor: gfx.Rect{W: 5, H: 5}, Width: 20, Height: 20})
		if e != nil {
			t.Fatal(e)
		}
		defer p.Close()
		f.events()
		f.r.beginErr = err
		defer func() { f.r.beginErr = nil }()
		gpu = p.BeginFrame() != nil
		if i := p.RendererInfo(); i.GPU != gpu || (i.Err == nil) != gpu {
			t.Errorf("%v, but info %+v", gpu, i)
		}
		return gpu
	}
	z := &f.ww.gpu.popups
	for range renderFails + 3 {
		z.after = time.Now().Add(-time.Second)
		if popup(errors.New("boom")) {
			t.Fatal("a canvas")
		}
	}
	if left := time.Until(z.after); left > renderRest || left < renderRest-time.Minute {
		t.Errorf("a pause of %v", left)
	}
	if popup(nil) {
		t.Error("tried again during the pause")
	}
	z.after = time.Now().Add(-time.Second)
	if !popup(nil) {
		t.Error("not tried again after the pause")
	}
}

// Two ways to say that the CPU draws, also for a window with an owner.
func TestRenderCPUChosen(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	f.frame()
	d, err := f.a.NewWindow(Options{Title: "dialog", Owner: f.w, Renderer: CPURenderer()})
	if err != nil {
		t.Fatal(err)
	}
	f.events()
	if d.BeginFrame() != nil || d.RendererInfo() != (RendererInfo{}) {
		t.Errorf("info %+v", d.RendererInfo())
	}
}
