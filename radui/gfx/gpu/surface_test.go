//go:build (linux && (amd64 || arm64)) || windows || (darwin && arm64)

package gpu

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device/devicetest"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/window"
)

// Tests of display and surface on the software driver, with chains whose
// pictures are ordinary textures.

// need is RADUI_GPU_TEST: need fails tests where there is nothing to draw
// with, other values are the name of a card to test.
var need = os.Getenv("RADUI_GPU_TEST")

// Each system's file has
//
//	openTest(name string, log func(mistake string)) (device.Device, error)
//
// which opens a software driver, or the card with that name if there is one,
// and tells log what the system's own checks find;
//
//	left(t *testing.T) int
//
// how many things still run or are open that belong to cards;
//
//	held(t *testing.T) int
//
// how many files, handles and the like this process has open; and
//
//	lose(t *testing.T, d device.Device)
//
// which has a card be lost.

// testCard is an open card that is counted.
type testCard struct {
	device.Device
	once sync.Once
	fate atomic.Pointer[error] // of the last frame, which Idle finds out
	lost atomic.Pointer[error]
	shut chan struct{} // closed with the card
	big  atomic.Int64  // what Grown returns
}

func (c *testCard) Grown() int64 { return c.big.Load() }

func (c *testCard) Idle() (bool, error) {
	if e := c.fate.Load(); e != nil {
		c.lost.Store(e)
		return true, *e
	}
	return c.Device.(interface{ Idle() (bool, error) }).Idle()
}

func (c *testCard) Err() error {
	if e := c.lost.Load(); e != nil {
		return *e
	}
	return c.Device.Err()
}

var testCards atomic.Int32

func (c *testCard) Close() {
	c.Device.Close()
	c.gone()
	close(c.shut)
}

// Lost is for cards that say when they are lost. The channel of others is only
// closed with the card.
func (c *testCard) Lost() <-chan struct{} {
	if l, ok := c.Device.(losable); ok {
		return l.Lost()
	}
	return c.shut
}

func (c *testCard) gone() { c.once.Do(func() { testCards.Add(-1) }) }

// software makes displays open what openTest does, and fails the test when
// mistakes are found.
func software(t *testing.T) {
	t.Helper()
	var mu sync.Mutex
	var log []string
	old := openCard
	openCard = func(uint64) (device.Device, error) {
		name := need
		if name == "need" {
			name = ""
		}
		d, err := openTest(name, func(s string) { mu.Lock(); log = append(log, s); mu.Unlock() })
		if err != nil {
			return nil, err
		}
		testCards.Add(1)
		return &testCard{Device: d, shut: make(chan struct{})}, nil
	}
	t.Cleanup(func() {
		openCard = old
		mu.Lock()
		defer mu.Unlock()
		for _, s := range log {
			t.Error(s)
		}
	})
}

// gone waits until no card is open.
func gone(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); testCards.Load() > 0 || left(t) > 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d cards are open, %d things left", testCards.Load(), left(t))
		}
	}
}

// kill has a card be lost.
func kill(t *testing.T, d device.Device) {
	t.Helper()
	c := d.(*testCard)
	lose(t, c.Device)
	c.gone()
	for end := time.Now().Add(10 * time.Second); d.Err() == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the card isn't lost")
		}
	}
}

// testPicture is a picture of a testChain, and where it differs from the
// last frame.
type testPicture struct {
	tex   device.Texture
	size  image.Point
	stale []bool
}

// testChain hands out ordinary textures in turn and brings them up to date
// by the same rule as a chain on Wayland: what changed since a picture was
// shown is copied into it.
type testChain struct {
	t           *testing.T
	card        device.Device
	ring        int
	translucent bool

	pictures []*testPicture
	turn     int
	damage   []image.Rectangle // of the last Copy
	wrote    []image.Rectangle // what the last Copy copied
	shown    *testPicture

	nextErr, attachErr error
	busy               bool // Next has no picture
	closed, renewed    int

	headroom float64
	wide     bool
	turns    int // how often wide changed
	rests    int
	plain    bool // wide pictures have the numbers of the canvas
	full     bool // there is no memory for a wide picture
}

// A testChain is a wideChain. Without a headroom it can't have wide pictures.
func (c *testChain) Headroom() float64 { return c.headroom }

func (c *testChain) SetWide(wide bool) { c.wide = wide; c.turns++ }

func (c *testChain) Rest() { c.rests++ }

func (c *testChain) Encoding() device.Encoding {
	if c.plain {
		return device.Encoding{}
	}
	return device.Encoding{Output: device.LinearSRGB, Curve: device.Gamma22, White: 1}
}

