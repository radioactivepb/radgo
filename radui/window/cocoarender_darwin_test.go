//go:build darwin

package window

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// The tests of windows with a Renderer on macOS: real windows, and a fake
// Renderer that draws on a gfx.Surface and shows that in an IOSurface. What
// every system does alike is tested over Wayland (wlrender_linux_test.go).
// Here it is checked that macOS is wired to it. What a window shows is read
// from its layer.
//
//	RADUI_E2E=1 go test -v -run CocoaRender ./radui/window

var (
	cocoaFrameColor = gfx.RGB(20, 120, 40)
	cocoaEdgeColor  = gfx.RGB(200, 90, 10) // the bottom right corner of a frame
	cocoaCPUColor   = gfx.RGB(30, 40, 180)
)

// cocoaFakeRenderer is a window.Renderer. Its display and windows check how
// they are used.
type cocoaFakeRenderer struct {
	inside render.Renderer
	t      *testing.T

	// What the display and its windows do from now on.
	opening                            bool // the card is still being opened
	newErr, readyErr, beginErr, endErr error
	lost                               error // Err
	notReady                           atomic.Bool
	refused                            chan struct{} // Ready has said no
	displays                           []*cocoaFakeDisplay
}

func newCocoaFakeRenderer(t *testing.T) *cocoaFakeRenderer {
	r := &cocoaFakeRenderer{t: t, refused: make(chan struct{}, 1)}
	r.inside.Cocoa = func(wake func()) render.Display {
		d := &cocoaFakeDisplay{r: r, wake: wake}
		r.displays = append(r.displays, d)
		return d
	}
	return r
}

func (r *cocoaFakeRenderer) WindowRenderer() *render.Renderer { return &r.inside }

func (r *cocoaFakeRenderer) made() int {
	n := 0
	for _, d := range r.displays {
		n += len(d.windows)
	}
	return n
}

// wakeWhenRefused has the Renderer get ready and say so from another
// goroutine, once Ready has said no from here on. The function it returns
// ends that goroutine.
func (r *cocoaFakeRenderer) wakeWhenRefused() (stop func()) {
	select {
	case <-r.refused: // from before
	default:
	}
	wake := r.displays[0].wake
	done, gone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		select {
		case <-r.refused:
		case <-done:
			return
		}
		// Nothing counts on this pause. It lets whoever spins instead of
		// waiting be seen to.
		select {
		case <-time.After(30 * time.Millisecond):
		case <-done:
			return
		}
		r.notReady.Store(false)
		wake()
	}()
	return func() {
		close(done)
		<-gone
	}
}

type cocoaFakeDisplay struct {
	r       *cocoaFakeRenderer
	wake    func()
	windows []*cocoaFakeWindow
	closes  int
}

func (d *cocoaFakeDisplay) Card() render.Card {
	if d.r.opening {
		return render.Card{}
	}
	return render.Card{Name: "fake card"}
}

func (d *cocoaFakeDisplay) Close() {
	if d.closes++; d.closes > 1 {
		d.r.t.Error("the display was closed twice")
	}
	for _, w := range d.windows {
		if w.closes == 0 {
			d.r.t.Error("the display was closed before its window")
		}
	}
}

func (d *cocoaFakeDisplay) NewWindow(l render.Layer, o render.WindowOptions) (render.Window, error) {
	if d.closes > 0 {
		d.r.t.Error("NewWindow on a closed display")
	}
	if d.r.newErr != nil {
		return nil, d.r.newErr
	}
	if d.r.opening {
		return nil, nil
	}
	w := &cocoaFakeWindow{d: d, layer: l, options: o}
	d.windows = append(d.windows, w)
	return w, nil
}

type cocoaFakeEnd struct {
	size   image.Point
	damage []image.Rectangle // nil stays nil
}

type cocoaFakeWindow struct {
	d       *cocoaFakeDisplay
	layer   render.Layer
	options render.WindowOptions
	shown   *darwin.Surface // of the last frame, until Close

	canvas  *cocoaFakeCanvas
	size    image.Point // of the last Begin
	readyAt image.Point // the size Ready last said true for
	open    bool        // a frame
	failed  bool        // after an error only Close may be called

	refusals, begins, drops, closes int
	ends                            []cocoaFakeEnd
}

func (w *cocoaFakeWindow) use(what string) {
	if w.closes > 0 || w.failed {
		w.d.r.t.Errorf("%s after Close or an error", what)
	}
}

func (w *cocoaFakeWindow) fail(err error) error {
	w.failed = w.failed || err != nil
	return err
}

func (w *cocoaFakeWindow) Err() error {
	w.use("Err")
	return w.fail(w.d.r.lost)
}

func (w *cocoaFakeWindow) Ready(size image.Point) (bool, error) {
	w.use("Ready")
	if w.open {
		w.d.r.t.Error("Ready inside a frame")
	}
	if err := w.fail(w.d.r.readyErr); err != nil {
		return false, err
	}
	if w.d.r.notReady.Load() {
		w.refusals++
		select {
		case w.d.r.refused <- struct{}{}:
		default:
		}
		return false, nil
	}
	w.readyAt = size
	return true, nil
}

