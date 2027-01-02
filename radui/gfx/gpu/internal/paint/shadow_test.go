package paint

import (
	"errors"
	"image"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
)

// forgetShadows makes the next shadows be blurred again.
func forgetShadows(p *Painter) {
	for k := range p.pictures {
		if k.sigma != 0 {
			p.forget(k).Free()
		}
	}
}

// both draws on a Surface and on the canvas and returns the two pictures.
func both(t testing.TB, c *Canvas, draw func(x gfx.Canvas)) (got, want *gfx.Surface) {
	t.Helper()
	want = gfx.NewSurface(c.Size())
	begin(t, c)
	for _, x := range []gfx.Canvas{want, c} {
		x.Save()
		x.Clear(gfx.RGB(255, 255, 255))
		draw(x)
		x.Restore()
	}
	end(t, c)
	return read(t, c), want
}

// Shadows are as wide as on a Surface, whatever the size of the blocks
// that they are blurred in, also where two edges cross a block. Those of
// small shapes are off by a level more.
func TestShadowWidth(t *testing.T) {
	defer hangtest.Scene(t, func() { TestShadowWidth(t) })()
	const w, h = 320, 260
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	ring := new(gfx.Path).Circle(160, 130, 80).Circle(160, 130, 75)
	ring.Rule = gfx.EvenOdd
	shapes := []struct {
		path  *gfx.Path
		limit int
	}{
		{new(gfx.Path).RoundRect(gfx.Rect{X: 80, Y: 60, W: 163, H: 140}, 12), 2},
		{ring, 2},
		{new(gfx.Path).Rect(gfx.Rect{X: 140.5, Y: 110, W: 40, H: 40}), 3},
		{new(gfx.Path).RoundRect(gfx.Rect{X: 150, Y: 60, W: 13, H: 100}, 6), 3},
	}
	// Those around the sigmas at which the blocks get larger, and a sweep.
	sigmas := []float64{1, 3, 5.9, 6, 11.9, 12, 24, 27.9, 28, 100}
	for s := 8.0; s < 100; s *= 1.19 {
		sigmas = append(sigmas, s)
	}
	var most [4]int
	for _, s := range sigmas {
		for i, x := range shapes {
			got, want := both(t, c, func(c gfx.Canvas) { c.DrawShadow(x.path, gfx.Pt(3, 5), 2*s, gfx.RGB(0, 0, 0)) })
			if n, worst := difference(got, want, x.limit); n > 0 {
				t.Errorf("sigma %v, shape %d: %d pixels, %s", s, i, n, worst)
			}
			for k := range want.Pix {
				most[i] = max(most[i], int(got.Pix[k])-int(want.Pix[k]), int(want.Pix[k])-int(got.Pix[k]))
			}
		}
	}
	t.Logf("the worst are off by %v", most)
}

// A shadow that moves by whole pixels has the same pixels, whether it is
// kept or blurred again, and whether the path or the transform moves.
func TestShadowMoves(t *testing.T) {
	defer hangtest.Scene(t, func() { TestShadowMoves(t) })()
	const w, h = 1300, 120
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	for _, z := range []struct {
		sigma, width float64
		kept         int // shadows that the card has afterwards
	}{{3, 90, 1}, {10, 90, 1}, {40, 90, 1}, {2, 1100, 0}, {0, 90, 0}} {
		var first *gfx.Surface
		for i, by := range []image.Point{{}, {1, 1}, {2, 5}, {7, 3}, {13, 8}} {
			for _, moved := range []string{"path", "transform"} {
				for _, again := range []bool{false, true} {
					if !again {
						forgetShadows(p)
					}
					begin(t, c)
					c.Clear(gfx.RGB(255, 255, 255))
					c.Save()
					x, y := 60.3, 30.7
					if moved == "path" {
						x, y = x+float64(by.X), y+float64(by.Y)
					} else {
						c.Translate(float64(by.X), float64(by.Y))
					}
					c.DrawShadow(new(gfx.Path).RoundRect(gfx.Rect{X: x, Y: y, W: z.width, H: 40}, 8), gfx.Pt(0, 0), 2*z.sigma, gfx.RGB(0, 0, 0))
					c.Restore()
					end(t, c)
					got := read(t, c)
					if i == 0 && first == nil {
						first = got
					}
					inside := image.Rect(0, 0, w-13, h-8)
					if n, worst := difference(part(got, inside.Add(by)), part(first, inside), 0); n > 0 {
						t.Fatalf("sigma %v, width %v, %s moved by %v, kept %v: %d pixels, %s", z.sigma, z.width, moved, by, again, n, worst)
					}
				}
			}
		}
		n := 0
		for k := range p.pictures {
			if k.sigma != 0 {
				n++
			}
		}
		if n != z.kept {
			t.Errorf("sigma %v, width %v: %d shadows are kept, want %d", z.sigma, z.width, n, z.kept)
		}
		forgetShadows(p)
	}
}