func (c *testChain) Next(size image.Point) (picture, error) {
	if c.closed > 0 {
		c.t.Error("Next after Close")
	}
	if c.nextErr != nil || c.busy {
		return nil, c.nextErr
	}
	if c.full && c.wide {
		c.headroom = 0
		return nil, nil
	}
	format := device.BGRA8
	if c.wide {
		format = device.RGBA16F
	}
	if len(c.pictures) > 0 && (c.pictures[0].size != size || c.pictures[0].tex.Format() != format) {
		c.free()
	}
	for len(c.pictures) <= c.turn {
		tex, err := c.card.NewTexture(format, size.X, size.Y, true)
		if err != nil {
			return nil, err
		}
		p := &testPicture{tex: tex, size: size, stale: make([]bool, size.X*size.Y)}
		for i := range p.stale {
			p.stale[i] = true
		}
		c.pictures = append(c.pictures, p)
	}
	return c.pictures[c.turn], nil
}

func (c *testChain) picture(p picture) *testPicture {
	q, _ := p.(*testPicture)
	if !slices.Contains(c.pictures, q) {
		c.t.Fatal("a picture that isn't the chain's")
	}
	return q
}

func (c *testChain) Copy(f *device.Frame, to picture, damage []image.Rectangle, parts ...device.Part) {
	c.damage = append([]image.Rectangle{}, damage...)
	c.wrote = nil
	for _, q := range c.pictures {
		for _, r := range damage {
			r = r.Intersect(image.Rectangle{Max: q.size})
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := r.Min.X; x < r.Max.X; x++ {
					q.stale[y*q.size.X+x] = true
				}
			}
		}
	}
	p := c.picture(to)
	covered := 0
	for _, x := range parts {
		by := x.At.Sub(x.From.Min)
		dst := x.From.Add(by)
		if x.From.Empty() {
			continue
		}
		if !x.From.In(image.Rectangle{Max: x.Texture.Size()}) || !dst.In(image.Rectangle{Max: p.size}) {
			c.t.Fatalf("part %v of a texture of %v at %v in a picture of %v", x.From, x.Texture.Size(), x.At, p.size)
		}
		covered += dst.Dx() * dst.Dy()
		for y := dst.Min.Y; y < dst.Max.Y; y++ {
			for x0 := dst.Min.X; x0 < dst.Max.X; {
				if !p.stale[y*p.size.X+x0] {
					x0++
					continue
				}
				x1 := x0
				for x1 < dst.Max.X && p.stale[y*p.size.X+x1] {
					x1++
				}
				run := image.Rect(x0, y, x1, y+1)
				f.Copy(p.tex, run.Min, x.Texture, run.Sub(by))
				c.wrote = append(c.wrote, run)
				x0 = x1
			}
		}
	}
	if len(parts) > 0 && covered != p.size.X*p.size.Y {
		c.t.Errorf("the parts have %d pixels, the picture %d", covered, p.size.X*p.size.Y)
	}
}

func (c *testChain) Show(p picture, t device.Ticket) error {
	if c.attachErr != nil {
		return c.attachErr
	}
	if !t.Wait(10 * time.Second) {
		c.t.Error("the frame wasn't drawn")
	}
	q := c.picture(p)
	clear(q.stale)
	c.shown = q
	c.turn = (c.turn + 1) % c.ring
	return nil
}

func (c *testChain) Renew(card device.Device) {
	c.free()
	c.card = card
	c.renewed++
}

func (c *testChain) free() {
	for _, q := range c.pictures {
		q.tex.Free()
	}
	c.pictures, c.turn, c.shown = nil, 0, nil
}

func (c *testChain) Close() {
	c.closed++
	c.free()
}

// read returns the pixels of the picture shown last.
func (c *testChain) read() *gfx.Surface {
	c.t.Helper()
	if c.shown == nil {
		c.t.Fatal("nothing was shown")
	}
	z := c.shown.size
	s := gfx.NewSurface(z.X, z.Y)
	if c.shown.tex.Format() == device.RGBA16F {
		for i, v := range c.floats() {
			s.Pix[i] = byte(min(max(v, 0), 255) + 0.5)
		}
		return s
	}
	if err := c.card.Read(c.shown.tex, image.Rectangle{Max: z}, s.Pix, s.Stride); err != nil {
		c.t.Fatal(err)
	}
	return s
}

// floats returns what a screen shows for a wide picture, in the order and the
// units of a Surface. White has 255, and what is brighter more.
func (c *testChain) floats() []float64 {
	c.t.Helper()
	z := c.shown.size
	b := make([]byte, z.X*z.Y*8)
	if err := c.card.Read(c.shown.tex, image.Rectangle{Max: z}, b, z.X*8); err != nil {
		c.t.Fatal(err)
	}
	v := devicetest.Floats(b)
	for i := 0; i < len(v); i += 4 {
		a := v[i+3]
		if a == 0 {
			continue
		}
		rgb := devicetest.Shown(c.Encoding(), []float64{v[i] / a, v[i+1] / a, v[i+2] / a})
		v[i], v[i+1], v[i+2], v[i+3] = rgb[2]*a, rgb[1]*a, rgb[0]*a, 255*a
	}
	return v
}