func (w *cocoaFakeWindow) Begin(size image.Point, content image.Rectangle) (render.Canvas, error) {
	w.use("Begin")
	if w.open {
		w.d.r.t.Error("Begin inside a frame")
	}
	if size != w.readyAt {
		w.d.r.t.Errorf("Begin(%v) after Ready for %v", size, w.readyAt)
	}
	if content != (image.Rectangle{Max: size}) {
		w.d.r.t.Errorf("Begin: content %v in a picture of %v", content, size)
	}
	if err := w.fail(w.d.r.beginErr); err != nil {
		return nil, err
	}
	if w.canvas == nil || w.size != size {
		w.canvas = &cocoaFakeCanvas{gfx.NewSurface(size.X, size.Y)}
	}
	w.canvas.ResetState()
	w.begins++
	w.size, w.open = size, true
	return w.canvas, nil
}

func (w *cocoaFakeWindow) End(damage []image.Rectangle, border *gfx.Surface) error {
	w.use("End")
	if !w.open {
		w.d.r.t.Error("End outside of a frame")
	}
	w.open = false
	if border != nil {
		w.d.r.t.Error("a border on macOS")
	}
	if err := w.fail(w.d.r.endErr); err != nil {
		return err
	}
	e := cocoaFakeEnd{size: w.size}
	if damage != nil {
		e.damage = append([]image.Rectangle{}, damage...)
	}
	w.ends = append(w.ends, e)
	s, err := darwin.NewSurface(w.size.X, w.size.Y)
	if err != nil {
		w.d.r.t.Error(err)
		return nil
	}
	pix, err := s.Lock()
	if err != nil {
		w.d.r.t.Error(err)
		s.Release()
		return nil
	}
	gfx.NewSurfaceFrom(pix, s.W, s.H, s.Stride).CopyFrom(w.canvas.Surface, 0, 0, s.W, s.H, 0, 0)
	s.Unlock()
	w.layer.Show(s.Ref)
	w.release() // the layer keeps what it shows
	w.shown = s
	return nil
}

func (w *cocoaFakeWindow) release() {
	if w.shown != nil {
		w.shown.Release()
		w.shown = nil
	}
}

func (w *cocoaFakeWindow) Drop() {
	w.use("Drop")
	if !w.open {
		w.d.r.t.Error("Drop outside of a frame")
	}
	w.open = false
	w.drops++
}

func (w *cocoaFakeWindow) Close() {
	if w.closes++; w.closes > 1 {
		w.d.r.t.Error("closed twice")
	}
	w.open = false
	w.release()
}

type cocoaFakeCanvas struct{ *gfx.Surface }

func (c *cocoaFakeCanvas) Kept() bool    { return false }
func (c *cocoaFakeCanvas) LCDText() bool { return true }
func (c *cocoaFakeCanvas) CopyArea(r image.Rectangle, to image.Point) {
	c.CopyFrom(c.Surface, r.Min.X, r.Min.Y, r.Dx(), r.Dy(), to.X, to.Y)
}

// cocoaRenderFixture is an app with one window that has a fake Renderer.
type cocoaRenderFixture struct {
	t  *testing.T
	a  *App
	w  *Window
	cw *cocoaWindow
	r  *cocoaFakeRenderer
}

// cocoaRenderAbort is the panic that ends a test's body: t.Fatal can't be
// used on the main thread.
type cocoaRenderAbort struct{}

// cocoaRenderOnMain runs body on the main thread with a fixture, and closes
// the app after it.
func cocoaRenderOnMain(t *testing.T, body func(f *cocoaRenderFixture)) {
	t.Helper()
	needE2E(t)
	onMain(func() {
		if err := darwin.Load(); err != nil {
			t.Error(err)
			return
		}
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		defer func() {
			if v := recover(); v != nil {
				if _, ok := v.(cocoaRenderAbort); !ok {
					panic(v)
				}
			}
		}()
		a := NewApp()
		if err := a.Err(); err != nil {
			t.Error(err)
			return
		}
		r := newCocoaFakeRenderer(t)
		defer func() {
			if err := a.Err(); err != nil {
				t.Error(err)
			}
			a.Close()
			for _, d := range r.displays {
				if d.closes != 1 {
					t.Errorf("after App.Close the display was closed %d times", d.closes)
				}
				for _, w := range d.windows {
					if w.closes != 1 {
						t.Errorf("after App.Close a render window was closed %d times", w.closes)
					}
				}
			}
		}()
		f := &cocoaRenderFixture{t: t, a: a, r: r}
		f.w = f.open(Options{Title: "render", Width: 200, Height: 150, Renderer: r})
		f.cw = f.w.be.(*cocoaWindow)
		f.settle()
		body(f)
	})
}

// fatalf is t.Fatalf for the main thread.
func (f *cocoaRenderFixture) fatalf(format string, args ...any) {
	f.t.Helper()
	f.t.Errorf(format, args...)
	panic(cocoaRenderAbort{})
}

