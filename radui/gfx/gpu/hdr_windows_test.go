package gpu

import (
	"errors"
	"image"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// filmWindow is a real window with things in its left half and a film in the
// other.
type filmWindow struct {
	*fixture
	*surface
	t     *testing.T
	hwnd  win32.HWND
	chain *windowsChain
	film  *video.Frame
	size  image.Point
	light atomic.Pointer[d3d11.Light]
	want  *gfx.Surface // without the film
	last  gfx.Color

	closed bool
}

var filmWindowProc = win32.NewWndProc(func(h win32.HWND, msg uint32, wp, lp uintptr) uintptr {
	if msg == win32.WM_PAINT {
		_ = win32.ValidateRect(h, nil)
		return 0
	}
	return win32.DefWindowProc(h, msg, wp, lp)
})

func newFilmWindow(t *testing.T) *filmWindow {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	w := &filmWindow{t: t, film: highlight(t), size: image.Pt(200, 120)}
	w.light.Store(&d3d11.Light{})
	var screens d3d11.Screens
	defer screens.Close()
	if l := screens.Light(0); l.HDR {
		t.Skip("the screen has HDR, and its white is none that this test knows")
	}
	old := askLight
	askLight = func(*d3d11.Screens, win32.HWND) d3d11.Light { return *w.light.Load() }
	t.Cleanup(func() { askLight = old })

	const class = "radgo gpu film"
	_, _ = win32.RegisterClassEx(&win32.WndClassEx{WndProc: filmWindowProc, ClassName: win32.UTF16Ptr(class)}) // once
	var err error
	w.hwnd, err = win32.CreateWindowEx(win32.WS_EX_TOPMOST|win32.WS_EX_NOACTIVATE|win32.WS_EX_TOOLWINDOW, class, "", win32.WS_POPUP|win32.WS_VISIBLE,
		80, 60, int32(w.size.X), int32(w.size.Y), 0, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = win32.DestroyWindow(w.hwnd) })

	w.fixture = newFixture(t, 1)
	w.fixture.window(render.WindowOptions{}).Close() // the card is open now
	s, err := w.fixture.d.newWindow(render.WindowOptions{}, func(card device.Device) (chain, error) {
		w.chain = &windowsChain{card: card.(*testCard).Device.(windowsCard), hwnd: uintptr(w.hwnd), wake: w.fixture.d.wake, gone: make(chan struct{})}
		return w.chain, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	w.surface = s.(*surface)
	t.Cleanup(w.close)
	if _, ok := w.chain.card.(wideCard); !ok { // Direct3D 12
		t.Skip("the card shows no wide pictures")
	}
	return w
}

func (w *filmWindow) close() {
	if !w.closed {
		w.closed = true
		w.surface.Close()
	}
}

func (w *filmWindow) pump() {
	var m win32.Msg
	for win32.PeekMessage(&m, 0, 0, 0, win32.PM_REMOVE) {
		win32.DispatchMessage(&m)
	}
}

// where is the film's place.
func (w *filmWindow) where() image.Rectangle {
	return image.Rect(w.size.X/2, 10, w.size.X-10, w.size.Y-10)
}

// frame draws the window in a colour, with a square that is never where it was.
// Without a new colour it draws only that and the film.
func (w *filmWindow) frame(film bool, color func() gfx.Color) {
	w.t.Helper()
	w.pump()
	w.fixture.t = w.t
	w.Again()
	c := begin(w.t, w.surface, w.size, image.Rectangle{Max: w.size})
	all := image.Rectangle{Max: w.size}
	col := color()
	var damage []image.Rectangle
	fill := func(r image.Rectangle, x gfx.Color) {
		q := gfx.Rect{X: float64(r.Min.X), Y: float64(r.Min.Y), W: float64(r.Dx()), H: float64(r.Dy())}
		c.FillRect(q, x)
		w.want.FillRect(q, x)
		damage = append(damage, r)
	}
	square := image.Rect(0, 0, 10, 10).Add(image.Pt(10+20*(int(time.Now().UnixMilli()/7)%4), 70))
	whole := !c.Kept() || col != w.last || w.want == nil || w.want.W != w.size.X || w.want.H != w.size.Y
	if whole {
		w.want = gfx.NewSurface(w.size.X, w.size.Y)
		fill(all, col)
		for i, x := range []gfx.Color{gfx.RGB(255, 0, 0), gfx.RGB(0, 255, 0), gfx.RGB(0, 0, 255), gfx.RGB(128, 128, 128), gfx.RGB(255, 255, 255), gfx.RGB(0, 0, 0)} {
			fill(image.Rect(0, 0, 10, 30).Add(image.Pt(10+12*i, 10)), x)
		}
		w.last = col
	} else {
		fill(image.Rect(10, 70, 90, 80), col)
	}
	fill(square, gfx.RGB(250, 200, 20))
	if film {
		r := w.where()
		w.film.Draw(c, gfx.Rect{X: float64(r.Min.X), Y: float64(r.Min.Y), W: float64(r.Dx()), H: float64(r.Dy())})
		damage = append(damage, r)
	}
	if whole {
		damage = nil
	}
	end(w.t, w.surface, damage, nil)
}

// pixels returns what the screen has where the window is.
func (w *filmWindow) pixels() *gfx.Surface {
	w.t.Helper()
	screen := win32.GetDC(0)
	defer win32.ReleaseDC(0, screen)
	dc, err := win32.CreateCompatibleDC(screen)
	if err != nil {
		w.t.Fatal(err)
	}
	defer win32.DeleteDC(dc)
	bi := win32.BitmapInfo{Header: win32.BitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(win32.BitmapInfoHeader{})), Width: int32(w.size.X), Height: -int32(w.size.Y), Planes: 1, BitCount: 32,
	}}
	dib, bits, err := win32.CreateDIBSection(dc, &bi, win32.DIB_RGB_COLORS)
	if err != nil {
		w.t.Fatal(err)
	}
	defer win32.DeleteObject(win32.HGDIOBJ(dib))
	defer win32.SelectObject(dc, win32.SelectObject(dc, win32.HGDIOBJ(dib)))
	if err := win32.BitBlt(dc, 0, 0, int32(w.size.X), int32(w.size.Y), screen, 80, 60, win32.SRCCOPY); err != nil {
		w.t.Skip("the screen can't be read: ", err)
	}
	win32.GdiFlush()
	return gfx.NewSurfaceFrom(slices.Clone(bits), w.size.X, w.size.Y, 4*w.size.X)
}