type testScreen struct {
	t      *testing.T
	ring   int
	err    error // of NewChain
	chains []*testChain
	moved  uint64 // the compositor uses another card
	closed int
}

func (s *testScreen) Card() (uint64, error) { return 1 + s.moved, nil }
func (s *testScreen) Close()                { s.closed++ }

func (s *testScreen) newChain(card device.Device, translucent bool) (chain, error) {
	if s.err != nil {
		return nil, s.err
	}
	c := &testChain{t: s.t, card: card, ring: s.ring, translucent: translucent}
	s.chains = append(s.chains, c)
	return c, nil
}

// newWindow is NewWindow of a system's display.
func (f *fixture) newWindow(o render.WindowOptions) (render.Window, error) {
	return f.d.newWindow(o, func(card device.Device) (chain, error) { return f.sc.newChain(card, o.Translucent || o.Decorated) })
}

// opens returns how often the display's card was opened.
func (d *display) opens() int {
	d.cards.mu.Lock()
	defer d.cards.mu.Unlock()
	if s := d.cards.slots[d.number]; s != nil {
		return s.opens
	}
	return 0
}

type fixture struct {
	t     *testing.T
	d     *display
	sc    *testScreen
	woken chan struct{}
}

func newFixture(t *testing.T, ring int) *fixture {
	t.Helper()
	software(t)
	f := &fixture{t: t, sc: &testScreen{t: t, ring: ring}, woken: make(chan struct{}, 16)}
	f.d = &display{cards: newCards(), cacheBytes: 16 << 20, show: f.sc, wake: func() {
		select {
		case f.woken <- struct{}{}:
		default:
		}
	}}
	t.Cleanup(func() {
		f.d.Close()
		gone(t)
	})
	return f
}

// window waits for the card and returns a surface of the display.
func (f *fixture) window(o render.WindowOptions) *surface {
	f.t.Helper()
	for {
		w, err := f.newWindow(o)
		if err != nil {
			if need == "" && f.d.engine == nil && f.d.opens() == 0 { // none was ever opened
				f.t.Skip(err)
			}
			f.t.Fatal(err)
		}
		if w != nil {
			return w.(*surface)
		}
		f.wait()
	}
}

// wait waits until the display is woken because the card is open or can't be.
// It is also woken when a card is lost.
func (f *fixture) wait() {
	f.t.Helper()
	for late := time.After(30 * time.Second); ; {
		select {
		case <-f.woken:
		case <-late:
			f.t.Fatal("the card wasn't opened")
		}
		if f.d.opening == nil {
			return
		}
		if c, err := f.d.cards.opened(f.d.opening); c != nil || err != nil {
			return
		}
	}
}

// last is the chain of the latest window.
func (f *fixture) last() *testChain { return f.sc.chains[len(f.sc.chains)-1] }

// begin starts a frame once the window is ready for one, as an app does: a
// slow card is still busy with the frames so far.
func begin(t *testing.T, s *surface, size image.Point, content image.Rectangle) render.Canvas {
	t.Helper()
	ok, err := s.Ready(size)
	for end := time.Now().Add(10 * time.Second); !ok && err == nil && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
		ok, err = s.Ready(size)
	}
	if !ok || err != nil {
		t.Fatalf("Ready = %v, %v", ok, err)
	}
	c, err := s.Begin(size, content)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func end(t *testing.T, s *surface, damage []image.Rectangle, border *gfx.Surface) {
	t.Helper()
	if err := s.End(damage, border); err != nil {
		t.Fatal(err)
	}
}

// pattern is a picture whose every pixel differs from its neighbours.
func pattern(w, h int, seed uint64) *gfx.Surface {
	s := gfx.NewSurface(w, h)
	r := rand.New(rand.NewPCG(seed, 1))
	for i := 0; i < len(s.Pix); i += 4 {
		s.Pix[i], s.Pix[i+1], s.Pix[i+2], s.Pix[i+3] = byte(r.IntN(256)), byte(r.IntN(256)), byte(r.IntN(256)), 255
	}
	return s
}

// composed is what a buffer of size should show: content at its place and
// the border around it.
func composed(size image.Point, at image.Rectangle, content, border *gfx.Surface) *gfx.Surface {
	s := gfx.NewSurface(size.X, size.Y)
	if border != nil {
		s.CopyFrom(border, 0, 0, size.X, size.Y, 0, 0)
	}
	s.CopyFrom(content, 0, 0, at.Dx(), at.Dy(), at.Min.X, at.Min.Y)
	return s
}