func (f *cocoaRenderFixture) open(o Options) *Window {
	f.t.Helper()
	w, err := f.a.NewWindow(o)
	if err != nil {
		f.fatalf("NewWindow: %v", err)
	}
	return w
}

func (f *cocoaRenderFixture) popup(parent *Window, o PopupOptions) *Window {
	f.t.Helper()
	p, err := parent.NewPopup(o)
	if err != nil {
		f.fatalf("NewPopup: %v", err)
	}
	f.events()
	return p
}

// window returns the last render window made.
func (f *cocoaRenderFixture) window() *cocoaFakeWindow {
	f.t.Helper()
	if len(f.r.displays) == 0 {
		f.fatalf("no display was opened")
	}
	ws := f.r.displays[len(f.r.displays)-1].windows
	if len(ws) == 0 {
		f.fatalf("no render window was made")
	}
	return ws[len(ws)-1]
}

// events handles what is there and returns the app's events.
func (f *cocoaRenderFixture) events() []Event {
	var evs []Event
	for e := range f.a.PollTimeout(0) {
		evs = append(evs, e)
	}
	return evs
}

// settleOn handles events until w waits for nothing.
func (f *cocoaRenderFixture) settleOn(w *Window) {
	f.t.Helper()
	f.events()
	for until := time.Now().Add(5 * time.Second); w.FramePending(); {
		left := time.Until(until)
		if left <= 0 {
			f.fatalf("the window stays pending")
		}
		for range f.a.PollTimeout(left) {
		}
	}
}

func (f *cocoaRenderFixture) settle() {
	f.t.Helper()
	f.settleOn(f.w)
}

func cocoaResized(evs []Event, w *Window) bool {
	return slices.ContainsFunc(evs, func(e Event) bool { r, ok := e.(ResizeEvent); return ok && r.Window == w })
}

// draw fills a frame, with a corner of another colour.
func (f *cocoaRenderFixture) draw(c gfx.Canvas, fill gfx.Color) {
	w, h := c.Size()
	c.Clear(fill)
	c.FillRect(gfx.Rect{X: float64(w - 10), Y: float64(h - 10), W: 10, H: 10}, cocoaEdgeColor)
}

func (f *cocoaRenderFixture) begin() FrameCanvas {
	f.t.Helper()
	c := f.w.BeginFrame()
	if c == nil {
		f.fatalf("BeginFrame = nil; %+v", f.w.RendererInfo())
	}
	return c
}

func (f *cocoaRenderFixture) presentOn(w *Window, damage ...gfx.Rect) {
	f.t.Helper()
	var err error
	if damage == nil {
		err = w.Present()
	} else {
		err = w.PresentDamage(damage...)
	}
	if err != nil {
		f.fatalf("Present: %v", err)
	}
}

func (f *cocoaRenderFixture) present(damage ...gfx.Rect) {
	f.t.Helper()
	f.presentOn(f.w, damage...)
}

// frame draws a frame on the Renderer.
func (f *cocoaRenderFixture) frame() {
	f.t.Helper()
	f.draw(f.begin(), cocoaFrameColor)
	f.present()
	f.settle()
}

// cpu draws a frame on the framebuffer and returns that.
func (f *cocoaRenderFixture) cpu() *gfx.Surface {
	f.t.Helper()
	fb := f.w.Framebuffer()
	f.draw(fb, cocoaCPUColor)
	f.present()
	f.settle()
	return fb
}