// work counts the passes and draws of the open frame.
func work(c *Canvas) (passes, draws int) {
	for _, o := range c.f.Ops {
		if o.Pass != nil {
			passes++
			draws += len(o.Pass.Draws)
		}
	}
	return passes, draws
}

// A shadow that was blurred once is a draw and no pass, wherever it is
// and whatever part of it is repainted.
func TestShadowKept(t *testing.T) {
	defer hangtest.Scene(t, func() { TestShadowKept(t) })()
	const w, h = 400, 300
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	card := new(gfx.Path).RoundRect(gfx.Rect{X: 60, Y: 50, W: 200, H: 120}, 10)
	draw := func(x gfx.Canvas, at gfx.Point, clip float64) {
		x.Save()
		x.ClipRect(gfx.Rect{W: clip, H: h})
		x.Translate(at.X, at.Y)
		x.DrawShadow(card, gfx.Pt(0, 6), 30, gfx.RGBA(0, 0, 0, 120))
		x.Restore()
	}
	frame := func(at gfx.Point, clip float64) (passes, draws int) {
		want := gfx.NewSurface(w, h)
		begin(t, c)
		for _, x := range []gfx.Canvas{want, c} {
			x.Clear(gfx.RGB(255, 255, 255))
			draw(x, at, clip)
		}
		passes, draws = work(c)
		end(t, c)
		if n, worst := difference(read(t, c), want, 2); n > 0 {
			t.Errorf("at %v, clip %v: %d pixels, %s", at, clip, n, worst)
		}
		return passes, draws
	}
	if passes, _ := frame(gfx.Point{}, w); passes < 4 {
		t.Errorf("%d passes the first time", passes)
	}
	for _, z := range []struct {
		at   gfx.Point
		clip float64
	}{{gfx.Point{}, w}, {gfx.Pt(37, 90), w}, {gfx.Pt(-200, -100), w}, {gfx.Point{}, 100}} {
		// The clear and the shadow.
		if passes, draws := frame(z.at, z.clip); passes != 1 || draws > 1 {
			t.Errorf("at %v, clip %v: %d passes and %d draws", z.at, z.clip, passes, draws)
		}
	}
	if n := len(p.pictures); n != 1 || p.CacheBytes() < leastSize {
		t.Errorf("%d shadows in %d bytes", n, p.CacheBytes())
	}
	// Those that no frame draws for a while go.
	for range 62 + 16 {
		begin(t, c)
		end(t, c)
	}
	if len(p.pictures) != 0 || p.CacheBytes() != 0 {
		t.Errorf("%d shadows in %d bytes are kept", len(p.pictures), p.CacheBytes())
	}
	// Many large ones don't go beyond the limit.
	begin(t, c)
	for i := range 14 {
		c.DrawShadow(new(gfx.Path).Rect(gfx.Rect{W: 900, H: 900 + float64(i)}), gfx.Point{}, 4, gfx.RGB(0, 0, 0))
	}
	end(t, c)
	if n := p.CacheBytes(); n == 0 || n > shadowLimit {
		t.Errorf("%d bytes of shadows are kept", n)
	}
}