// same compares two pictures pixel for pixel.
func same(t *testing.T, what string, got, want *gfx.Surface) {
	t.Helper()
	if got.W != want.W || got.H != want.H {
		t.Fatalf("%s: %dx%d, want %dx%d", what, got.W, got.H, want.W, want.H)
	}
	n := 0
	first := ""
	for y := range want.H {
		g, w := got.Pix[y*got.Stride:][:4*want.W], want.Pix[y*want.Stride:][:4*want.W]
		if bytes.Equal(g, w) {
			continue
		}
		for x := range want.W {
			if !bytes.Equal(g[4*x:4*x+4], w[4*x:4*x+4]) {
				if n++; n == 1 {
					first = fmt.Sprintf("(%d,%d): %v, want %v", x, y, g[4*x:4*x+4], w[4*x:4*x+4])
				}
			}
		}
	}
	if n > 0 {
		t.Errorf("%s: %d pixels differ, first %s", what, n, first)
	}
}

// draw fills random opaque rectangles on the canvases, the same on each,
// and returns them.
func draw(r *rand.Rand, size image.Point, n int, cs ...gfx.Canvas) []image.Rectangle {
	var out []image.Rectangle
	for range n {
		x, y := r.IntN(size.X), r.IntN(size.Y)
		q := image.Rect(x, y, x+1+r.IntN(size.X/2+1), y+1+r.IntN(size.Y/2+1)).Intersect(image.Rectangle{Max: size})
		col := gfx.RGB(uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256)))
		for _, c := range cs {
			c.FillRect(gfx.Rect{X: float64(q.Min.X), Y: float64(q.Min.Y), W: float64(q.Dx()), H: float64(q.Dy())}, col)
		}
		out = append(out, q)
	}
	return out
}

// The content goes to its place in the buffer, and the border around it.
func TestSurfaceBorder(t *testing.T) {
	f := newFixture(t, 1)
	s := f.window(render.WindowOptions{Decorated: true})
	defer s.Close()
	if !f.last().translucent {
		t.Error("a window with a border needs see-through pictures")
	}
	size, at := image.Pt(64, 50), image.Rect(6, 11, 56, 44)
	border := pattern(size.X, size.Y, 1)
	want := gfx.NewSurface(at.Dx(), at.Dy())
	c := begin(t, s, size, at)
	r := rand.New(rand.NewPCG(1, 2))
	c.Clear(gfx.RGB(10, 20, 30))
	want.Clear(gfx.RGB(10, 20, 30))
	draw(r, at.Size(), 12, c, want)
	end(t, s, nil, border)
	same(t, "first frame", f.last().read(), composed(size, at, want, border))

	// A new border with a little damage: all of it goes into the picture.
	border2 := pattern(size.X, size.Y, 2)
	c = begin(t, s, size, at)
	end(t, s, []image.Rectangle{image.Rect(0, 0, 1, 1)}, border2)
	same(t, "new border", f.last().read(), composed(size, at, want, border2))

	// Without a new one the last stays.
	c = begin(t, s, size, at)
	got := draw(r, at.Size(), 3, c, want)
	end(t, s, got, nil)
	same(t, "no new border", f.last().read(), composed(size, at, want, border2))
}

// Round corners are cut out of what is shown, and only once.
func TestSurfaceCorners(t *testing.T) {
	f := newFixture(t, 2)
	s := f.window(render.WindowOptions{Decorated: true})
	defer s.Close()
	size := image.Pt(80, 60)
	at := image.Rectangle{Max: size}
	c := render.Corner{At: image.Pt(72, 52), Cut: &gfx.Mask{Pix: make([]uint8, 64), Stride: 8, W: 8, H: 8}, Under: gfx.NewSurface(8, 8)}
	for i := range c.Cut.Pix {
		c.Cut.Pix[i] = 255
	}
	c.Under.Clear(gfx.RGBA(0, 0, 0, 90))
	s.SetCorners([]render.Corner{c})
	blue := gfx.RGB(10, 20, 200)
	want := gfx.NewSurface(size.X, size.Y)
	want.Clear(blue)
	want.CopyFrom(c.Under, 0, 0, 8, 8, 72, 52)
	begin(t, s, size, at).Clear(blue)
	end(t, s, nil, nil)
	same(t, "first frame", f.last().read(), want)
	for range 3 {
		b := begin(t, s, size, at)
		if !b.Kept() {
			t.Fatal("the canvas lost its pixels")
		}
		end(t, s, []image.Rectangle{image.Rect(60, 40, 80, 60)}, nil)
		same(t, "next frame", f.last().read(), want)
	}
	s.SetCorners(nil)
	begin(t, s, size, at)
	end(t, s, nil, nil)
	want.Clear(blue)
	same(t, "square", f.last().read(), want)
}