func (f *cocoaRenderFixture) info(gpu bool, err string) {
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

// contents returns the IOSurfaceRef that w's layer holds.
func (f *cocoaRenderFixture) contents(w *Window) uintptr {
	return uintptr(w.be.(*cocoaWindow).layer.Send("contents"))
}

// pixel checks what the window w shows at x, y, from the top left.
func (f *cocoaRenderFixture) pixel(w *Window, x, y int, want gfx.Color) {
	f.t.Helper()
	ref := f.contents(w)
	if ref == 0 {
		f.t.Error("the layer has no contents")
		return
	}
	get := func(name string) int { return int(ffi.Call(darwin.Func(name), ref)) }
	s := &darwin.Surface{Ref: ref, W: get("IOSurfaceGetWidth"), H: get("IOSurfaceGetHeight"), Stride: get("IOSurfaceGetBytesPerRow")}
	pix, err := s.Lock()
	if err != nil {
		f.t.Error(err)
		return
	}
	got := gfx.NewSurfaceFrom(pix, s.W, s.H, s.Stride).At(x, y)
	s.Unlock()
	if got != (color.RGBA{want.R, want.G, want.B, want.A}) {
		f.t.Errorf("pixel (%d,%d) of %dx%d is %v, want %v", x, y, s.W, s.H, got, want)
	}
}

// setSize gives the window another size, which it has at once.
func (f *cocoaRenderFixture) setSize(w, h int) {
	f.t.Helper()
	old := f.fbSize()
	if err := f.w.SetSize(w, h); err != nil {
		f.fatalf("SetSize: %v", err)
	}
	if f.fbSize() == old {
		f.fatalf("the window kept its size %v", old)
	}
}

func (f *cocoaRenderFixture) fbSize() image.Point {
	w, h := f.w.FramebufferSize()
	return image.Pt(w, h)
}

// Until the card is open the CPU draws. After that the Renderer does, and a
// later frame of the CPU is shown again.
func TestCocoaRenderOpeningThenRenderer(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.r.opening = true
		for range 3 {
			if f.w.BeginFrame() != nil {
				f.fatalf("a canvas while the card is opening")
			}
			if i := f.w.RendererInfo(); i != (RendererInfo{}) {
				t.Errorf("RendererInfo while opening = %+v", i)
			}
			f.cpu()
		}
		if f.r.made() != 0 {
			f.fatalf("a render window while opening")
		}
		f.pixel(f.w, 5, 5, cocoaCPUColor)
		held := f.cpu()
		if held.W == 0 || len(f.cw.surfaces) == 0 {
			f.fatalf("no framebuffer: %d wide, %d surfaces", held.W, len(f.cw.surfaces))
		}

		f.r.opening = false
		f.r.displays[0].wake()
		f.events()
		c := f.begin()
		if got := image.Pt(c.Size()); got != f.fbSize() {
			t.Errorf("canvas %v, framebuffer %v", got, f.fbSize())
		}
		// Not the window's scale, so that the frame must set that.
		f.cw.layer.Send("setContentsScale:", 7.0)
		f.draw(c, cocoaFrameColor)
		f.present()
		if f.w.NeedsFrame() {
			t.Error("NeedsFrame after Present")
		}
		if !f.cw.pace.waiting || !f.w.FramePending() {
			t.Error("the next frame doesn't wait for its time")
		}
		rw := f.window()
		if rw.options != (render.WindowOptions{}) {
			t.Errorf("window options %+v", rw.options)
		}
		if rw.shown == nil || f.contents(f.w) != rw.shown.Ref {
			t.Error("the layer doesn't show the Renderer's surface")
		}
		if s := f.cw.layer.SendFloat("contentsScale"); s != f.w.Scale() {
			t.Errorf("contentsScale %v, want %v", s, f.w.Scale())
		}
		f.pixel(f.w, 5, 5, cocoaFrameColor)
		if i := f.w.RendererInfo(); i != (RendererInfo{GPU: true, Card: "fake card"}) {
			t.Errorf("RendererInfo = %+v", i)
		}
		if age, p := f.w.FramebufferAge(), f.w.PreviousFrame(); age != 0 || p != nil {
			t.Errorf("on the Renderer: FramebufferAge %d, PreviousFrame %v", age, p != nil)
		}
		// The CPU renderer's picture is freed, and whoever holds it draws
		// nothing.
		if len(f.cw.surfaces) != 0 || f.cw.shown != nil || held.W != 0 {
			t.Errorf("the framebuffer is kept: %d surfaces, shown %v, %d wide", len(f.cw.surfaces), f.cw.shown != nil, held.W)
		}
		f.settle()

		// The damage gets to the Renderer in device pixels.
		f.begin()
		f.present(gfx.Rect{X: 1, Y: 2, W: 3, H: 4})
		s := f.w.Scale()
		want := []image.Rectangle{image.Rect(int(s), int(2*s), int(math.Ceil(4*s)), int(math.Ceil(6*s)))}
		if e := rw.ends[len(rw.ends)-1]; !slices.Equal(e.damage, want) || rw.ends[0].damage != nil {
			t.Errorf("damage %v and %v, want %v and nil", e.damage, rw.ends[0].damage, want)
		}
		f.settle()

		fb := f.w.Framebuffer()
		if age := f.w.FramebufferAge(); age != 0 {
			t.Errorf("FramebufferAge = %d after frames of the Renderer", age)
		}
		if rw.closes != 1 {
			t.Errorf("Framebuffer closed the render window %d times", rw.closes)
		}
		fb.Clear(cocoaCPUColor)
		f.present(gfx.Rect{W: 1, H: 1})
		f.pixel(f.w, 100, 100, cocoaCPUColor) // far from the damage
		// This app drew a frame without asking for a canvas.
		f.info(false, ErrNoBeginFrame.Error())
	})
}

// A framebuffer that was asked for and not presented is given up when a
// frame of the Renderer begins, and earlier frames of the CPU count no more.
func TestCocoaRenderBeginAfterFramebuffer(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		for range 3 {
			f.cpu()
		}
		held := f.w.Framebuffer()
		if f.cw.cur == nil || held.W == 0 {
			f.fatalf("no framebuffer")
		}
		f.begin()
		if f.cw.cur != nil || f.cw.curView != nil {
			t.Error("the framebuffer is still asked for")
		}
		if held.W != 0 || held.Pix != nil {
			t.Errorf("the held Surface is %d wide", held.W)
		}
		if n := len(f.cw.frames); n != 0 {
			t.Errorf("%d buffers still count as earlier frames", n)
		}
		f.w.Framebuffer()
		if age := f.w.FramebufferAge(); age != 0 {
			t.Errorf("FramebufferAge = %d", age)
		}
	})
}