// off returns by how much the screen differs from what it should show beside
// the film, and where.
func (w *filmWindow) off(film bool) (most int, at image.Point, got *gfx.Surface) {
	got = w.pixels()
	for y := range w.size.Y {
		for x := range w.size.X {
			if film && image.Pt(x, y).In(w.where()) {
				continue
			}
			for k := range 3 {
				d := int(got.Pix[y*got.Stride+4*x+k]) - int(w.want.Pix[y*w.want.Stride+4*x+k])
				if d = max(d, -d); d > most {
					most, at = d, image.Pt(x, y)
				}
			}
		}
	}
	return most, at, got
}

// look waits until the screen shows the last frame.
func (w *filmWindow) look(what string, film bool) {
	w.t.Helper()
	var most int
	var at image.Point
	var got *gfx.Surface
	for late := time.Now().Add(5 * time.Second); time.Now().Before(late); time.Sleep(5 * time.Millisecond) {
		w.pump()
		if most, at, got = w.off(film); most <= 1 {
			return
		}
	}
	i := at.Y*got.Stride + 4*at.X
	w.t.Fatalf("%s: the screen is off by %d at %v: %v instead of %v", what, most, at, got.Pix[i:][:3], w.want.Pix[i:][:3])
}

// seen notes what colours one place of the screen has, one after the other.
func seen(x, y int32) (stop func() (colors []uint32, looks int)) {
	end, done := make(chan struct{}), make(chan struct{})
	var colors []uint32
	looks := 0
	go func() {
		defer close(done)
		for {
			dc := win32.GetDC(0)
			c, ok := win32.GetPixel(dc, x, y)
			win32.ReleaseDC(0, dc)
			if looks++; ok && (len(colors) == 0 || colors[len(colors)-1] != c) {
				colors = append(colors, c)
			}
			select {
			case <-end:
				return
			default:
			}
		}
	}()
	return func() ([]uint32, int) { close(end); <-done; return colors, looks }
}