// Only what the damage names is copied into a picture that has the last
// frame, and damage outside the content is cut off.
func TestSurfaceDamage(t *testing.T) {
	f := newFixture(t, 1)
	s := f.window(render.WindowOptions{Decorated: true})
	defer s.Close()
	size, at := image.Pt(40, 40), image.Rect(4, 8, 36, 36)
	border := pattern(size.X, size.Y, 3)
	c := begin(t, s, size, at)
	c.Clear(gfx.RGB(1, 2, 3))
	end(t, s, nil, border)

	// The whole canvas changes but the damage names two rectangles, one
	// that reaches out of the content on the right and below.
	c = begin(t, s, size, at)
	if !c.Kept() {
		t.Fatal("not kept")
	}
	c.Clear(gfx.RGB(200, 100, 50))
	damage := []image.Rectangle{image.Rect(1, 1, 5, 4), image.Rect(30, 20, 90, 90)}
	end(t, s, damage, nil)
	old := gfx.NewSurface(at.Dx(), at.Dy())
	old.Clear(gfx.RGB(1, 2, 3))
	want := composed(size, at, old, border)
	new_ := gfx.NewSurface(at.Dx(), at.Dy())
	new_.Clear(gfx.RGB(200, 100, 50))
	for _, r := range []image.Rectangle{image.Rect(1, 1, 5, 4), image.Rect(30, 20, 32, 28)} {
		want.CopyFrom(new_, r.Min.X, r.Min.Y, r.Dx(), r.Dy(), at.Min.X+r.Min.X, at.Min.Y+r.Min.Y)
	}
	same(t, "damage", f.last().read(), want)

	// Nothing changed: nothing is copied.
	begin(t, s, size, at)
	end(t, s, []image.Rectangle{}, nil)
	if w := f.last().wrote; len(w) != 0 {
		t.Errorf("copied %v for no damage", w)
	}
	same(t, "no damage", f.last().read(), want)

	// Without damage everything is.
	begin(t, s, size, at)
	end(t, s, nil, nil)
	same(t, "all", f.last().read(), composed(size, at, new_, border))
}

// Pictures that were out of use catch up with what changed since they were
// shown: every frame shows all of it.
func TestSurfaceStalePictures(t *testing.T) {
	for _, ring := range []int{2, 3} {
		t.Run(strconv.Itoa(ring), func(t *testing.T) {
			f := newFixture(t, ring)
			s := f.window(render.WindowOptions{Decorated: true})
			defer s.Close()
			size, at := image.Pt(56, 48), image.Rect(3, 9, 50, 45)
			border := pattern(size.X, size.Y, 4)
			want := gfx.NewSurface(at.Dx(), at.Dy())
			r := rand.New(rand.NewPCG(uint64(ring), 5))
			for i := range 24 {
				c := begin(t, s, size, at)
				var damage []image.Rectangle
				var newBorder *gfx.Surface
				switch {
				case !c.Kept():
					c.Clear(gfx.RGB(uint8(i), 40, 60))
					want.Clear(gfx.RGB(uint8(i), 40, 60))
					draw(r, at.Size(), 4, c, want)
					newBorder = border
				case i%7 == 3:
					damage = []image.Rectangle{}
				default:
					damage = draw(r, at.Size(), 1+r.IntN(3), c, want)
				}
				if i == 11 {
					border = pattern(size.X, size.Y, 6)
					newBorder = border
				}
				if i == 15 { // a frame that isn't shown
					draw(r, at.Size(), 2, c, want)
					s.Drop()
					continue
				}
				if i == 16 && c.Kept() {
					t.Fatal("kept after a frame that was dropped")
				}
				end(t, s, damage, newBorder)
				same(t, fmt.Sprint("frame ", i), f.last().read(), composed(size, at, want, border))
				if t.Failed() {
					return
				}
			}
		})
	}
}