// FramePending is true while the Renderer has no picture free, and Poll
// returns when the Renderer wakes the app.
func TestCocoaRenderFramePending(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		rw := f.window()
		f.r.notReady.Store(true)
		if !f.w.FramePending() {
			f.fatalf("not pending without a picture")
		}
		for range f.a.PollTimeout(50 * time.Millisecond) {
		}
		if !f.w.FramePending() {
			f.fatalf("not pending without a picture")
		}
		defer f.r.wakeWhenRefused()()
		if !f.w.FramePending() { // the Ready that says no
			f.fatalf("not pending without a picture")
		}
		start := time.Now()
		for {
			for range f.a.PollTimeout(5 * time.Second) {
			}
			if !f.w.FramePending() || time.Since(start) > 4*time.Second {
				break
			}
		}
		if d := time.Since(start); d > 4*time.Second || f.w.FramePending() {
			t.Errorf("Poll took %v to wake, pending %v", d, f.w.FramePending())
		}
		if rw.begins != 1 {
			t.Errorf("%d Begins", rw.begins)
		}
		f.info(true, "")
	})
}

// A frame is wanted once it is time for it and there is a picture for it.
func TestCocoaRenderPaceAndPicture(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		f.r.notReady.Store(true)
		if !f.w.FramePending() {
			f.fatalf("not pending without a picture")
		}
		// The picture comes before its time.
		f.pace(time.Hour)
		f.r.notReady.Store(false)
		f.w.frameReady = false
		f.cw.pollRender()
		if f.w.frameReady || !f.w.FramePending() {
			t.Error("a frame is wanted before its time")
		}
		// And after it.
		f.cw.pace.waiting = false
		f.r.notReady.Store(true)
		if !f.w.FramePending() {
			f.fatalf("not pending without a picture")
		}
		f.w.frameReady = false
		f.cw.pollRender()
		if f.w.frameReady {
			t.Error("a frame is wanted without a picture")
		}
		f.r.notReady.Store(false)
		f.cw.pollRender()
		if !f.w.frameReady {
			t.Error("no frame is wanted when the picture is there")
		}
		// Only for whoever waited.
		f.w.frameReady = false
		f.cw.pollRender()
		if f.w.frameReady {
			t.Error("a frame is wanted again and again")
		}
	})
}

// When it is time for the next frame but the card is still busy, the window
// goes on waiting without the app having asked: a resize must not go on.
func TestCocoaRenderPaceEnds(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		f.r.notReady.Store(true)
		f.pace(0)
		f.w.frameReady = false
		f.cw.b.pollState()
		if f.cw.pace.waiting || !f.cw.waitsForFrame() || f.w.frameReady {
			t.Errorf("pace %v, waits %v, ready %v; want only waits", f.cw.pace.waiting, f.cw.waitsForFrame(), f.w.frameReady)
		}
		f.r.notReady.Store(false)
		f.cw.b.pollState()
		if f.cw.waitsForFrame() || !f.w.frameReady {
			t.Errorf("waits %v, ready %v; want only ready", f.cw.waitsForFrame(), f.w.frameReady)
		}
		// A frame that was begun before its time doesn't make it wait.
		f.begin()
		f.pace(0)
		f.w.frameReady = false
		f.cw.b.pollState()
		if f.cw.waitsForFrame() || !f.w.frameReady {
			t.Errorf("with a frame begun: waits %v, ready %v", f.cw.waitsForFrame(), f.w.frameReady)
		}
		f.present()
	})
}

// pace has the window wait for its next frame for as long as left, whatever
// the screen does.
func (f *cocoaRenderFixture) pace(left time.Duration) {
	f.cw.clock.close()
	p := &f.cw.pace
	p.waiting, p.tick, p.shown = true, 0, refreshTime()-p.interval+left
}

// BeginFrame waits for a wake when the app didn't ask FramePending.
func TestCocoaRenderBeginWaits(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		rw := f.window()
		n := rw.refusals
		f.r.notReady.Store(true)
		defer f.r.wakeWhenRefused()()
		start := time.Now()
		f.draw(f.begin(), cocoaFrameColor)
		if d := time.Since(start); d >= renderWait {
			t.Errorf("BeginFrame took %v: the wake didn't end the wait", d)
		}
		// One wake from before may still be there, but it must not spin.
		if d := rw.refusals - n; d < 1 || d > 2 {
			t.Errorf("Ready said no %d times", d)
		}
		f.present()
		f.info(true, "")
	})
}

// Without a picture for renderWait BeginFrame gives up, and the CPU draws.
func TestCocoaRenderBeginGivesUp(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		rw := f.window()
		f.r.notReady.Store(true)
		start := time.Now()
		if f.w.BeginFrame() != nil {
			f.fatalf("a canvas without a picture")
		}
		if d := time.Since(start); d < renderWait || d > renderWait+2*time.Second {
			t.Errorf("BeginFrame gave up after %v", d)
		}
		if rw.closes != 1 {
			t.Errorf("the render window was closed %d times", rw.closes)
		}
		f.info(false, "window: the screen gives no picture back")
		if !cocoaResized(f.events(), f.w) || !f.w.NeedsFrame() {
			t.Error("no new frame is asked for")
		}
		f.cpu()
		f.pixel(f.w, 5, 5, cocoaCPUColor)
	})
}

