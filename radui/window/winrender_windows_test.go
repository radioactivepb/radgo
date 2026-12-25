//go:build windows

package window

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// The tests of windows with a Renderer on Windows: real windows, and a fake
// Renderer that draws on a gfx.Surface and puts that on the window with GDI.
// What every system does alike is tested over Wayland
// (wlrender_linux_test.go). Here it is checked that Windows is wired to it,
// and what only Windows has: WM_PAINT, live resize, popups and the UI
// thread.
//
//	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o window.exe ./radui/window
//	window.exe -test.v -test.run Render

var (
	winFrameColor = gfx.RGB(20, 120, 40)
	winEdgeColor  = gfx.RGB(200, 90, 10) // the bottom right corner of a frame
	winCPUColor   = gfx.RGB(30, 40, 180)
	// winLost is what a test puts on a window to see who paints there.
	winLost = gfx.RGB(255, 0, 255)
)

// winFakeRenderer is a window.Renderer. Its display and windows check how
// they are used.
type winFakeRenderer struct {
	inside render.Renderer
	t      *testing.T
	thread uint32 // the App's UI thread

	// What the display and its windows do from now on.
	opening                            bool // the card is still being opened
	newErr, readyErr, beginErr, endErr error
	lost                               error // Err
	repaintErr, finishErr              error
	gone                               bool          // Repaint has no last frame
	missed                             bool          // Windows leaves frames out
	late                               bool          // Late
	hangs                              chan struct{} // what the next window's Gone returns, if not nil
	translucent                        bool          // what new windows are to be
	notReady                           atomic.Bool
	refused                            chan struct{} // Ready has said no
	displays                           []*winFakeDisplay
}

func newWinFakeRenderer(t *testing.T, a *App) *winFakeRenderer {
	r := &winFakeRenderer{t: t, refused: make(chan struct{}, 1)}
	a.be.(winApp).b.ui.call(func() { r.thread = win32.GetCurrentThreadId() })
	r.inside.Windows = func(wake func()) render.Display {
		r.onUI("Windows")
		d := &winFakeDisplay{r: r, wake: wake}
		r.displays = append(r.displays, d)
		return d
	}
	return r
}

func (r *winFakeRenderer) WindowRenderer() *render.Renderer { return &r.inside }

func (r *winFakeRenderer) onUI(what string) {
	if id := win32.GetCurrentThreadId(); id != r.thread {
		r.t.Errorf("%s on thread %d, not on the UI thread %d", what, id, r.thread)
	}
}

// window returns the last render.WindowsWindow made.
func (r *winFakeRenderer) window() *winFakeWindow {
	r.t.Helper()
	if len(r.displays) == 0 {
		r.t.Fatal("no display was opened")
	}
	ws := r.displays[len(r.displays)-1].windows
	if len(ws) == 0 {
		r.t.Fatal("no window was made")
	}
	return ws[len(ws)-1]
}

func (r *winFakeRenderer) made() int {
	n := 0
	for _, d := range r.displays {
		n += len(d.windows)
	}
	return n
}

// wakeWhenRefused has the Renderer get ready and say so from another
// goroutine, but only once Ready has said no from here on. So whoever waits
// for the picture is waiting by then.
func (r *winFakeRenderer) wakeWhenRefused() {
	select {
	case <-r.refused: // from before
	default:
	}
	wake := r.displays[0].wake
	done := make(chan struct{})
	r.t.Cleanup(func() { close(done) })
	go func() {
		select {
		case <-r.refused:
			r.notReady.Store(false)
			wake()
		case <-done:
		}
	}()
}

type winFakeDisplay struct {
	r            *winFakeRenderer
	wake         func()
	windows      []*winFakeWindow
	news, closes int
	cardOff      int // calls of Card off the UI thread
}

// Card counts instead of failing: TestWinRenderCardThread reports it once.
func (d *winFakeDisplay) Card() render.Card {
	if win32.GetCurrentThreadId() != d.r.thread {
		d.cardOff++
	}
	if d.r.opening {
		return render.Card{}
	}
	return render.Card{Name: "fake card"}
}

func (d *winFakeDisplay) Close() {
	d.r.onUI("Display.Close")
	if d.closes++; d.closes > 1 {
		d.r.t.Error("the display was closed twice")
	}
	for _, w := range d.windows {
		if w.closes == 0 {
			d.r.t.Error("the display was closed before its window")
		}
	}
}

func (d *winFakeDisplay) NewWindow(hwnd uintptr, o render.WindowOptions) (render.WindowsWindow, error) {
	d.r.onUI("NewWindow")
	if d.closes > 0 {
		d.r.t.Error("NewWindow on a closed display")
	}
	if o != (render.WindowOptions{Translucent: d.r.translucent}) {
		d.r.t.Errorf("window options %+v", o)
	}
	d.news++
	if d.r.newErr != nil {
		return nil, d.r.newErr
	}
	if d.r.opening {
		return nil, nil
	}
	w := &winFakeWindow{d: d, hwnd: win32.HWND(hwnd), over: d.r.hangs}
	if w.over == nil {
		over := make(chan struct{})
		w.over, w.end = over, func() { close(over) }
	}
	d.windows = append(d.windows, w)
	return w, nil
}

type winFakeEnd struct {
	size   image.Point
	damage []image.Rectangle // nil stays nil
}

type winFakeWindow struct {
	d     *winFakeDisplay
	hwnd  win32.HWND
	shown *gfx.Surface // a copy of the last frame

	canvas  *winFakeCanvas
	size    image.Point // of the last Begin
	readyAt image.Point // the size Ready last said true for
	open    bool        // a frame
	failed  bool        // after an error only Close may be called

	readies, refusals, begins, drops, closes, repaints int
	ends                                               []winFakeEnd
	finishes                                           []time.Duration
	log                                                []string // "end" and "finish", in order

	over <-chan struct{} // what Gone returns
	end  func()          // closes that, unless the driver hangs
}

func (w *winFakeWindow) use(what string) {
	w.d.r.onUI(what)
	if w.closes > 0 || w.failed {
		w.d.r.t.Errorf("%s after Close or an error", what)
	}
}