// A real window changes to a layer of wide pictures for a film, and back.
// Nobody sees it beside the film: no colour changes, and there is no black
// picture and no old one in between.
func TestWindowsHDR(t *testing.T) {
	w := newFilmWindow(t)
	before, during, after := gfx.RGB(10, 128, 250), gfx.RGB(40, 90, 160), gfx.RGB(200, 60, 90)
	now := before
	always := func() gfx.Color { return now }
	w.frame(true, always)
	if most, _, _ := w.off(true); most > 1 {
		time.Sleep(500 * time.Millisecond)
		if most, at, _ := w.off(true); most > 1 {
			t.Skipf("the window isn't to be seen: off by %d at %v", most, at)
		}
	}
	w.look("without HDR", true)
	stop := seen(80+5, 60+50)
	time.Sleep(50 * time.Millisecond)

	ref := func(c gfx.Color) uint32 {
		s := gfx.NewSurface(1, 1)
		s.Clear(c)
		return uint32(s.Pix[2]) | uint32(s.Pix[1])<<8 | uint32(s.Pix[0])<<16
	}
	want := []uint32{ref(before)}
	w.light.Store(&d3d11.Light{HDR: true, White: 80, Most: 640})
	for range 4 {
		w.chain.Rest() // so that it asks at once
		for late := time.Now().Add(20 * time.Second); !w.chain.layered; w.later() {
			if time.Now().After(late) {
				t.Fatalf("no layer: short is %v", w.chain.short)
			}
			w.frame(true, func() gfx.Color {
				if w.hdr.wide {
					now = during
				}
				return now
			})
		}
		w.look("with HDR", true)
		if !w.HDR() || w.chain.white != 1 {
			t.Errorf("HDR is %v, white %v", w.HDR(), w.chain.white)
		}
		for i := range 6 {
			w.frame(true, always)
			if i%3 != 0 {
				w.look("a part", true)
			}
		}
		now = after
		for range 2 { // the first one only tells that the film is over
			w.later()
			w.surface.whole = false
			w.frame(false, always)
		}
		if w.chain.layered || w.chain.over != nil || w.HDR() {
			t.Error("the layer stays")
		}
		w.look("after the film", false)
		want = append(want, ref(during), ref(after))
	}
	time.Sleep(100 * time.Millisecond)
	colors, looks := stop()
	t.Logf("%d looks, colours %#x", looks, colors)
	if !slices.EqualFunc(colors, want, near) {
		t.Errorf("the screen showed %#x, want %#x", colors, want)
	}
}

// near reports whether two COLORREFs differ by 1 at most.
func near(a, b uint32) bool {
	for range 3 {
		if d := int(a&255) - int(b&255); d < -1 || d > 1 {
			return false
		}
		a, b = a>>8, b>>8
	}
	return true
}

// later makes the surface believe that time has passed.
func (w *filmWindow) later() {
	h := &w.hdr
	h.changed, h.lit, h.known = h.changed.Add(-hdrStay), h.lit.Add(-hdrFollow), h.known.Add(-h.look)
}

// wideFilm draws until the window has its layer.
func (w *filmWindow) wideFilm() {
	w.t.Helper()
	w.light.Store(&d3d11.Light{HDR: true, White: 80, Most: 640})
	w.chain.Rest()
	for late := time.Now().Add(20 * time.Second); !w.chain.layered; w.later() {
		if w.frame(true, blue); time.Now().After(late) {
			w.t.Fatalf("no layer: short is %v", w.chain.short)
		}
	}
}