// A content of a new size, or one that moves, makes a frame that must be
// drawn all over.
func TestSurfaceResize(t *testing.T) {
	f := newFixture(t, 2)
	s := f.window(render.WindowOptions{Decorated: true})
	defer s.Close()
	r := rand.New(rand.NewPCG(7, 8))
	steps := []struct {
		size    image.Point
		content image.Rectangle
		kept    bool
	}{
		{image.Pt(40, 40), image.Rect(4, 8, 36, 36), false},
		{image.Pt(40, 40), image.Rect(4, 8, 36, 36), true},
		{image.Pt(80, 70), image.Rect(4, 8, 76, 66), false},  // grown
		{image.Pt(80, 70), image.Rect(4, 8, 76, 66), true},   //
		{image.Pt(80, 70), image.Rect(0, 0, 72, 58), false},  // moved
		{image.Pt(80, 70), image.Rect(0, 0, 80, 70), false},  // the content grown
		{image.Pt(84, 74), image.Rect(0, 0, 80, 70), true},   // only the buffer: the content is as it was
		{image.Pt(30, 30), image.Rect(2, 2, 28, 28), false},  // shrunk
		{image.Pt(30, 30), image.Rect(2, 2, 28, 28), true},   //
		{image.Pt(31, 30), image.Rect(2, 2, 29, 28), false},  // by one
		{image.Pt(31, 30), image.Rect(2, 2, 29, 28), true},   //
		{image.Pt(33, 33), image.Rect(0, 0, 33, 33), false},  //
		{image.Pt(33, 33), image.Rect(0, 0, 33, 33), true},   //
		{image.Pt(100, 60), image.Rect(5, 9, 95, 55), false}, //
	}
	var border *gfx.Surface
	var want *gfx.Surface
	var last image.Point
	var lastAt image.Rectangle
	for i, st := range steps {
		c := begin(t, s, st.size, st.content)
		if c.Kept() != st.kept {
			t.Errorf("step %d: Kept = %v", i, c.Kept())
		}
		var damage []image.Rectangle
		var b *gfx.Surface
		if st.size != last || st.content != lastAt {
			border = pattern(st.size.X, st.size.Y, uint64(i))
			b = border // a window passes a new one then
		}
		if !c.Kept() {
			want = gfx.NewSurface(st.content.Dx(), st.content.Dy())
			c.Clear(gfx.RGB(50, uint8(i), 90))
			want.Clear(gfx.RGB(50, uint8(i), 90))
			draw(r, st.content.Size(), 5, c, want)
		} else {
			damage = draw(r, st.content.Size(), 2, c, want)
		}
		end(t, s, damage, b)
		same(t, fmt.Sprint("step ", i), f.last().read(), composed(st.size, st.content, want, border))
		last, lastAt = st.size, st.content
	}
}

// Kept is false after a frame that failed, and the next one brings the
// picture up to date.
func TestSurfaceError(t *testing.T) {
	f := newFixture(t, 1)
	s := f.window(render.WindowOptions{})
	defer s.Close()
	if f.last().translucent {
		t.Error("see-through pictures for an opaque window without a border")
	}
	size := image.Pt(24, 20)
	at := image.Rectangle{Max: size}
	c := begin(t, s, size, at)
	c.Clear(gfx.RGB(1, 2, 3))
	end(t, s, nil, nil)
	boom := errors.New("boom")
	f.last().attachErr = boom
	c = begin(t, s, size, at)
	c.Clear(gfx.RGB(4, 5, 6))
	if err := s.End(nil, nil); !errors.Is(err, boom) {
		t.Fatalf("End = %v", err)
	}
	f.last().attachErr = nil
	c = begin(t, s, size, at)
	if c.Kept() {
		t.Error("kept after a frame that failed")
	}
	c.Clear(gfx.RGB(7, 8, 9))
	end(t, s, []image.Rectangle{}, nil) // no matter what the app says
	want := gfx.NewSurface(size.X, size.Y)
	want.Clear(gfx.RGB(7, 8, 9))
	same(t, "after the error", f.last().read(), want)
}

// Errors of the chain: what can't work is marked as such.
func TestSurfaceChainErrors(t *testing.T) {
	f := newFixture(t, 1)
	s := f.window(render.WindowOptions{})
	size := image.Pt(16, 16)
	at := image.Rectangle{Max: size}
	c := f.last()
	c.busy = true
	if ok, err := s.Ready(size); ok || err != nil {
		t.Errorf("Ready = %v, %v with no picture free", ok, err)
	}
	if _, err := s.Begin(size, at); err == nil {
		t.Error("Begin without a picture")
	}
	c.busy = false
	for _, e := range []error{fmt.Errorf("%w: it refused", render.ErrUnsupported), errors.New("other")} {
		c.nextErr = e
		unsup := errors.Is(e, render.ErrUnsupported)
		if _, err := s.Ready(size); !errors.Is(err, e) || errors.Is(err, render.ErrUnsupported) != unsup {
			t.Errorf("Ready = %v", err)
		}
		if _, err := s.Begin(size, at); !errors.Is(err, e) || errors.Is(err, render.ErrUnsupported) != unsup {
			t.Errorf("Begin = %v", err)
		}
		f.sc.err = e
		if w, err := f.newWindow(render.WindowOptions{}); w != nil || !errors.Is(err, e) || errors.Is(err, render.ErrUnsupported) != unsup {
			t.Errorf("NewWindow = %v, %v", w, err)
		}
		f.sc.err = nil
	}
	if n := s.users; n != 2 {
		t.Errorf("%d users after windows that weren't made, want 2", n)
	}
	s.Close()
	f.d.Close()
}