func (w *winFakeWindow) fail(err error) error {
	w.failed = w.failed || err != nil
	return err
}

func (w *winFakeWindow) Err() error {
	w.use("Err")
	return w.fail(w.d.r.lost)
}

func (w *winFakeWindow) Ready(size image.Point) (bool, error) {
	w.use("Ready")
	if w.open {
		w.d.r.t.Error("Ready inside a frame")
	}
	w.readies++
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

func (w *winFakeWindow) Begin(size image.Point, content image.Rectangle) (render.Canvas, error) {
	w.use("Begin")
	if w.open {
		w.d.r.t.Error("Begin inside a frame")
	}
	if size != w.readyAt {
		w.d.r.t.Errorf("Begin(%v) after Ready for %v", size, w.readyAt)
	}
	if d := content.Max.Sub(size); content.Min != (image.Point{}) || d.X < 0 || d.X > 1 || d.Y < 0 || d.Y > 1 {
		w.d.r.t.Errorf("Begin: content %v in a picture of %v", content, size)
	}
	if err := w.fail(w.d.r.beginErr); err != nil {
		return nil, err
	}
	if w.canvas == nil || w.size != size {
		w.canvas = &winFakeCanvas{gfx.NewSurface(content.Max.X, content.Max.Y)}
	}
	w.canvas.ResetState()
	w.begins++
	w.size, w.open = size, true
	return w.canvas, nil
}

func (w *winFakeWindow) End(damage []image.Rectangle, border *gfx.Surface) error {
	w.use("End")
	if !w.open {
		w.d.r.t.Error("End outside of a frame")
	}
	w.open = false
	if border != nil {
		w.d.r.t.Error("a border on Windows")
	}
	if err := w.fail(w.d.r.endErr); err != nil {
		return err
	}
	e := winFakeEnd{size: w.size}
	if damage != nil {
		e.damage = append([]image.Rectangle{}, damage...)
	}
	w.ends = append(w.ends, e)
	w.log = append(w.log, "end")
	w.shown = gfx.NewSurface(w.size.X, w.size.Y)
	w.shown.CopyFrom(w.canvas.Surface, 0, 0, w.size.X, w.size.Y, 0, 0)
	winBlit(w.d.r.t, w.hwnd, w.shown)
	return nil
}

func (w *winFakeWindow) Drop() {
	w.use("Drop")
	if !w.open {
		w.d.r.t.Error("Drop outside of a frame")
	}
	w.open = false
	w.drops++
}

func (w *winFakeWindow) Close() {
	w.d.r.onUI("Close")
	if w.closes++; w.closes > 1 {
		w.d.r.t.Error("closed twice")
	} else if w.end != nil {
		w.end()
	}
	w.open = false
}

// Repaint and Finish don't set failed: the window doesn't look at their
// errors, and counts on the next frame to have them too.
func (w *winFakeWindow) Repaint() (bool, error) {
	w.use("Repaint")
	w.repaints++
	if err := w.d.r.repaintErr; err != nil {
		return false, err
	}
	if w.d.r.gone || w.shown == nil {
		return false, nil
	}
	winBlit(w.d.r.t, w.hwnd, w.shown)
	w.d.r.missed = false
	return true, nil
}

func (w *winFakeWindow) Missed() bool { return w.d.r.missed }

func (w *winFakeWindow) Late() bool { return w.d.r.late }

func (w *winFakeWindow) Gone() <-chan struct{} {
	return w.over
}

func (w *winFakeWindow) Finish(timeout time.Duration) error {
	w.use("Finish")
	if w.open {
		w.d.r.t.Error("Finish inside a frame")
	}
	w.finishes = append(w.finishes, timeout)
	w.log = append(w.log, "finish")
	return w.d.r.finishErr
}

type winFakeCanvas struct{ *gfx.Surface }

func (c *winFakeCanvas) Kept() bool    { return false }
func (c *winFakeCanvas) LCDText() bool { return true }
func (c *winFakeCanvas) CopyArea(r image.Rectangle, to image.Point) {
	c.CopyFrom(c.Surface, r.Min.X, r.Min.Y, r.Dx(), r.Dy(), to.X, to.Y)
}

// winBlit draws s at the top left of the window with GDI.
func winBlit(t *testing.T, hwnd win32.HWND, s *gfx.Surface) {
	mem, err := win32.CreateCompatibleDC(0)
	if err != nil {
		t.Error(err)
		return
	}
	defer win32.DeleteDC(mem)
	bi := win32.BitmapInfo{Header: win32.BitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(win32.BitmapInfoHeader{})), Width: int32(s.W), Height: -int32(s.H),
		Planes: 1, BitCount: 32, Compression: win32.BI_RGB,
	}}
	dib, bits, err := win32.CreateDIBSection(mem, &bi, win32.DIB_RGB_COLORS)
	if err != nil {
		t.Error(err)
		return
	}
	defer win32.DeleteObject(win32.HGDIOBJ(dib))
	defer win32.SelectObject(mem, win32.SelectObject(mem, win32.HGDIOBJ(dib)))
	for y := range s.H {
		copy(bits[y*s.W*4:][:s.W*4], s.Pix[y*s.Stride:])
	}
	dc := win32.GetDC(hwnd)
	defer win32.ReleaseDC(hwnd, dc)
	if err := win32.BitBlt(dc, 0, 0, int32(s.W), int32(s.H), mem, 0, 0, win32.SRCCOPY); err != nil {
		t.Error(err)
	}
	win32.GdiFlush()
}

func colorRef(c gfx.Color) uint32 { return uint32(c.R) | uint32(c.G)<<8 | uint32(c.B)<<16 }

// winRenderFixture is an app with one window that has a fake Renderer.
type winRenderFixture struct {
	t  *testing.T
	a  *App
	w  *Window
	ww *winWindow
	r  *winFakeRenderer
}

func newWinRenderFixture(t *testing.T) *winRenderFixture {
	t.Helper()
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() {
		if err := a.Err(); err != nil {
			t.Error(err)
		}
		a.Close()
	})
	f := &winRenderFixture{t: t, a: a, r: newWinFakeRenderer(t, a)}
	f.w = f.open(Options{Title: "render", Width: 200, Height: 150, Renderer: f.r})
	f.ww = f.w.be.(winWin).ww
	f.settle()
	return f
}