// Begin gets the new size, and a frame of the old one is dropped.
func TestCocoaRenderResize(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		rw := f.window()

		// The new size gets to Ready and Begin.
		f.setSize(260, 190)
		f.settle()
		f.frame()
		if z := f.fbSize(); rw.readyAt != z || rw.size != z || rw.ends[len(rw.ends)-1].size != z {
			t.Errorf("Ready %v, Begin %v, want %v", rw.readyAt, rw.size, z)
		}

		// A resize between Begin and Present drops the frame.
		f.begin()
		f.setSize(220, 160)
		f.events()
		ends, drops := len(rw.ends), rw.drops
		f.present()
		if rw.drops != drops+1 || len(rw.ends) != ends {
			t.Errorf("%d drops and %d ends for a frame of the old size", rw.drops-drops, len(rw.ends)-ends)
		}
		if !f.w.NeedsFrame() {
			t.Error("NeedsFrame false after a dropped frame")
		}
		if !cocoaResized(f.events(), f.w) {
			t.Error("no ResizeEvent after a dropped frame")
		}
		if f.w.FramePending() {
			t.Error("pending after a dropped frame")
		}
		f.frame()
		if z := f.fbSize(); rw.size != z {
			t.Errorf("Begin %v after the drop, want %v", rw.size, z)
		}

		// BeginFrame again after a resize drops the old frame itself.
		old := f.begin()
		f.setSize(240, 170)
		drops = rw.drops
		c := f.begin()
		if c == old || image.Pt(c.Size()) != f.fbSize() || rw.drops != drops+1 {
			t.Errorf("canvas %v, want %v, %d drops", image.Pt(c.Size()), f.fbSize(), rw.drops-drops)
		}
		if f.begin() != c {
			t.Error("BeginFrame twice gave another canvas")
		}
		f.present()
	})
}

// An error of the Renderer: the CPU draws, and the Renderer is tried again
// after a pause.
func TestCocoaRenderError(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		old := f.window()
		f.r.endErr = errors.New("boom")
		f.draw(f.begin(), cocoaFrameColor)
		f.present()
		f.info(false, "boom")
		if old.closes != 1 {
			t.Errorf("closed %d times", old.closes)
		}
		if !cocoaResized(f.events(), f.w) || !f.w.NeedsFrame() {
			t.Error("no new frame is asked for")
		}
		f.r.endErr = nil
		made := f.r.made()
		if f.w.BeginFrame() != nil || f.r.made() != made {
			f.fatalf("tried again at once")
		}
		f.cpu()
		f.pixel(f.w, 5, 5, cocoaCPUColor)
		f.cw.gpu.after = time.Time{} // as if the pause had passed
		f.frame()
		f.info(true, "")
		f.pixel(f.w, 5, 5, cocoaFrameColor)
	})
}

// A window at rest is drawn again when the card is lost, by the CPU: its last
// frame may be lost too.
func TestCocoaRenderLostAtRest(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		f.events()
		f.r.lost = errors.New("crashed")
		f.r.displays[0].wake()
		if !cocoaResized(f.events(), f.w) {
			t.Error("no new frame is asked for")
		}
		f.info(false, "crashed")
		if n := f.window().closes; n != 1 {
			t.Errorf("the Renderer's window was closed %d times", n)
		}
		f.cpu()
	})
}

// A busy card is no failure, after too many failures the pauses are long, and
// one that is for good ends the tries.
func TestCocoaRenderGivesUp(t *testing.T) {
	// try has BeginFrame fail with err, after any pause, and reports
	// whether the Renderer was asked for a window.
	try := func(f *cocoaRenderFixture, err error) bool {
		f.t.Helper()
		f.r.beginErr = err
		f.cw.gpu.after = time.Now().Add(-time.Second)
		n := f.r.made()
		if f.w.BeginFrame() != nil {
			f.fatalf("a canvas")
		}
		f.cpu()
		return f.r.made() != n
	}
	t.Run("too many", func(t *testing.T) {
		cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
			busy := fmt.Errorf("%w now", render.ErrBusy)
			for i := range renderFails + 3 {
				if !try(f, busy) {
					f.fatalf("given up after %d times busy", i)
				}
			}
			boom := errors.New("boom")
			for i := range renderFails + 1 {
				if !try(f, boom) {
					f.fatalf("given up after %d failures", i)
				}
			}
			if left := time.Until(f.cw.gpu.after); left > renderRest || left < renderRest-time.Minute {
				t.Errorf("a pause of %v", left)
			}
			if !try(f, boom) {
				t.Error("not tried again after the pause")
			}
			f.info(false, "boom")
		})
	})
	t.Run("unsupported", func(t *testing.T) {
		cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
			err := fmt.Errorf("%w: no layout", render.ErrUnsupported)
			if !try(f, err) || try(f, err) {
				t.Error("not tried once and no more")
			}
			f.info(false, err.Error())
		})
	})
	t.Run("no render window", func(t *testing.T) {
		cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
			f.r.newErr = errors.New("no window")
			if f.w.BeginFrame() != nil {
				f.fatalf("a canvas")
			}
			f.info(false, "no window")
		})
	})
	t.Run("no way in for macOS", func(t *testing.T) {
		cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
			w := f.open(Options{Width: 100, Height: 80, Renderer: &cocoaFakeRenderer{t: t}})
			f.events()
			if w.BeginFrame() != nil {
				f.fatalf("a canvas")
			}
			if i := w.RendererInfo(); i.GPU || !errors.Is(i.Err, errRendererSystem) || !errors.Is(i.Err, render.ErrUnsupported) {
				t.Errorf("RendererInfo = %+v", i)
			}
			w.Close()
		})
	})
}