func blue() gfx.Color { return gfx.RGB(10, 20, 200) }

// The layer follows the window's size, and the brightness that the user gives
// to white.
func TestWindowsHDRChanges(t *testing.T) {
	w := newFilmWindow(t)
	w.wideFilm()
	w.look("with HDR", true)
	for _, size := range []image.Point{{260, 160}, {180, 110}} {
		w.size = size
		_ = win32.SetWindowPos(w.hwnd, 0, 0, 0, int32(size.X), int32(size.Y), win32.SWP_NOMOVE|win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
		w.frame(true, blue)
		w.look("another size", true)
		w.frame(true, blue)
		w.look("the other picture of that size", true)
	}

	w.light.Store(&d3d11.Light{HDR: true, White: 40, Most: 640})
	for late := time.Now().Add(20 * time.Second); w.hdr.numbers.White != 0.5; time.Sleep(10 * time.Millisecond) {
		if w.frame(true, blue); time.Now().After(late) {
			t.Fatal("the window doesn't follow the brightness of white")
		}
	}
	// The screen of this test has no HDR, and its white is 80 cd/m² still. So
	// white is half as bright now, and the film, which is brighter than twice
	// white, is what white was.
	for late := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		got := w.pixels()
		white, film := got.Pix[15*got.Stride+4*(10+12*4+5)], got.Pix[40*got.Stride+4*(w.where().Min.X+20)]
		if white >= 186 && white <= 190 && film == 255 {
			break
		} else if time.Now().After(late) {
			t.Fatalf("white is %d, the film %d", white, film)
		}
	}

	// HDR is turned off: that can't wait for the end of a second.
	w.light.Store(&d3d11.Light{})
	w.hdr.changed = time.Now()
	for late := time.Now().Add(20 * time.Second); w.chain.over != nil; time.Sleep(10 * time.Millisecond) {
		if w.frame(true, blue); time.Now().After(late) {
			t.Fatal("the layer stays without HDR")
		}
	}
	w.look("HDR is off", true)

	w.wideFilm()
	w.look("HDR is on again", true)
	w.close()
	if w.chain.over != nil || w.chain.light != nil {
		t.Error("something is left after Close")
	}
}

// noWide is a card that has no memory for wide pictures.
type noWide struct{ windowsCard }

func (noWide) NewWideChain(uintptr, image.Point, func()) (device.WindowChain, error) {
	return nil, errors.New("no memory")
}

func TestWindowsHDRNoMemory(t *testing.T) {
	w := newFilmWindow(t)
	w.chain.card = noWide{w.chain.card}
	w.light.Store(&d3d11.Light{HDR: true, White: 80, Most: 640})
	for late := time.Now().Add(20 * time.Second); !w.chain.short; w.later() {
		if w.frame(true, blue); time.Now().After(late) {
			t.Fatal("nobody asked for a wide picture")
		}
	}
	w.frame(true, blue)
	w.look("without memory", true)
	if w.chain.over != nil || w.HDR() {
		t.Error("the window is a wide one")
	}
	w.surface.whole = false
	w.frame(false, blue)
	if w.chain.short {
		t.Error("the next film has no chance")
	}
}

// What is below the layer would be seen through a translucent window.
func TestWindowsHDRTranslucent(t *testing.T) {
	if c := (&windowsChain{card: noWide{}, windowsHDR: windowsHDR{clear: true}}); c.Headroom() != 0 || c.light != nil {
		t.Error("a translucent window has HDR")
	}
}

// Windows answers what is asked about the screen.
func TestScreenLight(t *testing.T) {
	var s d3d11.Screens
	defer s.Close()
	for range 2 {
		start := time.Now()
		l := s.Light(0)
		t.Logf("%+v in %v", l, time.Since(start))
		if l.HDR && (l.White < 80 || l.Most < l.White) {
			t.Error("no HDR screen is like that")
		}
	}
}