// A shadow that a frame has not sent off is blurred again by another
// canvas, and one of a frame that fails is forgotten.
func TestShadowFrames(t *testing.T) {
	defer hangtest.Scene(t, func() { TestShadowFrames(t) })()
	const w, h = 200, 150
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	a, b := newCanvas(t, p, w, h), newCanvas(t, p, w, h)
	defer a.Close()
	defer b.Close()
	draw := func(x gfx.Canvas, sigma float64) {
		x.Clear(gfx.RGB(255, 255, 255))
		x.DrawShadow(new(gfx.Path).Circle(90, 70, 40), gfx.Pt(5, 5), 2*sigma, gfx.RGB(0, 0, 0))
	}
	want := gfx.NewSurface(w, h)
	draw(want, 9)
	for _, fails := range []bool{false, true} {
		forgetShadows(p)
		begin(t, a)
		begin(t, b)
		draw(a, 9)
		draw(b, 9)
		draw(b, 9)
		end(t, b)
		if fails {
			a.fail(errors.New("on purpose"))
			if _, err := a.End(nil); err == nil {
				t.Error("End says nothing about an error")
			}
		} else {
			end(t, a)
		}
		for i, x := range []*Canvas{a, b} {
			if fails && i == 0 {
				continue
			}
			if n, worst := difference(read(t, x), want, 2); n > 0 {
				t.Errorf("canvas %d: %d pixels, %s", i, n, worst)
			}
		}
		if n := len(p.pictures); n != 0 && fails || n != 1 && !fails {
			t.Errorf("%d shadows, frame failed: %v", n, fails)
		}
	}
}

// Shadows in any mode, through a clip path and with alpha.
func TestShadowModes(t *testing.T) {
	defer hangtest.Scene(t, func() { TestShadowModes(t) })()
	const w, h = 200, 160
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	img := newGen(3, w, h).picture(w, h, 12)
	box := new(gfx.Path).RoundRect(gfx.Rect{X: 20, Y: 20, W: 150, H: 110}, 9)
	round := new(gfx.Path).Circle(100, 80, 90)
	for mode := gfx.SrcOver; mode <= gfx.Luminosity; mode++ {
		for _, clipped := range []bool{false, true} {
			got, want := both(t, c, func(x gfx.Canvas) {
				x.DrawImage(img, gfx.Rect{W: w, H: h})
				if clipped {
					x.ClipPath(round)
				}
				x.SetAlpha(0.7)
				x.SetBlendMode(mode)
				x.DrawShadow(box, gfx.Pt(4, 6), 11, gfx.RGBA(200, 90, 30, 220)) // at full size
			})
			if n, worst := difference(got, want, 3); n > 0 {
				t.Errorf("mode %d, clipped %v: %d pixels, %s", mode, clipped, n, worst)
			}
		}
	}
}

// A Surface cuts a shadow's shape near the canvas's edge, which shows in
// a blurred layer that goes on there.
func TestShadowEdge(t *testing.T) {
	defer hangtest.Scene(t, func() { TestShadowEdge(t) })()
	const w, h = 200, 150
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	shape := new(gfx.Path).Rect(gfx.Rect{X: -100, Y: 80, W: 200, H: 400})
	for _, sigma := range []float64{2, 12, 40} {
		for _, layer := range []float64{2, 5, 12} {
			got, want := both(t, c, func(x gfx.Canvas) {
				x.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(layer)})
				x.DrawShadow(shape, gfx.Pt(0, 0), 2*sigma, gfx.RGB(0, 0, 0))
				x.Restore()
			})
			if n, worst := difference(got, want, 3); n > 0 {
				t.Errorf("sigma %v in %v: %d pixels, %s", sigma, layer, n, worst)
			}
		}
	}
}

// Shapes and offsets far beyond the canvas.
func TestShadowFar(t *testing.T) {
	defer hangtest.Scene(t, func() { TestShadowFar(t) })()
	const w, h = 120, 90
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	red := gfx.RGB(200, 0, 0)
	for i, f := range []func(x gfx.Canvas){
		func(x gfx.Canvas) {
			x.DrawShadow(new(gfx.Path).Rect(gfx.Rect{X: 1e9, Y: 10, W: 50, H: 40}), gfx.Pt(-1e9+20, 0), 40, red)
		},
		func(x gfx.Canvas) {
			x.DrawShadow(new(gfx.Path).Rect(gfx.Rect{X: -2e9, Y: 10, W: 4e9, H: 40}), gfx.Pt(5, 5), 40, red)
		},
		func(x gfx.Canvas) {
			x.DrawShadow(new(gfx.Path).Rect(gfx.Rect{X: -1e30, Y: -1e30, W: 2e30, H: 2e30}), gfx.Pt(5, 5), 200, red)
		},
		func(x gfx.Canvas) {
			x.Scale(1e6, 1e6)
			x.DrawShadow(new(gfx.Path).Circle(0, 0, 1), gfx.Pt(3, 3), 60, red)
		},
		func(x gfx.Canvas) {
			x.DrawShadow(new(gfx.Path).MoveTo(10, 10).LineTo(math.NaN(), 40).LineTo(60, 60).Close(), gfx.Pt(1, 1), 10, red)
		},
		func(x gfx.Canvas) {
			x.DrawShadow(new(gfx.Path).Rect(gfx.Rect{X: 10, Y: 10, W: 50, H: 40}), gfx.Pt(5, 5), 1e-200, red)
		},
	} {
		got, want := both(t, c, f)
		if n, worst := difference(got, want, 3); n > 0 {
			t.Errorf("case %d: %d pixels, %s", i, n, worst)
		}
	}
}