func (f *winRenderFixture) open(o Options) *Window {
	f.t.Helper()
	w, err := f.a.NewWindow(o)
	if err != nil {
		f.t.Fatal(err)
	}
	// Other programs' windows on this screen must not cover what the
	// tests read.
	w.SetKeepAbove(true)
	return w
}

// ui runs fn on the UI thread.
func (f *winRenderFixture) ui(fn func()) { f.ww.b.ui.call(fn) }

// events handles what is there and returns the app's events.
func (f *winRenderFixture) events() []Event {
	var evs []Event
	for e := range f.a.PollTimeout(0) {
		evs = append(evs, e)
	}
	return evs
}

// settle handles events until the window waits for nothing.
func (f *winRenderFixture) settle() []Event {
	f.t.Helper()
	evs := f.events()
	for until := time.Now().Add(5 * time.Second); f.w.FramePending(); {
		left := time.Until(until)
		if left <= 0 {
			f.t.Fatal("the window stays pending")
		}
		for e := range f.a.PollTimeout(left) {
			evs = append(evs, e)
		}
	}
	return evs
}

func winResized(evs []Event, w *Window) bool {
	return slices.ContainsFunc(evs, func(e Event) bool { r, ok := e.(ResizeEvent); return ok && r.Window == w })
}

// draw fills a frame, with a corner of another colour.
func (f *winRenderFixture) draw(c gfx.Canvas, color gfx.Color) {
	w, h := c.Size()
	c.Clear(color)
	c.FillRect(gfx.Rect{X: float64(w - 10), Y: float64(h - 10), W: 10, H: 10}, winEdgeColor)
}

func (f *winRenderFixture) begin() FrameCanvas {
	f.t.Helper()
	c := f.w.BeginFrame()
	if c == nil {
		f.t.Fatalf("BeginFrame = nil; %+v", f.w.RendererInfo())
	}
	return c
}

func (f *winRenderFixture) present(damage ...gfx.Rect) {
	f.t.Helper()
	var err error
	if damage == nil {
		err = f.w.Present()
	} else {
		err = f.w.PresentDamage(damage...)
	}
	if err != nil {
		f.t.Fatal(err)
	}
}

// frame draws a frame on the Renderer.
func (f *winRenderFixture) frame() {
	f.t.Helper()
	f.draw(f.begin(), winFrameColor)
	f.present()
	f.settle()
}

// cpu draws a frame on the framebuffer.
func (f *winRenderFixture) cpu() {
	f.t.Helper()
	f.draw(f.w.Framebuffer(), winCPUColor)
	f.present()
	f.settle()
}