// A popup is drawn by the Renderer, and may be see-through.
func TestCocoaRenderPopup(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		main := f.window()
		o := PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10, W: 20, H: 10}, Width: 80, Height: 40, Margin: 6}
		p := f.popup(f.w, o)
		c := p.BeginFrame()
		if c == nil {
			f.fatalf("no canvas for the popup; %+v", p.RendererInfo())
		}
		rw := f.window()
		if rw == main || !rw.options.Translucent || rw.options.Decorated {
			f.fatalf("popup options %+v", rw.options)
		}
		f.draw(c, cocoaFrameColor)
		f.presentOn(p)
		fw, fh := p.FramebufferSize()
		if len(rw.ends) != 1 || rw.ends[0].size != image.Pt(fw, fh) {
			f.fatalf("popup frames %v, want one of %dx%d", rw.ends, fw, fh)
		}
		if f.contents(p) != rw.shown.Ref {
			t.Error("the popup's layer doesn't show the Renderer's surface")
		}
		f.pixel(p, 5, 5, cocoaFrameColor)
		if !p.RendererInfo().GPU {
			t.Error("popup not drawn by the Renderer")
		}
		f.settleOn(p)
		p.Close()
		if rw.closes != 1 {
			t.Errorf("the popup's render window was closed %d times", rw.closes)
		}
		if len(f.r.displays) != 1 || f.r.displays[0].closes != 0 {
			f.fatalf("%d displays, the first closed %d times", len(f.r.displays), f.r.displays[0].closes)
		}
		f.frame()
		f.info(true, "")

		// Closing the parent closes the popups' render windows too.
		p2 := f.popup(f.w, o)
		if p2.BeginFrame() == nil {
			f.fatalf("no canvas")
		}
		rw2 := f.window()
		f.w.Close()
		if rw2.closes != 1 || main.closes != 1 || f.r.displays[0].closes != 1 {
			t.Errorf("closed %d and %d times, the display %d times", rw2.closes, main.closes, f.r.displays[0].closes)
		}
		if rw2.drops != 0 || len(rw2.ends) != 0 {
			t.Error("the open frame of a closed popup was used")
		}
	})
}

// What went wrong with a popup is noted at the top-level window: the next
// one isn't tried at once, and the window keeps its Renderer.
func TestCocoaRenderPopupTrouble(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		o := PopupOptions{Anchor: gfx.Rect{W: 5, H: 5}, Width: 20, Height: 20}
		// The one that fails is a popup of a popup.
		p1 := f.popup(f.w, o)
		p2 := f.popup(p1, o)
		f.r.beginErr = render.ErrUnsupported
		if p2.BeginFrame() != nil || p2.RendererInfo().Err == nil {
			f.fatalf("popup: %+v", p2.RendererInfo())
		}
		f.r.beginErr = nil
		made := f.r.made()
		p2.Close()
		p1.Close()
		p := f.popup(f.w, o)
		if p.BeginFrame() != nil || f.r.made() != made {
			t.Errorf("tried again: %d windows after %d", f.r.made(), made)
		}
		if p.RendererInfo().Err == nil {
			t.Errorf("RendererInfo = %+v", p.RendererInfo())
		}
		p.Close()
		f.frame()
		f.info(true, "")
	})
}

// Framebuffer after BeginFrame gives up the frame: the CPU draws this one.
func TestCocoaRenderFramebufferAfterBegin(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		rw := f.window()
		f.draw(f.begin(), cocoaFrameColor)
		fb := f.w.Framebuffer()
		if rw.closes != 1 || len(rw.ends) != 1 {
			f.fatalf("closed %d times, %d ends", rw.closes, len(rw.ends))
		}
		if age := f.w.FramebufferAge(); age != 0 {
			t.Errorf("FramebufferAge = %d", age)
		}
		f.draw(fb, cocoaCPUColor)
		f.present()
		f.pixel(f.w, 5, 5, cocoaCPUColor)
		f.info(false, "")
		// And back, without a pause.
		f.settle()
		f.frame()
		f.info(true, "")
		f.pixel(f.w, 5, 5, cocoaFrameColor)
		if f.r.made() != 2 {
			t.Errorf("%d render windows", f.r.made())
		}
	})
}