// A window takes LCD text also if it can be seen through: the canvas knows
// where it can't.
func TestSurfaceLCDText(t *testing.T) {
	f := newFixture(t, 1)
	for _, translucent := range []bool{false, true} {
		s := f.window(render.WindowOptions{Translucent: translucent})
		c := begin(t, s, image.Pt(8, 8), image.Rect(0, 0, 8, 8))
		if want := s.card.Info().DualSource; c.LCDText() != want {
			t.Errorf("translucent %v: LCDText = %v", translucent, c.LCDText())
		}
		end(t, s, nil, nil)
		if f.last().translucent != translucent {
			t.Errorf("chain translucent = %v, want %v", f.last().translucent, translucent)
		}
		s.Close()
	}
}

// Close with a frame open drops it, and closes the chain and the textures.
func TestSurfaceCloseInFrame(t *testing.T) {
	f := newFixture(t, 1)
	s := f.window(render.WindowOptions{Decorated: true})
	c := begin(t, s, image.Pt(20, 20), image.Rect(2, 2, 18, 18))
	end(t, s, nil, pattern(20, 20, 1))
	c = begin(t, s, image.Pt(20, 20), image.Rect(2, 2, 18, 18))
	c.Clear(gfx.RGB(1, 1, 1))
	s.Close()
	if f.last().closed != 1 {
		t.Errorf("the chain was closed %d times", f.last().closed)
	}
	f.d.Close()
}

// The card is opened in the background: no window until it is there, and
// the connection is woken then.
func TestDisplayOpening(t *testing.T) {
	f := newFixture(t, 1)
	w, err := f.newWindow(render.WindowOptions{})
	if w != nil || err != nil {
		t.Fatalf("NewWindow = %v, %v while the card opens", w, err)
	}
	if f.d.Card().Name != "" {
		t.Errorf("Card = %q while opening", f.d.Card())
	}
	s := f.window(render.WindowOptions{})
	if f.d.Card().Name == "" {
		t.Error("no name of the card")
	}
	if f.d.opens() != 1 {
		t.Errorf("opened %d times", f.d.opens())
	}
	s.Close()
	f.d.Close()
}

// The display and each window use the card, which closes with the last.
func TestDisplayUsers(t *testing.T) {
	for _, displayFirst := range []bool{true, false} {
		f := newFixture(t, 1)
		a := f.window(render.WindowOptions{})
		b := f.window(render.WindowOptions{})
		e := f.d.engine
		if e.users != 3 || a.engine != e || b.engine != e {
			t.Fatalf("%d users", e.users)
		}
		if n := testCards.Load(); n != 1 {
			t.Fatalf("%d cards for one display", n)
		}
		card := e.card
		a.Close()
		if e.users != 2 || card.Err() != nil {
			t.Fatalf("%d users, %v", e.users, card.Err())
		}
		if displayFirst {
			f.d.Close()
			if e.users != 1 || card.Err() != nil {
				t.Fatalf("%d users, %v", e.users, card.Err())
			}
			// The window that is left still draws.
			c := begin(t, b, image.Pt(8, 8), image.Rect(0, 0, 8, 8))
			c.Clear(gfx.RGB(1, 2, 3))
			end(t, b, nil, nil)
			b.Close()
		} else {
			b.Close()
			if e.users != 1 || card.Err() != nil {
				t.Fatalf("%d users, %v", e.users, card.Err())
			}
			f.d.Close()
		}
		if e.users != 0 {
			t.Errorf("%d users", e.users)
		}
		gone(t) // it closes in the background
		if w, err := f.newWindow(render.WindowOptions{}); w != nil || err == nil {
			t.Errorf("NewWindow after Close = %v, %v", w, err)
		}
	}
}

// A connection that closes while the card opens closes the card too.
func TestDisplayCloseWhileOpening(t *testing.T) {
	f := newFixture(t, 1)
	if w, err := f.newWindow(render.WindowOptions{}); w != nil || err != nil {
		t.Fatalf("NewWindow = %v, %v", w, err)
	}
	f.d.Close()
	for opening := true; opening; time.Sleep(time.Millisecond) {
		f.d.cards.mu.Lock()
		opening = f.d.cards.slots[1].opening != nil
		f.d.cards.mu.Unlock()
	}
	gone(t)
}