func (f *winRenderFixture) info(gpu bool, err string) {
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

// pixel checks what the window w shows at x, y.
func (f *winRenderFixture) pixel(w *Window, x, y int, want gfx.Color) {
	f.t.Helper()
	h := win32.HWND(w.Native())
	var got uint32
	var ok bool
	f.ui(func() {
		dc := win32.GetDC(h)
		got, ok = win32.GetPixel(dc, int32(x), int32(y))
		win32.ReleaseDC(h, dc)
	})
	if !ok || got != colorRef(want) {
		f.t.Errorf("pixel (%d,%d) is %06x (%v), want %06x (BGR)", x, y, got, ok, colorRef(want))
	}
}

// paintNow has Windows send WM_PAINT for the whole window at once. Before
// that it puts winLost on the window, but for the frame keep, if not nil:
// what the window shows there is still there. It returns the number of
// Repaint calls, and leaves NeedsFrame as WM_PAINT set it.
func (f *winRenderFixture) paintNow(keep *gfx.Surface) int {
	f.t.Helper()
	rw := f.r.window()
	n := rw.repaints
	f.ui(func() {
		h := f.ww.hwnd
		rc, err := win32.GetClientRect(h)
		if err != nil {
			f.t.Error(err)
		}
		dc := win32.GetDC(h)
		fillRects(dc, [][4]int{{0, 0, int(rc.Width()), int(rc.Height())}}, colorRef(winLost))
		win32.ReleaseDC(h, dc)
		if keep != nil {
			winBlit(f.t, h, keep)
		}
		f.w.needsFrame = false
		if err := win32.InvalidateRect(h, nil, false); err != nil {
			f.t.Error(err)
		}
		if err := win32.UpdateWindow(h); err != nil {
			f.t.Error(err)
		}
	})
	return rw.repaints - n
}

func (f *winRenderFixture) setSize(w, h int) {
	f.t.Helper()
	if err := f.w.SetSize(w, h); err != nil {
		f.t.Fatal(err)
	}
}

func (f *winRenderFixture) fbSize() image.Point {
	w, h := f.w.FramebufferSize()
	return image.Pt(w, h)
}

// Until the card is open the CPU draws. After that the Renderer does, and a
// later frame of the CPU paints all of the window again.
func TestWinRenderOpeningThenRenderer(t *testing.T) {
	f := newWinRenderFixture(t)
	f.r.opening = true
	for range 3 {
		if f.w.BeginFrame() != nil {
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
	f.pixel(f.w, 5, 5, winCPUColor)
	held := f.w.Framebuffer()

	f.r.opening = false
	f.r.displays[0].wake()
	f.events()
	c := f.begin()
	if got := image.Pt(c.Size()); got != f.fbSize() {
		t.Errorf("canvas %v, framebuffer %v", got, f.fbSize())
	}
	if rw := f.r.window(); rw.hwnd != win32.HWND(f.w.Native()) {
		t.Errorf("window %#x, want %#x", rw.hwnd, f.w.Native())
	}
	f.draw(c, winFrameColor)
	f.present()
	if f.w.NeedsFrame() {
		t.Error("NeedsFrame after Present")
	}
	f.settle()
	f.pixel(f.w, 5, 5, winFrameColor)
	if i := f.w.RendererInfo(); i != (RendererInfo{GPU: true, Card: "fake card"}) {
		t.Errorf("RendererInfo = %+v", i)
	}
	if age, p := f.w.FramebufferAge(), f.w.PreviousFrame(); age != 0 || p != nil {
		t.Errorf("on the Renderer: FramebufferAge %d, PreviousFrame %v", age, p != nil)
	}
	// The CPU renderer's picture is freed, and whoever holds it draws
	// nothing.
	if f.ww.surf != nil || held.W != 0 {
		t.Errorf("the framebuffer is kept: %v, %d wide", f.ww.surf != nil, held.W)
	}

	// The damage gets to the Renderer in device pixels.
	f.begin()
	f.present(gfx.Rect{X: 1, Y: 2, W: 3, H: 4})
	rw := f.r.window()
	s := f.w.Scale()
	want := []image.Rectangle{image.Rect(int(s), int(2*s), int(4*s+0.999), int(6*s+0.999))}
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
	fb.Clear(winCPUColor)
	f.present(gfx.Rect{W: 1, H: 1})
	f.pixel(f.w, 100, 100, winCPUColor) // far from the damage
	// This app drew a frame without asking for a canvas.
	f.info(false, ErrNoBeginFrame.Error())
}

// A Renderer that came and failed before it drew: the framebuffer still has
// the last frame, but the next one paints all of the window all the same.
func TestWinRenderFreshAfterFailure(t *testing.T) {
	f := newWinRenderFixture(t)
	f.draw(f.w.Framebuffer(), winCPUColor)
	f.present()
	f.settle()
	f.r.readyErr = errors.New("boom")
	if f.w.BeginFrame() != nil {
		t.Fatal("a canvas")
	}
	fb := f.w.Framebuffer()
	if age := f.w.FramebufferAge(); age != 1 {
		t.Errorf("FramebufferAge = %d, want 1", age)
	}
	fb.Clear(winFrameColor)
	f.present(gfx.Rect{W: 1, H: 1})
	f.pixel(f.w, 100, 100, winFrameColor)
	f.settle()
	// Only that frame: the next one copies only the damage.
	f.w.Framebuffer().Clear(winEdgeColor)
	f.present(gfx.Rect{W: 1, H: 1})
	f.pixel(f.w, 100, 100, winFrameColor)
}

// A window at rest is drawn again when the card is lost, by the CPU: its last
// frame may be lost too.
func TestWinRenderLostAtRest(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	f.settle()
	f.ui(func() { f.r.lost = errors.New("crashed") })
	f.r.displays[0].wake()
	again := false
	for e := range f.a.PollTimeout(10 * time.Second) {
		if _, again = e.(ResizeEvent); again {
			break
		}
	}
	if !again {
		t.Error("no ResizeEvent")
	}
	f.info(false, "crashed")
	if n := f.r.window().closes; n != 1 {
		t.Errorf("the Renderer's window was closed %d times", n)
	}
}

// slowCopies has the copies that another thread makes wait for the test. It
// returns how many were begun.
func slowCopies(t *testing.T) (begun *atomic.Int32, let chan struct{}) {
	begun, let = new(atomic.Int32), make(chan struct{})
	old := copyFrame
	copyFrame = func(hwnd win32.HWND, pix []byte, w, h int) {
		begun.Add(1)
		<-let
		old(hwnd, pix, w, h)
	}
	t.Cleanup(func() { copyFrame = old })
	return begun, let
}

// hang has the Renderer fail, whose driver hangs until the test closes the
// channel.
func (f *winRenderFixture) hang() (over chan struct{}) {
	f.t.Helper()
	over = make(chan struct{})
	f.r.hangs = over
	f.frame()
	f.r.hangs = nil
	f.r.readyErr = errors.New("hung")
	if f.w.BeginFrame() != nil {
		f.t.Fatal("a canvas")
	}
	f.r.readyErr = nil
	return over
}

func (f *winRenderFixture) clear(c gfx.Color, damage ...gfx.Rect) {
	f.t.Helper()
	f.w.Framebuffer().Clear(c)
	f.present(damage...)
	f.settle()
	if age := f.w.FramebufferAge(); age != 1 {
		f.t.Errorf("FramebufferAge = %d, want 1", age)
	}
}

// shows waits until the window shows the colour.
func (f *winRenderFixture) shows(c gfx.Color) {
	f.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		f.events()
		var got uint32
		f.ui(func() {
			dc := win32.GetDC(f.ww.hwnd)
			got, _ = win32.GetPixel(dc, 100, 100)
			win32.ReleaseDC(f.ww.hwnd, dc)
		})
		if got == colorRef(c) {
			return
		}
	}
	f.pixel(f.w, 100, 100, c)
}

// While a driver that hangs still has its hands on the window, another thread
// draws on it. If that has to wait for the driver the app goes on, and its
// last frame comes to the window afterwards.
func TestWinRenderStuck(t *testing.T) {
	f := newWinRenderFixture(t)
	begun, let := slowCopies(t)
	over := f.hang()
	f.clear(winEdgeColor)
	f.clear(winCPUColor, gfx.Rect{W: 1, H: 1})
	f.ui(func() {
		win32.InvalidateRect(f.ww.hwnd, nil, false)
		win32.UpdateWindow(f.ww.hwnd)
	})
	f.pixel(f.w, 100, 100, winFrameColor)
	if n := begun.Load(); n != 1 {
		t.Errorf("%d copies at once", n)
	}
	// Another Renderer's frames could come to the window first.
	f.ui(func() { f.ww.gpu.after = time.Time{} })
	if f.w.BeginFrame() != nil {
		t.Error("a canvas during a copy")
	}
	let <- struct{}{} // the first one
	close(let)
	f.shows(winCPUColor)
	close(over)
	f.r.displays[0].wake()
	f.settle()
	f.clear(winEdgeColor)
	f.pixel(f.w, 100, 100, winEdgeColor)
	if n := begun.Load(); n != 2 {
		t.Errorf("%d copies", n)
	}
	if f.w.BeginFrame() == nil {
		t.Error("no canvas afterwards")
	}
}

// If GDI doesn't have to wait, the window isn't behind.
func TestWinRenderStuckNot(t *testing.T) {
	f := newWinRenderFixture(t)
	over := f.hang()
	for _, c := range []gfx.Color{winCPUColor, winEdgeColor, winCPUColor} {
		f.clear(c)
		f.shows(c)
	}
	// The card can be tried again before the system has ended the helper.
	f.ui(func() { f.ww.gpu.after = time.Time{} })
	f.frame()
	f.pixel(f.w, 100, 100, winFrameColor)
	close(over)
	f.r.displays[0].wake()
	f.settle()
	f.pixel(f.w, 100, 100, winFrameColor)
}

// The last frame isn't lost if the app asks for the next Renderer before the
// UI thread has seen that the copy is made.
func TestWinRenderStuckThenReady(t *testing.T) {
	f := newWinRenderFixture(t)
	_, let := slowCopies(t)
	over := f.hang()
	f.clear(winEdgeColor)
	f.clear(winCPUColor)
	f.ui(func() { f.ww.gpu.after = time.Time{} })
	close(over)
	close(let)
	f.w.FramePending()
	f.settle()
	f.shows(winCPUColor)
}

// While a driver may hang, a window that grows isn't touched with GDI.
func TestWinRenderLate(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	f.settle()
	f.r.late = true
	f.setSize(f.ww.gpu.shownAt.X+60, f.ww.gpu.shownAt.Y+60)
	f.ui(func() {
		dc := win32.GetDC(f.ww.hwnd)
		defer win32.ReleaseDC(f.ww.hwnd, dc)
		if f.ww.repaint(dc) {
			t.Error("repainted")
		}
		if f.ww.gpu.hasEdge {
			t.Error("the window's corner was read")
		}
	})
}

// Nor is one whose next Renderer draws while the driver before it still hangs.
func TestWinRenderLateBefore(t *testing.T) {
	f := newWinRenderFixture(t)
	over := f.hang()
	defer close(over)
	f.ui(func() { f.ww.gpu.after = time.Time{} })
	f.frame()
	f.settle()
	f.setSize(f.ww.gpu.shownAt.X+60, f.ww.gpu.shownAt.Y+60)
	f.ui(func() {
		dc := win32.GetDC(f.ww.hwnd)
		defer win32.ReleaseDC(f.ww.hwnd, dc)
		if f.ww.repaint(dc) {
			t.Error("repainted")
		}
		if f.ww.gpu.hasEdge {
			t.Error("the window's corner was read")
		}
	})
}

// A Renderer's first frame isn't overtaken by one of the CPU renderer, which
// Windows asks for between the two.
func TestWinRenderFirstFrameStays(t *testing.T) {
	for _, hung := range []bool{false, true} {
		f := newWinRenderFixture(t)
		if hung {
			defer close(f.hang())
			f.clear(winCPUColor)
			f.shows(winCPUColor)
			f.ui(func() { f.ww.gpu.after = time.Time{} })
		} else {
			f.clear(winCPUColor)
		}
		begun, let := slowCopies(t)
		f.ui(func() { f.ww.renderPending() })
		if !f.w.RendererInfo().GPU {
			t.Fatal("no Renderer")
		}
		f.ui(func() {
			win32.InvalidateRect(f.ww.hwnd, nil, false)
			win32.UpdateWindow(f.ww.hwnd)
		})
		close(let)
		if n := begun.Load(); n != 0 {
			t.Errorf("hung %v: %d copies while a Renderer draws", hung, n)
		}
		f.frame()
		f.settle()
		f.pixel(f.w, 100, 100, winFrameColor)
	}
}

// FramePending is true while the Renderer has no picture free, and Poll
// returns when the Renderer wakes the app.
func TestWinRenderFramePending(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	rw := f.r.window()
	f.r.notReady.Store(true)
	if !f.w.FramePending() {
		t.Fatal("not pending without a picture")
	}
	for range f.a.PollTimeout(50 * time.Millisecond) {
	}
	if !f.w.FramePending() {
		t.Fatal("not pending without a picture")
	}
	f.events()
	f.r.wakeWhenRefused() // by the Ready that Poll calls
	start := time.Now()
	for range f.a.PollTimeout(5 * time.Second) {
	}
	f.settle()
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("Poll took %v to wake", d)
	}
	if rw.begins != 1 {
		t.Errorf("%d Begins", rw.begins)
	}
	f.info(true, "")
}

// BeginFrame waits for a wake when the app didn't ask FramePending.
func TestWinRenderBeginWaits(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	rw := f.r.window()
	n := rw.refusals
	f.r.notReady.Store(true)
	f.r.wakeWhenRefused()
	f.draw(f.begin(), winFrameColor)
	// One wake from before may still be there, but it must not spin.
	if d := rw.refusals - n; d < 1 || d > 2 {
		t.Errorf("Ready said no %d times", d)
	}
	f.present()
	f.info(true, "")
}

// Without a picture for renderWait BeginFrame gives up, and the CPU draws.
func TestWinRenderBeginGivesUp(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	rw := f.r.window()
	f.r.notReady.Store(true)
	start := time.Now()
	if f.w.BeginFrame() != nil {
		t.Fatal("a canvas without a picture")
	}
	if d := time.Since(start); d < renderWait || d > renderWait+2*time.Second {
		t.Errorf("BeginFrame gave up after %v", d)
	}
	if rw.closes != 1 {
		t.Errorf("the render window was closed %d times", rw.closes)
	}
	f.info(false, "window: the screen gives no picture back")
	if !winResized(f.events(), f.w) || !f.w.NeedsFrame() {
		t.Error("no new frame is asked for")
	}
	f.cpu()
	f.pixel(f.w, 5, 5, winCPUColor)
}

// Begin gets the new size, and a frame of the old one is dropped.
func TestWinRenderResize(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	rw := f.r.window()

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
	if !winResized(f.events(), f.w) || !f.w.NeedsFrame() {
		t.Error("no new frame is asked for")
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
}

// At a scale of 1.5 the framebuffer can have a column and a row more than the
// window. The picture must not, or Windows shows it scaled.
func TestWinRenderFractionalScale(t *testing.T) {
	f := newWinRenderFixture(t)
	f.ui(func() {
		f.w.scale, f.w.width = 1.5, -1
		f.ww.sync()
	})
	odd := 0
	for d := range 4 {
		var client image.Point
		f.ui(func() {
			var r win32.Rect
			r.Right, r.Bottom = int32(300+d), int32(210+d)
			f.ww.adjustRect(&r, 96)
			win32.SetWindowPos(f.ww.hwnd, 0, 0, 0, r.Width(), r.Height(), win32.SWP_NOMOVE|win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
			rc, _ := win32.GetClientRect(f.ww.hwnd)
			client = image.Pt(int(rc.Width()), int(rc.Height()))
		})
		f.settle()
		f.frame()
		rw := f.r.window()
		if rw.size != client {
			t.Errorf("a picture of %v for a window of %v", rw.size, client)
		}
		if f.fbSize() != client {
			odd++
		}
		if n := f.paintNow(nil); n != 1 || f.w.NeedsFrame() {
			t.Errorf("%v: %d Repaints, NeedsFrame %v", client, n, f.w.NeedsFrame())
		}
	}
	if odd == 0 {
		t.Error("the framebuffer always has the window's size")
	}
}

// A Renderer's window made for an opaque window is made again for a
// translucent one, and what that has grown by shows what is behind it.
func TestWinRenderTranslucent(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	f.r.translucent = true
	f.w.SetTranslucent(true)
	f.frame()
	if n, c := f.r.made(), f.ww.fx.translucent; n != 2 || !c {
		t.Errorf("%d windows made, the desktop knows: %v", n, c)
	}
	if e := f.r.window().ends; e[len(e)-1].damage != nil {
		t.Error("the first translucent frame isn't shown in full")
	}
	w, _ := f.w.FramebufferSize()
	f.setSize(w+40, 200)
	f.pixel(f.w, w+20, 20, gfx.RGB(0, 0, 0))
	f.frame()
	f.w.SetTranslucent(false) // that needs no other one
	f.frame()
	if n, c := f.r.made(), f.ww.fx.translucent; n != 2 || c {
		t.Errorf("%d windows made after SetTranslucent(false), translucent %v", n, c)
	}
}

// Windows leaves frames out while the screen is locked, and doesn't say when
// that ends.
func TestWinRenderMissed(t *testing.T) {
	f := newWinRenderFixture(t)
	f.r.missed = true
	f.frame()
	before := f.r.window().repaints
	for end := time.Now().Add(10 * time.Second); ; {
		var timer, missed bool
		var n int
		f.ui(func() { timer, missed, n = f.ww.gpu.missed, f.r.missed, f.r.window().repaints-before })
		if !missed {
			if n != 1 || timer {
				t.Errorf("%d Repaints, the timer runs on: %v", n, timer)
			}
			break
		}
		if !timer || time.Now().After(end) {
			t.Fatalf("not repeated; the timer runs: %v", timer)
		}
		for range f.a.PollTimeout(50 * time.Millisecond) {
		}
	}
}

// WM_PAINT with a window of the frame's size has the Renderer show it again,
// and asks for a new frame only if it can't.
func TestWinRenderRepaint(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	w, h := f.w.FramebufferSize()
	if n := f.paintNow(nil); n != 1 || f.w.NeedsFrame() {
		t.Errorf("%d Repaints, NeedsFrame %v", n, f.w.NeedsFrame())
	}
	f.pixel(f.w, 5, 5, winFrameColor)
	f.pixel(f.w, w-1, h-1, winEdgeColor)

	f.r.gone = true
	if n := f.paintNow(nil); n != 1 || !f.w.NeedsFrame() {
		t.Errorf("without the frame: %d Repaints, NeedsFrame %v", n, f.w.NeedsFrame())
	}
	f.r.gone, f.r.repaintErr = false, errors.New("boom")
	if n := f.paintNow(nil); n != 1 || !f.w.NeedsFrame() {
		t.Errorf("after an error: %d Repaints, NeedsFrame %v", n, f.w.NeedsFrame())
	}
}

// While a new render window has drawn nothing yet, WM_PAINT shows the CPU's
// frame.
func TestWinRenderRepaintBeforeFirstFrame(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	f.draw(f.w.Framebuffer(), winCPUColor) // closes the first one
	f.present()
	f.settle()
	f.r.opening = true
	f.w.BeginFrame()
	f.draw(f.w.Framebuffer(), winCPUColor)
	f.present()
	f.r.opening = false
	f.r.notReady.Store(true)
	for f.ww.pace.waiting { // the pace of the frame before
		for range f.a.PollTimeout(time.Second) {
		}
	}
	if !f.w.FramePending() || f.r.made() != 2 {
		t.Fatalf("no render window that waits; %d made", f.r.made())
	}
	if n := f.paintNow(nil); n != 0 || f.w.NeedsFrame() {
		t.Errorf("%d Repaints, NeedsFrame %v", n, f.w.NeedsFrame())
	}
	f.pixel(f.w, 5, 5, winCPUColor)
}

// A window that grew beyond the Renderer's last frame has the rest filled
// with the colour of that frame's corner, and asks for a new frame.
func TestWinRenderPaintGrown(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	shown := f.r.window().shown
	f.setSize(300, 220)
	w, h := f.w.FramebufferSize()
	if n := f.paintNow(shown); n != 0 || !f.w.NeedsFrame() {
		t.Errorf("%d Repaints, NeedsFrame %v", n, f.w.NeedsFrame())
	}
	f.pixel(f.w, 5, 5, winFrameColor)
	f.pixel(f.w, w-5, 5, winEdgeColor)
	f.pixel(f.w, 5, h-5, winEdgeColor)
	f.pixel(f.w, w-5, h-5, winEdgeColor)
}

// The same when the window grew one way and shrank the other, as when the
// user drags a corner: the corner of the last frame is outside the window
// then.
func TestWinRenderPaintGrownAndShrunk(t *testing.T) {
	for _, z := range []image.Point{{300, 100}, {150, 220}} {
		t.Run(fmt.Sprint(z), func(t *testing.T) {
			f := newWinRenderFixture(t)
			// One colour, wherever in the frame the fill takes it from.
			f.begin().Clear(winFrameColor)
			f.present()
			f.settle()
			shown := f.r.window().shown
			f.setSize(z.X, z.Y)
			w, h := f.w.FramebufferSize()
			f.paintNow(shown)
			if w > shown.W {
				f.pixel(f.w, w-5, 5, winFrameColor)
			} else {
				f.pixel(f.w, 5, h-5, winFrameColor)
			}
		})
	}
}

// The size that WM_PAINT goes by is the shown frame's, also after a later
// frame was begun and dropped.
func TestWinRenderPaintAfterDroppedFrame(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	rw := f.r.window()
	shown := rw.shown
	f.setSize(300, 220)
	f.begin()
	f.setSize(340, 260)
	f.present()
	if rw.drops != 1 || len(rw.ends) != 1 {
		t.Fatalf("%d drops, %d ends", rw.drops, len(rw.ends))
	}
	f.paintNow(shown)
	f.pixel(f.w, shown.W+20, 100, winEdgeColor) // within the dropped frame
	f.pixel(f.w, 320, 240, winEdgeColor)        // beyond it
}

// While the user sizes the window, a new size is drawn at once and not after
// the next refresh.
func TestWinSizingDoesNotWait(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	f.ui(func() { win32.SendMessage(f.ww.hwnd, win32.WM_ENTERSIZEMOVE, 0, 0) })
	for i := range 3 {
		f.draw(f.begin(), winFrameColor)
		f.present()
		if !f.w.FramePending() {
			t.Fatal("no wait after a frame")
		}
		f.setSize(240+i, 170)
		if f.w.FramePending() {
			t.Error("a new size waits for the refresh")
		}
	}
	f.ui(func() { win32.SendMessage(f.ww.hwnd, win32.WM_EXITSIZEMOVE, 0, 0) })
	f.draw(f.begin(), winFrameColor)
	f.present()
	f.setSize(260, 170)
	if !f.w.FramePending() {
		t.Error("a new size doesn't wait though nobody sizes the window")
	}
	f.settle()
}

// While the user sizes the window, the frame is waited for, so that it is in
// the window before the window has its next size.
func TestWinRenderFinish(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	f.frame()
	rw := f.r.window()
	if len(rw.finishes) != 0 {
		t.Fatalf("%d Finishes while nobody sizes the window", len(rw.finishes))
	}
	send := func(msg uint32) { f.ui(func() { win32.SendMessage(f.ww.hwnd, msg, 0, 0) }) }
	send(win32.WM_ENTERSIZEMOVE)
	rw.log = nil
	f.frame()
	if want := []string{"end", "finish"}; !slices.Equal(rw.log, want) || !slices.Equal(rw.finishes, []time.Duration{finishWait}) {
		t.Errorf("%v with %v, want %v with %v", rw.log, rw.finishes, want, finishWait)
	}
	// What goes wrong there is the next frame's to find out.
	f.r.finishErr = errors.New("too slow")
	f.frame()
	f.info(true, "")
	f.r.finishErr = nil
	// A dropped frame isn't waited for.
	n := len(rw.finishes)
	f.begin()
	f.setSize(230, 160)
	f.present()
	if len(rw.finishes) != n {
		t.Error("Finish for a dropped frame")
	}
	send(win32.WM_EXITSIZEMOVE)
	f.frame()
	if len(rw.finishes) != n {
		t.Error("Finish after the sizing ended")
	}
}

// An error of the Renderer: the CPU draws, and the Renderer is tried again
// after a pause.
func TestWinRenderError(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	old := f.r.window()
	f.r.endErr = errors.New("boom")
	f.draw(f.begin(), winFrameColor)
	f.present()
	f.info(false, "boom")
	if old.closes != 1 {
		t.Errorf("closed %d times", old.closes)
	}
	if !winResized(f.events(), f.w) || !f.w.NeedsFrame() {
		t.Error("no new frame is asked for")
	}
	f.r.endErr = nil
	news := f.r.displays[0].news
	if f.w.BeginFrame() != nil || f.r.displays[0].news != news {
		t.Fatal("tried again at once")
	}
	fb := f.w.Framebuffer()
	if age := f.w.FramebufferAge(); age != 0 {
		t.Errorf("FramebufferAge %d after a lost frame", age)
	}
	f.draw(fb, winCPUColor)
	f.present()
	f.settle()
	f.pixel(f.w, 5, 5, winCPUColor)
	f.ww.gpu.after = time.Time{} // as if the pause had passed
	f.frame()
	f.info(true, "")
	f.pixel(f.w, 5, 5, winFrameColor)
}

// A busy card is no failure, after too many failures the pauses are long, and
// one that is for good ends the tries.
func TestWinRenderGivesUp(t *testing.T) {
	// try has BeginFrame fail with err, after any pause, and reports
	// whether the Renderer was asked for a window.
	try := func(f *winRenderFixture, err error) bool {
		f.r.beginErr = err
		f.ww.gpu.after = time.Now().Add(-time.Second)
		n := f.r.made()
		if f.w.BeginFrame() != nil {
			f.t.Fatal("a canvas")
		}
		f.cpu()
		return f.r.made() != n
	}
	t.Run("too many", func(t *testing.T) {
		f := newWinRenderFixture(t)
		busy := fmt.Errorf("%w now", render.ErrBusy)
		for i := range renderFails + 3 {
			if !try(f, busy) {
				t.Fatalf("given up after %d times busy", i)
			}
		}
		boom := errors.New("boom")
		for i := range renderFails + 1 {
			if !try(f, boom) {
				t.Fatalf("given up after %d failures", i)
			}
		}
		if left := time.Until(f.ww.gpu.after); left > renderRest || left < renderRest-time.Minute {
			t.Errorf("a pause of %v", left)
		}
		if !try(f, boom) {
			t.Error("not tried again after the pause")
		}
		f.info(false, "boom")
	})
	t.Run("unsupported", func(t *testing.T) {
		f := newWinRenderFixture(t)
		err := fmt.Errorf("%w: no layout", render.ErrUnsupported)
		if !try(f, err) || try(f, err) {
			t.Error("not tried once and no more")
		}
		f.info(false, err.Error())
	})
	t.Run("no way in for Windows", func(t *testing.T) {
		f := newWinRenderFixture(t)
		w := f.open(Options{Width: 100, Height: 80, Renderer: &winFakeRenderer{t: t}})
		f.events()
		if w.BeginFrame() != nil {
			t.Fatal("a canvas")
		}
		if i := w.RendererInfo(); i.GPU || !errors.Is(i.Err, errRendererSystem) || !errors.Is(i.Err, render.ErrUnsupported) {
			t.Errorf("RendererInfo = %+v", i)
		}
		w.Close()
	})
}

// Popups are layered windows, which the CPU draws.
func TestWinRenderPopup(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	p, err := f.w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10, W: 20, H: 10}, Width: 80, Height: 40})
	if err != nil {
		t.Fatal(err)
	}
	f.events()
	d := f.r.displays[0]
	news := d.news
	if p.BeginFrame() != nil {
		t.Fatal("a canvas for a popup")
	}
	if i := p.RendererInfo(); i != (RendererInfo{Err: errRendererPopup}) {
		t.Errorf("RendererInfo = %+v", i)
	}
	p.Framebuffer().Clear(winCPUColor)
	if err := p.Present(); err != nil {
		t.Fatal(err)
	}
	for p.FramePending() {
		for range f.a.PollTimeout(time.Second) {
		}
	}
	if d.news != news {
		t.Error("the Renderer was asked to draw a popup")
	}
	p.Close()
	if d.closes != 0 {
		t.Error("closing a popup closed the display")
	}
	f.frame()
	f.info(true, "")
}

