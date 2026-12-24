//go:build linux && (amd64 || arm64)

package paint

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
)

// RADUI_GPU_TEST is as in the tests of package vulkan.
var need = os.Getenv("RADUI_GPU_TEST")

func open(t testing.TB) device.Device {
	t.Helper()
	if tt, ok := t.(*testing.T); ok {
		if _, err := os.Stat("/usr/share/vulkan/explicit_layer.d/VkLayer_khronos_validation.json"); err == nil {
			tt.Setenv("VK_INSTANCE_LAYERS", "VK_LAYER_KHRONOS_validation")
			tt.Setenv("VK_LAYER_ENABLES", "VK_VALIDATION_FEATURE_ENABLE_SYNCHRONIZATION_VALIDATION_EXT")
		}
	}
	o := vulkan.Options{Software: true}
	if need != "need" {
		o.Name = need
	}
	var mu sync.Mutex
	var log []string
	o.Log = func(s string) { mu.Lock(); log = append(log, s); mu.Unlock() }
	d, err := vulkan.Open(o)
	if err != nil {
		if need != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	t.Cleanup(func() {
		d.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, s := range log {
			if strings.Contains(s, "VUID") || strings.Contains(s, "Validation") {
				t.Error(s)
			}
		}
	})
	return d
}

func newCanvas(t testing.TB, p *Painter, w, h int) *Canvas {
	t.Helper()
	c, err := p.NewCanvas(w, h)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func begin(t testing.TB, c *Canvas) {
	t.Helper()
	if err := c.Begin(); err != nil {
		t.Fatal(err)
	}
}

func end(t testing.TB, c *Canvas) {
	t.Helper()
	if _, err := c.End(nil); err != nil {
		t.Fatal(err)
	}
}

func read(t testing.TB, c *Canvas) *gfx.Surface {
	t.Helper()
	s := gfx.NewSurface(c.size.X, c.size.Y)
	if err := c.p.dev.Read(c.Texture(), image.Rectangle{Max: c.size}, s.Pix, s.Stride); err != nil {
		t.Fatal(err)
	}
	return s
}

// difference counts the pixels that are off by more than limit, and says
// where the worst one is.
func difference(got, want *gfx.Surface, limit int) (n int, worst string) {
	most := 0
	for y := range want.H {
		for x := range want.W {
			i := y*want.Stride + x*4
			off := 0
			for k := range 4 {
				off = max(off, int(got.Pix[i+k])-int(want.Pix[i+k]), int(want.Pix[i+k])-int(got.Pix[i+k]))
			}
			if off > limit {
				n++
			}
			if off > most {
				most = off
				worst = fmt.Sprintf("off by %d at (%d,%d): %v, want %v", off, x, y, got.Pix[i:i+4], want.Pix[i:i+4])
			}
		}
	}
	return n, worst
}

type gen struct {
	*rand.Rand
	w, h    float64
	images  []*gfx.Surface
	masks   []*gfx.Mask
	effects bool
}

func newGen(seed uint64, w, h int) *gen {
	g := &gen{Rand: rand.New(rand.NewPCG(seed, 7)), w: float64(w), h: float64(h)}
	for _, z := range [][2]int{{1, 1}, {7, 5}, {40, 30}, {64, 100}} {
		s := gfx.NewSurface(z[0], z[1])
		for y := range z[1] {
			for x := range z[0] {
				s.Set(x, y, g.color())
			}
		}
		g.images = append(g.images, s)
		m := &gfx.Mask{Pix: make([]uint8, (z[0]+3)*z[1]), Stride: z[0] + 3, W: z[0], H: z[1], X: g.IntN(9) - 4, Y: -g.IntN(9)}
		for i := range m.Pix {
			m.Pix[i] = uint8(g.IntN(3) * g.IntN(128))
		}
		g.masks = append(g.masks, m)
	}
	return g
}

func (g *gen) color() gfx.Color {
	c := gfx.RGBA(uint8(g.Uint32()), uint8(g.Uint32()), uint8(g.Uint32()), uint8(g.Uint32()))
	if g.IntN(3) == 0 {
		c.A = 255
	}
	return c
}

func (g *gen) point() gfx.Point {
	return gfx.Pt(g.Float64()*g.w*1.4-g.w*0.2, g.Float64()*g.h*1.4-g.h*0.2)
}

func (g *gen) rect() gfx.Rect {
	a, b := g.point(), g.point()
	r := gfx.Rect{X: min(a.X, b.X), Y: min(a.Y, b.Y), W: math.Abs(a.X - b.X), H: math.Abs(a.Y - b.Y)}
	if g.IntN(2) == 0 {
		r = gfx.Rect{X: math.Round(r.X), Y: math.Round(r.Y), W: math.Ceil(r.W), H: math.Ceil(r.H)}
	}
	return r
}

func (g *gen) path() *gfx.Path {
	p := new(gfx.Path)
	switch g.IntN(4) {
	case 0:
		r := g.rect()
		p.RoundRect(r, g.Float64()*20)
	case 1:
		c := g.point()
		p.Circle(c.X, c.Y, g.Float64()*g.h/2)
	default:
		a := g.point()
		p.MoveTo(a.X, a.Y)
		for range 2 + g.IntN(6) {
			a, b, c := g.point(), g.point(), g.point()
			if g.IntN(2) == 0 {
				p.LineTo(a.X, a.Y)
			} else {
				p.CubicTo(a.X, a.Y, b.X, b.Y, c.X, c.Y)
			}
		}
	}
	if g.IntN(3) == 0 {
		p.Rule = gfx.EvenOdd
	}
	return p
}

func (g *gen) stops() []gfx.Stop {
	var s []gfx.Stop
	at := g.Float64() * 0.3
	for range 1 + g.IntN(4) {
		s = append(s, gfx.Stop{Offset: at, Color: g.color()})
		at += g.Float64() * 0.5
	}
	return s
}

func (g *gen) flag() bool { return g.IntN(2) == 0 }

func (g *gen) paint() gfx.Paint {
	sp := gfx.Spread(g.IntN(3))
	switch g.IntN(8) {
	case 0:
		return gfx.LinearGradient{Start: g.point(), End: g.point(), Stops: g.stops(), Spread: sp, Unpremultiplied: g.flag(), Dither: g.flag()}
	case 1:
		return gfx.RadialGradient{C0: g.point(), R0: g.Float64() * 20, C1: g.point(), R1: g.Float64() * 90, Stops: g.stops(), Spread: sp, Unpremultiplied: g.flag(), Dither: g.flag()}
	case 2:
		r := gfx.Radial(g.point(), g.Float64()*90, g.stops()...)
		r.Spread = sp
		return &r
	case 3:
		return gfx.ConicGradient{Center: g.point(), Angle: g.Float64()*20 - 10, Stops: g.stops(), Dither: g.flag()}
	case 4:
		p := g.point()
		return gfx.Pattern{
			Image:     g.images[g.IntN(len(g.images))],
			Transform: gfx.Scale(0.3+g.Float64()*3, 0.3+g.Float64()*3).Then(gfx.Rotate(float64(g.IntN(2)) * g.Float64())).Then(gfx.Translate(p.X, p.Y)),
			RepeatX:   g.flag(), RepeatY: g.flag(), Nearest: g.flag(),
		}
	}
	return g.color()
}

type call struct {
	name string
	args []any
	do   func(c gfx.Canvas)
}

func (c call) String() string { return fmt.Sprintf("%s%+v", c.name, c.args) }

// scene returns a list of random calls.
func (g *gen) scene(n int) []call {
	var list []call
	do := func(f func(c gfx.Canvas), name string, args ...any) { list = append(list, call{name, args, f}) }
	depth := 0
	for range n {
		switch g.IntN(20) {
		case 0:
			do(func(c gfx.Canvas) { c.Save() }, "Save")
			depth++
		case 1, 2:
			do(func(c gfx.Canvas) { c.Restore() }, "Restore")
			depth--
		case 3:
			a, m := g.Float64()*1.2, g.mode()
			do(func(c gfx.Canvas) { c.SaveLayer(a, m) }, "SaveLayer", a, m)
			depth++
		case 4:
			a := g.Float64() * 1.5
			do(func(c gfx.Canvas) { c.SetAlpha(a) }, "SetAlpha", a)
		case 5:
			m := g.mode()
			do(func(c gfx.Canvas) { c.SetBlendMode(m) }, "SetBlendMode", m)
		case 6:
			p, a, k := g.point(), g.Float64()-0.5, 0.5+g.Float64()
			turn := g.IntN(3) == 0
			do(func(c gfx.Canvas) {
				if turn {
					c.Translate(p.X/4, p.Y/4)
					c.Rotate(a)
					c.Scale(k, 1)
				} else {
					c.SetTransform(gfx.Identity)
				}
			}, "turn", turn, p, a, k)
		case 7:
			r := g.rect()
			do(func(c gfx.Canvas) { c.ClipRect(r) }, "ClipRect", r)
		case 8:
			p := g.path()
			do(func(c gfx.Canvas) { c.ClipPath(p) }, "ClipPath", p)
		case 9:
			do(func(c gfx.Canvas) { c.ResetClip() }, "ResetClip")
		case 10:
			if k := g.color(); g.IntN(3) == 0 {
				do(func(c gfx.Canvas) { c.Clear(k) }, "Clear", k)
			}
		case 11, 12:
			r, p := g.rect(), g.paint()
			do(func(c gfx.Canvas) { c.FillRect(r, p) }, "FillRect", r, p)
		case 13, 14:
			q, p := g.path(), g.paint()
			do(func(c gfx.Canvas) { c.Fill(q, p) }, "Fill", q, p)
		case 15:
			q, p := g.path(), g.paint()
			st := gfx.StrokeStyle{Width: g.Float64() * 9, Join: gfx.Join(g.IntN(3)), Cap: gfx.Cap(g.IntN(3))}
			do(func(c gfx.Canvas) { c.Stroke(q, st, p) }, "Stroke", q, st, p)
		case 16:
			s, r := g.images[g.IntN(len(g.images))], g.rect()
			if g.flag() {
				r = gfx.Rect{X: math.Round(r.X), Y: math.Round(r.Y), W: float64(s.W), H: float64(s.H)}
			}
			do(func(c gfx.Canvas) { c.DrawImage(s, r) }, "DrawImage", s, r)
		case 17:
			m, p, q := g.masks[g.IntN(len(g.masks))], g.paint(), g.point()
			do(func(c gfx.Canvas) { c.DrawMask(m, int(q.X), int(q.Y), p) }, "DrawMask", m, int(q.X), int(q.Y), p)
		case 18:
			on := g.IntN(4) > 0
			do(func(c gfx.Canvas) { c.(interface{ SetAntialias(bool) }).SetAntialias(on) }, "SetAntialias", on)
		case 19:
			if !g.effects {
				continue
			}
			p, o, b, k := g.path(), g.point(), g.Float64()*12, g.color()
			f := gfx.Filter{gfx.Blur(g.Float64() * 5), gfx.Contrast(g.Float64() * 2), gfx.DropShadow(gfx.Pt(3, -4), b, k)}[g.IntN(3):]
			switch g.IntN(3) {
			case 0:
				do(func(c gfx.Canvas) { c.DrawShadow(p, o.Mul(0.1), b, k) }, "DrawShadow", p, o.Mul(0.1), b, k)
			case 1:
				do(func(c gfx.Canvas) { c.BackdropFilter(p, f) }, "BackdropFilter", p, f)
			case 2:
				a, m := g.Float64()*1.2, g.mode()
				do(func(c gfx.Canvas) { c.SaveFilterLayer(a, m, f) }, "SaveFilterLayer", a, m, f)
				depth++
			}
		}
	}
	for ; depth > 0; depth-- {
		do(func(c gfx.Canvas) { c.Restore() }, "Restore")
	}
	return list
}

func (g *gen) mode() gfx.BlendMode {
	switch g.IntN(4) {
	case 0:
		return gfx.BlendMode(g.IntN(int(gfx.Luminosity) + 1))
	case 1:
		return gfx.BlendMode(g.IntN(int(gfx.Plus) + 1))
	}
	return gfx.SrcOver
}

// draw draws the scenes of a seed on both, up to the given call of each
// frame, and returns the pictures.
func draw(t testing.TB, c *Canvas, seed uint64, most int) (got, want *gfx.Surface, scenes [][]call) {
	w, h := c.Size()
	if err := c.Resize(w, h); err != nil {
		t.Fatal(err)
	}
	want = gfx.NewSurface(w, h)
	g := newGen(seed, w, h)
	g.effects = seed%4 == 0
	for range 2 {
		list := g.scene(4 + g.IntN(20))
		n := min(most, len(list))
		most -= n
		list = list[:n]
		scenes = append(scenes, list)
		begin(t, c)
		for _, q := range list {
			q.do(want)
			q.do(c)
		}
		for range list {
			want.Restore()
		}
		want.ResetState()
		for range list {
			c.Restore()
		}
		end(t, c)
	}
	return read(t, c), want, scenes
}

// Random scenes look as on a Surface.
func TestRandom(t *testing.T) {
	const w, h = 200, 150
	d := open(t)
	limit := 2 // the software driver rounds twice in modes such as Xor
	if !d.Info().Software {
		limit = 3 // some cards round differently when they blend
	}
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	seeds := uint64(400)
	if testing.Short() {
		seeds = 80
	}
	total, bad := 0, 0
	for seed := range seeds {
		got, want, scenes := draw(t, c, seed, 1000)
		n, _ := difference(got, want, limit)
		total += w * h
		bad += n
		if n <= 5 {
			continue // edges between colours, and hues of what is nearly grey
		}
		// Find the call that does it.
		for i := range 1000 {
			got, want, scenes = draw(t, c, seed, i)
			if n, worst := difference(got, want, limit); n > 0 {
				t.Errorf("seed %d: %d pixels, %s, after", seed, n, worst)
				for _, s := range scenes {
					for _, q := range s {
						t.Logf("\t%v", q)
					}
				}
				break
			}
		}
	}
	t.Logf("%d of %d pixels are off by more than %d", bad, total, limit)
	if bad > total/100000 {
		t.Error("too many")
	}
}

// Drawing in clipped parts gives the pixels of drawing it whole.
func TestDamage(t *testing.T) {
	const w, h = 160, 120
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	a, b := newCanvas(t, p, w, h), newCanvas(t, p, w, h)
	defer a.Close()
	defer b.Close()
	for seed := range uint64(60) {
		g := newGen(seed, w, h)
		var list []call
		depth := 0
		for _, q := range g.scene(30) {
			switch q.name {
			case "Save", "SaveLayer":
				depth++
			case "Restore":
				if depth == 0 {
					continue
				}
				depth--
			case "ResetClip":
				continue
			}
			list = append(list, q)
		}
		for range depth {
			list = append(list, call{"Restore", nil, func(c gfx.Canvas) { c.Restore() }})
		}
		back := g.color()
		all := func(c *Canvas) {
			c.Save()
			c.Clear(back)
			for _, q := range list {
				q.do(c)
			}
			c.Restore()
		}
		begin(t, a)
		all(a)
		end(t, a)
		for y := 0; y < h; y += 47 {
			begin(t, b)
			for x := 0; x < w; x += 53 {
				b.Save()
				b.ClipRect(gfx.Rect{X: float64(x), Y: float64(y), W: 53, H: 47})
				all(b)
				b.Restore()
			}
			end(t, b)
		}
		if n, worst := difference(read(t, b), read(t, a), 0); n > 0 {
			t.Errorf("seed %d: %d pixels, %s", seed, n, worst)
		}
	}
}

func cover(s *gfx.Surface, c gfx.Color) {
	for y := range s.H {
		for x := range s.W {
			s.Set(x, y, c)
		}
	}
}

func at(t *testing.T, s *gfx.Surface, x, y int, want gfx.Color) {
	t.Helper()
	if got := s.Pixel(x, y); got != want {
		t.Errorf("(%d,%d) is %v, want %v", x, y, got, want)
	}
}

// A picture, mask or path is as it was when it was drawn, though it
// changes before the frame is sent off.
func TestChanges(t *testing.T) {
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 60, 20)
	defer c.Close()
	red, green, blue := gfx.RGB(255, 0, 0), gfx.RGB(0, 255, 0), gfx.RGB(0, 0, 255)
	s := gfx.NewSurface(10, 10)
	m := &gfx.Mask{Pix: make([]uint8, 100), Stride: 10, W: 10, H: 10}
	begin(t, c)
	for i, k := range []gfx.Color{red, green, red, blue} {
		cover(s, k)
		c.DrawImage(s, gfx.Rect{X: float64(i * 10), W: 10, H: 10})
	}
	for i := range m.Pix {
		m.Pix[i] = 255
	}
	c.DrawMask(m, 40, 0, red)
	clear(m.Pix)
	c.DrawMask(m, 50, 0, red)
	end(t, c)
	cover(s, green)
	got := read(t, c)
	for i, k := range []gfx.Color{red, green, red, blue, red, {}} {
		at(t, got, i*10+5, 5, k)
	}
	// In the next frame too, with no more textures than contents.
	begin(t, c)
	c.DrawImage(s, gfx.Rect{Y: 10, W: 10, H: 10})
	end(t, c)
	at(t, read(t, c), 5, 15, green)
	if n := len(p.pictures); n != 3 {
		t.Errorf("%d pictures on the card, want 3", n)
	}
}

// Pictures that no frame has used for longest go first, and none that the
// current frame needs.
func TestCache(t *testing.T) {
	d := open(t)
	p := New(d, 4*400)
	defer p.Close()
	c := newCanvas(t, p, 100, 10)
	defer c.Close()
	s := gfx.NewSurface(10, 10)
	show := func(from, to int) {
		begin(t, c)
		for i := from; i < to; i++ {
			cover(s, gfx.RGB(uint8(i), 0, 0))
			c.DrawImage(s, gfx.Rect{X: float64(i-from) * 10, W: 10, H: 10})
		}
		end(t, c)
		got := read(t, c)
		for i := from; i < to; i++ {
			at(t, got, (i-from)*10+5, 5, gfx.RGB(uint8(i), 0, 0))
		}
	}
	show(0, 3)
	show(3, 4)
	if len(p.pictures) != 4 {
		t.Errorf("%d pictures, want 4", len(p.pictures))
	}
	show(0, 1)
	show(4, 5)
	if len(p.pictures) != 3 || p.size != 3*400 {
		t.Errorf("%d pictures with %d bytes, want 3", len(p.pictures), p.size)
	}
	cover(s, gfx.RGB(0, 0, 0))
	begin(t, c)
	c.DrawImage(s, gfx.Rect{W: 10, H: 10})
	if len(p.pictures) != 3 {
		t.Error("the picture that was drawn again is gone")
	}
	end(t, c)
	show(10, 20) // more than the limit in one frame
	if p.size > 4*400 {
		t.Errorf("%d bytes are kept", p.size)
	}
}

// Two canvases that are drawn at once share pictures, whichever of the
// frames is sent off first, or never.
func TestTwoCanvases(t *testing.T) {
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	a, b := newCanvas(t, p, 20, 10), newCanvas(t, p, 20, 10)
	defer a.Close()
	defer b.Close()
	s := gfx.NewSurface(10, 10)
	for i := range 3 {
		col := gfx.RGB(200, uint8(i), 1)
		cover(s, col)
		begin(t, a)
		begin(t, b)
		a.DrawImage(s, gfx.Rect{W: 10, H: 10})
		b.DrawImage(s, gfx.Rect{W: 10, H: 10})
		b.DrawImage(s, gfx.Rect{X: 10, W: 10, H: 10})
		end(t, b)
		at(t, read(t, b), 15, 5, col)
		if i == 1 {
			a.fail(fmt.Errorf("on purpose"))
			if _, err := a.End(nil); err == nil {
				t.Error("End says nothing about an error")
			}
			if len(p.pictures) != 1 {
				t.Errorf("%d pictures, want that of the first round", len(p.pictures))
			}
			continue
		}
		end(t, a)
		at(t, read(t, a), 5, 5, col)
	}
}

// A frame with too much for the card is sent off in parts, also inside of
// a layer.
func TestLargeFrame(t *testing.T) {
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	const n = 1500
	c := newCanvas(t, p, n, n)
	defer c.Close()
	m := &gfx.Mask{Pix: make([]uint8, n*n), Stride: n, W: n, H: n}
	for i := range m.Pix {
		m.Pix[i] = uint8(i % 251 / 8)
	}
	stops := []gfx.Stop{{Color: gfx.RGB(255, 0, 0)}, {Offset: 1, Color: gfx.RGB(0, 0, 255)}}
	paint := gfx.LinearGradient{End: gfx.Pt(n, 0), Stops: stops}
	want := gfx.NewSurface(n, n)
	begin(t, c)
	for _, x := range []gfx.Canvas{want, c} {
		x.Clear(gfx.RGB(1, 2, 3))
		x.SaveLayer(0.5, gfx.SrcOver)
		for range 20 {
			x.DrawMask(m, 0, 0, paint)
		}
		x.Restore()
	}
	if n := c.f.Paints.Len(); n > 20*len(m.Pix)*3/4 {
		t.Errorf("one frame got %d bytes", n)
	}
	end(t, c)
	if n, worst := difference(read(t, c), want, 3); n > 0 {
		t.Errorf("%d pixels, %s", n, worst)
	}
}

// What the shaders have no numbers for is painted by the CPU.
func TestExtremes(t *testing.T) {
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 50, 40)
	defer c.Close()
	stops := []gfx.Stop{{Color: gfx.RGB(255, 0, 0)}, {Offset: 1, Color: gfx.RGBA(0, 0, 255, 99)}}
	img := newGen(1, 50, 40).images[2]
	all := gfx.Rect{X: 3, Y: 4, W: 41, H: 33}
	for i, f := range []func(c gfx.Canvas){
		func(c gfx.Canvas) {
			c.FillRect(all, gfx.LinearGradient{Start: gfx.Pt(20, 0), End: gfx.Pt(20.0000001, 0), Stops: stops, Dither: true})
		},
		func(c gfx.Canvas) {
			c.FillRect(all, gfx.Pattern{Image: img, Transform: gfx.Scale(1e-9, 1), RepeatX: true, RepeatY: true})
		},
		func(c gfx.Canvas) {
			c.SaveLayer(0.7, gfx.SrcOver)
			c.DrawImage(img, gfx.Rect{X: 1, Y: 2, W: 30, H: 1e-9})
			c.Restore()
		},
		func(c gfx.Canvas) {
			c.Scale(1e-8, 1e-8)
			c.DrawImage(img, gfx.Rect{X: 1e9, Y: 1e9, W: 1e9, H: 1e9})
		},
		func(c gfx.Canvas) {
			c.Scale(1e8, 1e8)
			c.DrawImage(img, gfx.Rect{X: -1, Y: -1, W: 2, H: 2})
		},
		func(c gfx.Canvas) { c.SetTransform(gfx.Affine{}); c.FillRect(all, gfx.RGB(1, 2, 3)) },
		func(c gfx.Canvas) { c.Scale(math.NaN(), 1); c.FillRect(all, gfx.RGB(1, 2, 3)) },
		func(c gfx.Canvas) { c.FillRect(gfx.Rect{X: -1e300, Y: -1e300, W: 2e300, H: 2e300}, gfx.RGB(1, 2, 3)) },
		func(c gfx.Canvas) {
			c.DrawMask(&gfx.Mask{Pix: []uint8{9}, Stride: 1, W: 1, H: 1}, math.MaxInt32, math.MinInt32, gfx.RGB(1, 2, 3))
		},
		func(c gfx.Canvas) { c.ClipPath(nil); c.Clear(gfx.RGB(1, 2, 3)) },
		func(c gfx.Canvas) { c.ClipPath(new(gfx.Path)); c.Clear(gfx.RGB(1, 2, 3)) },
		func(c gfx.Canvas) {
			c.ClipRect(gfx.Rect{X: 5, Y: 5})
			c.SaveLayer(1, gfx.Src)
			c.Clear(gfx.RGB(1, 2, 3))
			c.ResetClip()
			c.FillRect(all, gfx.LinearGradient{Stops: stops})
			c.Restore()
		},
		func(c gfx.Canvas) { c.SetBlendMode(gfx.Src); c.FillRect(all, nil) },
		func(c gfx.Canvas) { c.Restore(); c.Restore(); c.Fill(nil, gfx.RGB(1, 2, 3)); c.DrawImage(nil, all) },
	} {
		want := gfx.NewSurface(50, 40)
		begin(t, c)
		for _, x := range []gfx.Canvas{want, c} {
			x.Clear(gfx.RGB(90, 80, 70))
			f(x)
		}
		end(t, c)
		if n, worst := difference(read(t, c), want, 1); n > 0 {
			t.Errorf("case %d: %d pixels, %s", i, n, worst)
		}
	}
}