// Closing a window with a frame open drops the frame with the render window.
func TestCocoaRenderCloseWithFrame(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		rw := f.window()
		f.begin()
		f.w.Close()
		if rw.closes != 1 || len(rw.ends) != 1 {
			t.Errorf("closed %d times, %d ends", rw.closes, len(rw.ends))
		}
		if n := f.r.displays[0].closes; n != 1 {
			t.Errorf("the display was closed %d times", n)
		}
		if err := f.w.Present(); err != nil {
			t.Error(err)
		}
		if f.w.BeginFrame() != nil || f.w.FramePending() {
			t.Error("a closed window has frames")
		}
		if i := f.w.RendererInfo(); i != (RendererInfo{}) {
			t.Errorf("RendererInfo of a closed window = %+v", i)
		}
	})
}

// A window that becomes translucent gets a render window made for that, and
// keeps it when it is opaque again.
func TestCocoaRenderTranslucent(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.frame()
		first := f.window()
		if first.options.Translucent {
			f.fatalf("options %+v of an opaque window", first.options)
		}
		f.w.SetTranslucent(true)
		f.frame()
		second := f.window()
		if f.r.made() != 2 || first.closes != 1 || !second.options.Translucent {
			f.fatalf("%d render windows, the first closed %d times, options %+v", f.r.made(), first.closes, second.options)
		}
		if len(second.ends) != 1 || f.contents(f.w) != second.shown.Ref {
			t.Error("the layer doesn't show the new render window's surface")
		}
		f.frame()
		f.w.SetTranslucent(false)
		f.frame()
		if f.r.made() != 2 || second.closes != 0 || len(second.ends) != 3 {
			t.Errorf("%d render windows, the second closed %d times, %d ends", f.r.made(), second.closes, len(second.ends))
		}
		if len(f.r.displays) != 1 || f.r.displays[0].closes != 0 {
			t.Errorf("%d displays, the first closed %d times", len(f.r.displays), f.r.displays[0].closes)
		}
		f.info(true, "")
	})
}

// A resize by the border holds the drags back while the Renderer has no
// picture, as it does while the next frame isn't due. No window is opened.
func TestCocoaRenderEventMask(t *testing.T) {
	b := &cocoaBackend{}
	cw := &cocoaWindow{b: b}
	b.sizing.win = cw
	free := b.eventMask()
	cw.pace.waiting = true
	paced := b.eventMask()
	cw.pace.waiting, cw.gpu.waiting = false, true
	waiting := b.eventMask()
	if free&(1<<evLeftDragged) == 0 || paced&(1<<evLeftDragged) != 0 {
		t.Fatalf("drags: %#x while free, %#x while paced", free, paced)
	}
	if waiting != paced {
		t.Errorf("eventMask %#x while waiting for a picture, want %#x", waiting, paced)
	}
}

// The layer wants to show more than white while its Renderer says so, and does
// so again when blur gives the window another layer.
func TestCocoaRenderBright(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		f.begin()
		f.present()
		l := f.window().layer
		now, most := l.Headroom()
		t.Logf("the screen has %v times the light of white now, %v at most", now, most)
		can := func(name string) bool {
			return f.cw.layer.SendBool("respondsToSelector:", darwin.Sel(name))
		}
		wants := func() string {
			s := ""
			if f.cw.layer.SendBool("wantsExtendedDynamicRangeContent") {
				s = "bright"
			}
			if can("preferredDynamicRange") {
				s += " " + f.cw.layer.Send("preferredDynamicRange").GoString()
			}
			if can("toneMapMode") {
				s += " " + f.cw.layer.Send("toneMapMode").GoString()
			}
			return s
		}
		if !can("wantsExtendedDynamicRangeContent") {
			if now != 0 || most != 0 {
				t.Error("a layer that can't show more than white says it can")
			}
			l.SetBright(true) // does nothing
			return
		}
		if now < 1 || most < 1 {
			t.Error("the screen is darker than white")
		}
		before := wants()
		l.SetBright(true)
		on := wants()
		t.Logf("layer: %q, then %q", before, on)
		if !strings.HasPrefix(on, "bright") || on == before || can("toneMapMode") && !strings.HasSuffix(on, "never") {
			t.Errorf("the layer has %q, before %q", on, before)
		}
		// The screen gets brighter step by step, if it can at all.
		start := time.Now()
		for most > 1.2 && now <= 1.2 && time.Since(start) < 10*time.Second {
			f.a.PollTimeout(20 * time.Millisecond)
			now, most = l.Headroom()
		}
		t.Logf("after %v: %v times the light of white, %v at most", time.Since(start).Round(time.Millisecond), now, most)
		if most > 1.2 && now <= 1.2 {
			t.Error("the screen gets no brighter, though the layer wants it")
		}
		f.w.SetTranslucent(true)
		f.w.SetBlur(true)
		f.begin()
		f.present()
		if got := wants(); got != on {
			t.Errorf("with blur the layer has %q", got)
		}
		l = f.window().layer
		l.SetBright(false)
		if got := wants(); got != before {
			t.Errorf("the layer has %q, before %q", got, before)
		}
	})
}