// Framebuffer after BeginFrame gives up the frame: the CPU draws this one.
func TestWinRenderFramebufferAfterBegin(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	rw := f.r.window()
	f.draw(f.begin(), winFrameColor)
	fb := f.w.Framebuffer()
	if rw.closes != 1 || len(rw.ends) != 1 {
		t.Fatalf("closed %d times, %d ends", rw.closes, len(rw.ends))
	}
	if age := f.w.FramebufferAge(); age != 0 {
		t.Errorf("FramebufferAge = %d", age)
	}
	f.draw(fb, winCPUColor)
	f.present()
	f.pixel(f.w, 5, 5, winCPUColor)
	f.info(false, "")
	// And back, without a pause.
	f.settle()
	f.frame()
	f.info(true, "")
	f.pixel(f.w, 5, 5, winFrameColor)
	if f.r.made() != 2 {
		t.Errorf("%d render windows", f.r.made())
	}
}

// Closing a window with a frame open drops the frame with the render window.
func TestWinRenderCloseWithFrame(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	rw := f.r.window()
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
	f.events()
}

// Windows with one Renderer share its display, which is closed with the last
// of them, or with the App.
func TestWinRenderDisplays(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	other := newWinFakeRenderer(t, f.a)
	begin := func(r Renderer) *Window {
		t.Helper()
		w := f.open(Options{Width: 120, Height: 90, Renderer: r})
		f.events()
		if w.BeginFrame() == nil {
			t.Fatalf("no canvas; %+v", w.RendererInfo())
		}
		return w
	}
	second := begin(f.r)
	third := begin(other)
	if err := third.Present(); err != nil {
		t.Fatal(err)
	}
	d := f.r.displays[0]
	if len(f.r.displays) != 1 || len(d.windows) != 2 || len(other.displays) != 1 {
		t.Fatalf("%d displays and %d windows, %d displays of the other", len(f.r.displays), f.r.made(), len(other.displays))
	}
	f.w.Close()
	if d.closes != 0 || d.windows[0].closes != 1 || d.windows[1].closes != 0 {
		t.Errorf("one of two closed: display %d, windows %d and %d", d.closes, d.windows[0].closes, d.windows[1].closes)
	}
	second.Close()
	if d.closes != 1 || other.displays[0].closes != 0 {
		t.Errorf("both closed: displays closed %d and %d times", d.closes, other.displays[0].closes)
	}
	// A later window opens it again, and App.Close ends a frame with it.
	begin(f.r)
	if len(f.r.displays) != 2 {
		t.Fatalf("%d displays", len(f.r.displays))
	}
	f.a.Close()
	for i, d := range []*winFakeDisplay{f.r.displays[1], other.displays[0]} {
		if d.closes != 1 || d.windows[0].closes != 1 {
			t.Errorf("display %d closed %d times, its window %d times", i, d.closes, d.windows[0].closes)
		}
	}
}