// Layer textures are used again.
func TestLayers(t *testing.T) {
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	for i := range 100 {
		begin(t, c)
		for range 5 {
			c.Save()
			c.ClipRect(gfx.Rect{W: float64(200 + i%50), H: 90})
			c.SaveLayer(0.5, gfx.Multiply)
			c.Clear(gfx.RGB(1, 2, 3))
			c.Restore()
			c.Restore()
		}
		end(t, c)
	}
	if n := len(p.spare); n != 2 {
		t.Errorf("%d textures, want one for the layers and one for what is below", n)
	}
	for range 100 {
		begin(t, c)
		c.Clear(gfx.RGB(1, 2, 3))
		end(t, c)
	}
	if n := len(p.spare); n != 0 {
		t.Errorf("%d textures are kept that nothing uses", n)
	}
	// Layers that are left open are dropped.
	begin(t, c)
	c.SaveLayer(1, gfx.SrcOver)
	c.Clear(gfx.RGB(200, 0, 0))
	end(t, c)
	at(t, read(t, c), 5, 5, gfx.RGB(1, 2, 3))
}

func BenchmarkFrame(b *testing.B) {
	d := open(b)
	b.Log(d.Info().Name)
	const w, h = 1920, 1080
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(b, p, w, h)
	defer c.Close()
	img := newGen(1, w, h).images[3]
	glyph := &gfx.Mask{Pix: bytes.Repeat([]uint8{0, 90, 255, 255, 90, 0}, 20), Stride: 6, W: 6, H: 20}
	var line, card gfx.Path
	line.MoveTo(0, 0)
	for x := range w / 4 {
		line.LineTo(float64(x*4), 500+300*math.Sin(float64(x)/9))
	}
	card.RoundRect(gfx.Rect{X: 100, Y: 100, W: 1700, H: 900}, 16)
	for _, x := range []struct {
		name string
		draw func()
	}{
		{"clear", func() {}},
		{"card", func() { c.Fill(&card, gfx.RGB(250, 250, 250)) }},
		{"line", func() { c.Stroke(&line, gfx.StrokeStyle{Width: 3}, gfx.RGB(250, 0, 0)) }},
		{"text", func() {
			for y := range 50 {
				for x := range 200 {
					c.DrawMask(glyph, x*9, y*21, gfx.RGB(0, 0, 0))
				}
			}
		}},
		{"images", func() {
			for i := range 200 {
				c.DrawImage(img, gfx.Rect{X: float64(i * 9), Y: float64(i * 5), W: 90, H: 70})
			}
		}},
		{"gradient", func() {
			c.FillRect(gfx.Rect{W: w, H: h}, gfx.LinearGradient{End: gfx.Pt(w, h), Stops: []gfx.Stop{{}, {Offset: 1, Color: gfx.RGB(9, 99, 199)}}})
		}},
		{"layers", func() {
			for i := range 10 {
				c.Save()
				c.ClipRect(gfx.Rect{X: float64(i * 50), W: 300, H: 300})
				c.SaveLayer(0.5, gfx.SrcOver)
				c.Fill(&card, gfx.RGB(250, 250, 250))
				c.Restore()
				c.Restore()
			}
		}},
	} {
		b.Run(x.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				begin(b, c)
				c.Clear(gfx.RGB(200, 200, 200))
				x.draw()
				k, err := c.End(nil)
				if err != nil {
					b.Fatal(err)
				}
				k.Wait(time.Minute)
			}
		})
	}
}