// A filter layer has all that its blurs read, so a part that is repainted
// is the same as in the whole, also where a blur reaches farther than
// gfx.MaxFilterReach.
func TestLayerSeam(t *testing.T) {
	defer hangtest.Scene(t, func() { TestLayerSeam(t) })()
	const w, h = 1000, 16
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	draw := func(clip float64) *gfx.Surface {
		begin(t, c)
		c.Clear(gfx.RGB(255, 255, 255))
		c.Save()
		c.ClipRect(gfx.Rect{W: clip, H: h})
		c.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(256)})
		c.FillRect(gfx.Rect{X: 690, Y: -900, W: 300, H: 1800}, gfx.RGB(0, 0, 0))
		c.Restore()
		c.Restore()
		end(t, c)
		return read(t, c)
	}
	whole, cut := draw(w), draw(150)
	r := image.Rect(0, 0, 150, h)
	if n, worst := difference(part(cut, r), part(whole, r), 0); n > 0 {
		t.Errorf("%d pixels, %s", n, worst)
	}
}

// A filter layer costs by what is in it, not by the clip, and nothing if
// it is empty.
func TestLayerArea(t *testing.T) {
	defer hangtest.Scene(t, func() { TestLayerArea(t) })()
	const w, h = 1200, 900
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	// The pixels that the passes of effects draw.
	area := func() (n int) {
		for _, o := range c.f.Ops {
			if o.Pass == nil {
				continue
			}
			for _, q := range o.Pass.Draws {
				if q.Shader == device.Effects {
					n += q.Clip.Dx() * q.Clip.Dy()
				}
			}
		}
		return n
	}
	f := gfx.Filter{gfx.DropShadow(gfx.Pt(0, 4), 12, gfx.RGBA(0, 0, 0, 120)), gfx.Blur(2), gfx.Sepia(1)}
	begin(t, c)
	c.Clear(gfx.RGB(200, 200, 200))
	c.SaveFilterLayer(1, gfx.SrcOver, f)
	c.Restore()
	c.SaveFilterLayer(0.5, gfx.Multiply, f)
	c.Restore()
	if passes, _ := work(c); passes != 1 {
		t.Errorf("empty layers make %d passes", passes-1)
	}
	c.SaveFilterLayer(1, gfx.SrcOver, f)
	c.FillRect(gfx.Rect{X: 500, Y: 700, W: 100, H: 30}, gfx.RGB(250, 250, 250))
	c.Restore()
	if n := area(); n == 0 || n > 8*200*100 {
		t.Errorf("a layer with 3000 pixels has passes of %d", n)
	}
	end(t, c)
}

// The color modes over all greys, whose mean can round to the grey itself.
func TestGreyModes(t *testing.T) {
	defer hangtest.Scene(t, func() { TestGreyModes(t) })()
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 256, 40)
	defer c.Close()
	for mode := gfx.Hue; mode <= gfx.Luminosity; mode++ {
		got, want := both(t, c, func(x gfx.Canvas) {
			for i := range 256 {
				x.FillRect(gfx.Rect{X: float64(i), W: 1, H: 40}, gfx.RGB(uint8(i), uint8(i), uint8(i)))
			}
			x.SaveLayer(1, mode) // the upper quarter stays transparent
			x.FillRect(gfx.Rect{Y: 10, W: 256, H: 10}, gfx.RGBA(0, 0, 0, 128))
			x.FillRect(gfx.Rect{Y: 20, W: 256, H: 10}, gfx.RGB(255, 255, 255))
			x.FillRect(gfx.Rect{Y: 30, W: 256, H: 10}, gfx.RGBA(200, 90, 30, 128))
			x.Restore()
		})
		if n, worst := difference(got, want, 3); n > 0 {
			t.Errorf("mode %d: %d pixels, %s", mode, n, worst)
		}
	}
}