// A dialog has its owner's Renderer, unless it asks for the CPU renderer.
func TestWinRenderOwned(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	d := f.open(Options{Title: "dialog", Width: 120, Height: 90, Owner: f.w, Modal: true})
	f.events()
	c := d.BeginFrame()
	if c == nil {
		t.Fatalf("no canvas for the dialog; %+v", d.RendererInfo())
	}
	rw := f.r.window()
	if rw.hwnd != win32.HWND(d.Native()) || len(f.r.displays) != 1 {
		t.Error("the render window isn't the dialog's, on the owner's display")
	}
	f.draw(c, winCPUColor)
	if err := d.Present(); err != nil {
		t.Fatal(err)
	}
	f.pixel(d, 5, 5, winCPUColor)
	d.Close()

	cpu := f.open(Options{Title: "cpu", Width: 120, Height: 90, Owner: f.w, Renderer: CPURenderer()})
	f.events()
	n := f.r.displays[0].news
	if cpu.BeginFrame() != nil || cpu.RendererInfo() != (RendererInfo{}) || f.r.displays[0].news != n {
		t.Errorf("CPURenderer: %+v", cpu.RendererInfo())
	}
	cpu.Close()
}

// render.Display says that its methods belong on the UI thread. RendererInfo
// calls Card too.
func TestWinRenderCardThread(t *testing.T) {
	f := newWinRenderFixture(t)
	f.frame()
	f.info(true, "")
	if n := f.r.displays[0].cardOff; n != 0 {
		t.Errorf("Card was called %d times off the UI thread", n)
	}
}