// A lost card is opened again a few times; then it is left alone for a while.
func TestDisplayLostCard(t *testing.T) {
	f := newFixture(t, 1)
	defer f.d.Close()
	size, at := image.Pt(16, 16), image.Rect(0, 0, 16, 16)
	for i := range reopenings + 1 {
		s := f.window(render.WindowOptions{})
		if f.d.opens() != i+1 {
			t.Fatalf("opened %d times, want %d", f.d.opens(), i+1)
		}
		c := begin(t, s, size, at)
		c.Clear(gfx.RGB(uint8(i), 2, 3))
		end(t, s, nil, nil)
		if i%2 == 0 {
			// Lost between Begin and End.
			c = begin(t, s, size, at)
			c.Clear(gfx.RGB(4, 5, 6))
			kill(t, s.card.Device)
			if err := s.End(nil, nil); err == nil {
				t.Error("End on a lost card")
			}
		} else {
			kill(t, s.card.Device)
		}
		if ok, err := s.Ready(size); ok || err == nil {
			t.Errorf("Ready = %v, %v on a lost card", ok, err)
		}
		s.Close()
		gone(t)
	}
	for range 2 {
		w, err := f.newWindow(render.WindowOptions{})
		if w != nil || err == nil || errors.Is(err, render.ErrUnsupported) || !strings.Contains(err.Error(), "lost too often") {
			t.Fatalf("NewWindow = %v, %v", w, err)
		}
	}
	if f.d.opens() != reopenings+1 {
		t.Errorf("opened %d times", f.d.opens())
	}
}

// A card that is lost while windows share it.
func TestDisplayLostCardTwoWindows(t *testing.T) {
	f := newFixture(t, 1)
	a := f.window(render.WindowOptions{})
	b := f.window(render.WindowOptions{})
	old := a.engine
	kill(t, old.card.Device)
	n := f.window(render.WindowOptions{}) // opens another
	if n.engine == old || f.d.engine != n.engine {
		t.Fatal("the lost engine is still used")
	}
	if old.users != 2 {
		t.Errorf("%d users of the old engine, want the two windows", old.users)
	}
	a.Close()
	b.Close()
	if old.users != 0 {
		t.Errorf("%d users of the old engine", old.users)
	}
	n.Close()
	f.d.Close()
	gone(t)
}

func TestNewOptions(t *testing.T) {
	if n := New(nil).cacheBytes; n != 256<<20 {
		t.Errorf("cache of %d bytes", n)
	}
	if n := New(&Options{CacheBytes: 1000}).cacheBytes; n != 1000 {
		t.Errorf("cache of %d bytes", n)
	}
}

// A caller that still holds the canvas when the window closes, such as a
// Root whose widget closes the window from Paint, must draw nothing, as on
// a Framebuffer (#158), and not crash.
func TestCanvasAfterFrame(t *testing.T) {
	f := newFixture(t, 1)
	for _, how := range []string{"Close", "End", "Drop"} {
		s := f.window(render.WindowOptions{})
		c := begin(t, s, image.Pt(20, 20), image.Rect(0, 0, 20, 20))
		c.Clear(gfx.RGB(1, 1, 1))
		switch how {
		case "Close":
			s.Close()
		case "End":
			end(t, s, nil, nil)
		case "Drop":
			s.Drop()
		}
		c.FillRect(gfx.Rect{W: 5, H: 5}, gfx.RGB(9, 9, 9))
		c.DrawShadow(new(gfx.Path).Circle(9, 9, 5), gfx.Pt(1, 1), 4, gfx.RGB(9, 9, 9))
		c.SaveLayer(0.5, gfx.SrcOver)
		c.Restore()
		if how != "Close" {
			s.Close()
		}
	}
}

// An app that chooses its renderer at run time may pass a nil *Renderer.
func TestNilRenderer(t *testing.T) {
	var g *Renderer
	if o := (window.Options{Renderer: g}); o.Renderer.WindowRenderer() != nil {
		t.Error("it isn't the CPU renderer")
	}
}

// When the compositor changes to another card, its chains fail, and the
// windows change to that card too.
func TestDisplayOtherCard(t *testing.T) {
	for _, moved := range []uint64{0, 1} {
		t.Run(fmt.Sprint(moved), func(t *testing.T) {
			f := newFixture(t, 1)
			s := f.window(render.WindowOptions{})
			size := image.Pt(20, 20)
			begin(t, s, size, image.Rectangle{Max: size})
			end(t, s, nil, nil)
			first := f.d.engine
			f.sc.moved = moved
			f.last().nextErr = render.ErrUnsupported
			if _, err := s.Ready(size); err == nil || errors.Is(err, render.ErrUnsupported) {
				t.Fatalf("Ready: %v, want an error that isn't for good", err)
			}
			s.Close()
			s = f.window(render.WindowOptions{})
			if same := f.d.engine == first; same != (moved == 0) {
				t.Errorf("moved %d: the same card is open: %v", moved, same)
			}
			// It is for good if no window has worked with this card.
			f.last().nextErr = render.ErrUnsupported
			if _, err := s.Ready(size); err == nil || errors.Is(err, render.ErrUnsupported) != (moved == 1) {
				t.Errorf("Ready: %v", err)
			}
			s.Close()
		})
	}
}
