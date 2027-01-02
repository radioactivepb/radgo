package paint

import (
	"fmt"
	"image"
	"math"
	"testing"
	"time"

	blurcore "git.radon.win/radon/radgo/internal/blur"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
)

// picture returns shapes in many colours, some of them see-through, to
// run effects on: DrawImage copies it exactly to both canvases.
func (g *gen) picture(w, h, n int) *gfx.Surface {
	s := gfx.NewSurface(w, h)
	for range n {
		if g.flag() {
			s.Fill(g.path(), g.paint())
		} else {
			s.FillRect(g.rect(), g.color())
		}
	}
	return s
}

// Effects on the same pixels look as on a Surface.
func TestEffects(t *testing.T) {
	t.Parallel()
	drawEffects(t)
}

func drawEffects(t *testing.T) {
	defer hangtest.Scene(t, func() { drawEffects(t) })()
	const w, h = 160, 120
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	seeds := 1500
	if testing.Short() {
		seeds = 80
	}
	whole := gfx.Rect{W: w, H: h}
	// Colour matrices can make much of a level's difference in what they
	// are given, so chains with them and blurs, or filters in filters,
	// have a count of their own, in which a few pixels may be off by more.
	names := [...]string{"blurs of full size", "large blurs", "colour filters", "mixed chains", "shadows"}
	limits := [...]int{3, 4, 1, 4, 3}
	var most, bad, total [len(names)]int
	type picture struct {
		draw  func(x gfx.Canvas)
		want  *gfx.Surface
		class int
		about string
	}
	for seed, x := range ahead(seeds, func(seed int) picture {
		g := newGen(uint64(seed), w, h)
		below, content := g.picture(w, h, 6), g.picture(w, h, 3)
		f := g.filter()
		sigma := g.sigma()
		offset, col, path := g.point().Mul(0.1), g.color(), g.path()
		alpha, mode := g.Float64()*1.2, g.mode()
		if g.flag() {
			alpha, mode = 1, gfx.SrcOver
		}
		clip, clipPath, clips := g.rect(), g.path(), g.IntN(4)
		inner := g.filter()
		kind := g.IntN(4)
		draw := func(x gfx.Canvas) {
			x.Save()
			defer x.Restore()
			x.Clear(gfx.Color{})
			x.DrawImage(below, whole)
			switch clips {
			case 1:
				x.ClipRect(clip)
			case 2:
				x.ClipPath(clipPath)
			}
			x.SetAlpha(alpha)
			x.SetBlendMode(mode)
			switch kind {
			case 0:
				x.DrawShadow(path, offset, 2*sigma, col)
			case 1:
				x.BackdropFilter(path, f)
			case 2:
				x.SaveFilterLayer(alpha, mode, f)
				x.DrawImage(content, whole)
				x.Restore()
			case 3:
				// Filters in filters.
				x.SaveFilterLayer(alpha, mode, f)
				x.DrawImage(content, whole)
				x.SaveFilterLayer(0.8, gfx.SrcOver, inner)
				x.Fill(path, col)
				x.BackdropFilter(clipPath, inner)
				x.Restore()
				x.Restore()
			}
		}
		var steps []gfx.FilterStep
		switch kind {
		case 0:
			steps = []gfx.FilterStep{{Sigma: sigma}}
		case 1, 2:
			steps, _ = f.Steps()
		case 3:
			steps, _ = append(append(gfx.Filter(nil), f...), inner...).Steps()
		}
		matrices, blurs, large := 0, 0, false
		for _, s := range steps {
			if s.Matrix != nil {
				matrices++
				continue
			}
			blurs++
			if f, _ := blurcore.Kernel(s.Sigma, false); f > 1 {
				large = true
			}
		}
		class := 0
		switch {
		case kind == 0:
			class = 4
		case matrices > 0 && (blurs > 0 || kind == 3):
			class = 3
		case matrices > 0:
			class = 2
		case large:
			class = 1
		}
		want := gfx.NewSurface(w, h)
		draw(want)
		return picture{draw, want, class, fmt.Sprintf("kind %d sigma %v f %v inner %v clips %d mode %d alpha %v", kind, sigma, f, inner, clips, mode, alpha)}
	}) {
		begin(t, c)
		x.draw(c)
		end(t, c)
		got := read(t, c)
		n, worst := difference(got, x.want, limits[x.class])
		total[x.class] += w * h
		bad[x.class] += n
		off := 0
		for i := range x.want.Pix {
			off = max(off, int(got.Pix[i])-int(x.want.Pix[i]), int(x.want.Pix[i])-int(got.Pix[i]))
		}
		most[x.class] = max(most[x.class], off)
		if n > w*h/50 {
			t.Logf("seed %d, %s: %d pixels, %s\n\t%s", seed, names[x.class], n, worst, x.about)
		}
	}
	for i, name := range names {
		t.Logf("%s: %d of %d pixels are off by more than %d, the worst by %d", name, bad[i], total[i], limits[i], most[i])
		rare := 0 // of plain blurs and shadows none may be off
		switch i {
		case 2:
			rare = total[i] / 1000
		case 3: // a matrix multiplies what a blur is off by
			rare = total[i] / 25000
		}
		if bad[i] > rare {
			t.Errorf("%s: too many", name)
		}
	}
}

// Large blurs are made of blocks, which begin at the same places under any
// clip, and a filter layer holds all that its blurs read: a part that is
// repainted gets the pixels of the whole.
func TestEffectDamage(t *testing.T) {
	t.Parallel()
	drawEffectDamage(t)
}

func drawEffectDamage(t *testing.T) {
	defer hangtest.Scene(t, func() { drawEffectDamage(t) })()
	const w, h = 260, 200
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	a, b := newCanvas(t, p, w, h), newCanvas(t, p, w, h)
	defer a.Close()
	defer b.Close()
	img := newGen(2, w, h).picture(w, h, 25)
	sigmas := []float64{1, 5, 9, 21, 40, 90, 150}
	if testing.Short() {
		sigmas = []float64{5, 40}
	}
	for _, sigma := range sigmas {
		for i, effect := range []func(c gfx.Canvas){
			func(c gfx.Canvas) {
				c.DrawShadow(new(gfx.Path).RoundRect(gfx.Rect{X: 90, Y: 70, W: 130, H: 90}, 12), gfx.Pt(7, 9), 2*sigma, gfx.RGB(0, 0, 0))
			},
			func(c gfx.Canvas) {
				c.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(sigma), gfx.DropShadow(gfx.Pt(-9, 5), sigma, gfx.RGB(200, 0, 0))})
				c.DrawImage(img, gfx.Rect{W: w, H: h})
				c.Restore()
			},
			func(c gfx.Canvas) {
				c.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(3)})
				c.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(sigma)})
				c.FillRect(gfx.Rect{X: 40, Y: 30, W: 200, H: 150}, gfx.RGB(0, 90, 200))
				c.Restore()
				c.Restore()
			},
		} {
			all := func(c *Canvas) {
				c.Save()
				c.Clear(gfx.RGB(240, 240, 240))
				effect(c)
				c.Restore()
			}
			begin(t, a)
			all(a)
			end(t, a)
			begin(t, b)
			for y := 0; y < h; y += 47 {
				for x := 0; x < w; x += 53 {
					b.Save()
					b.ClipRect(gfx.Rect{X: float64(x), Y: float64(y), W: 53, H: 47})
					all(b)
					b.Restore()
				}
			}
			end(t, b)
			if n, worst := difference(read(t, b), read(t, a), 0); n > 0 {
				t.Errorf("sigma %v, effect %d: %d pixels, %s", sigma, i, n, worst)
			}
		}
	}
}

// Shadows and filters that show nothing, or almost: the unbounded modes
// still clear, and matrices can make something of nothing.
func TestEffectEdges(t *testing.T) {
	t.Parallel()
	drawEffectEdges(t)
}

func drawEffectEdges(t *testing.T) {
	defer hangtest.Scene(t, func() { drawEffectEdges(t) })()
	const w, h = 90, 70
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	img := newGen(5, w, h).picture(w, h, 8)
	all := gfx.Rect{W: w, H: h}
	red := gfx.RGB(200, 0, 0)
	box := new(gfx.Path).RoundRect(gfx.Rect{X: 10, Y: 12, W: 50, H: 40}, 9)
	dot := new(gfx.Path).MoveTo(5, 5).Close()
	away := new(gfx.Path).Circle(900, 900, 9)
	// Whatever is at the canvas's edges is mirrored there.
	edge := new(gfx.Path).Rect(gfx.Rect{X: -30, Y: -20, W: 70, H: 200})
	// Turns transparent pixels into half see-through blue.
	visible := gfx.ColorMatrix([20]float64{1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0.5})
	var cases []func(x gfx.Canvas)
	add := func(f ...func(x gfx.Canvas)) { cases = append(cases, f...) }
	for _, mode := range []gfx.BlendMode{gfx.SrcOver, gfx.Src, gfx.SrcIn, gfx.DstAtop, gfx.Xor, gfx.Multiply} {
		for _, path := range []*gfx.Path{box, dot, away, edge, nil, new(gfx.Path)} {
			for _, blur := range []float64{0, -1, 1e-3, 6, 60, 512, math.Inf(1), math.NaN()} {
				add(func(x gfx.Canvas) { x.SetBlendMode(mode); x.DrawShadow(path, gfx.Pt(3, 4), blur, red) })
			}
			add(func(x gfx.Canvas) { x.SetBlendMode(mode); x.DrawShadow(path, gfx.Pt(3, 4), 5, gfx.Color{}) })
			add(func(x gfx.Canvas) { x.SetBlendMode(mode); x.DrawShadow(path, gfx.Pt(1e18, -3), 5, red) })
			add(func(x gfx.Canvas) { x.SetBlendMode(mode); x.DrawShadow(path, gfx.Pt(200, 0), 30, red) })
		}
		for _, f := range []gfx.Filter{nil, {}, {gfx.Blur(0)}, {visible}, {gfx.Blur(5), visible}, {visible, gfx.Blur(30)}} {
			add(func(x gfx.Canvas) { x.SaveFilterLayer(0.8, mode, f); x.Restore() })
			add(func(x gfx.Canvas) {
				x.ClipRect(gfx.Rect{X: 20, Y: 10, W: 40, H: 30})
				x.SaveFilterLayer(1, mode, f)
				x.ResetClip()
				x.Fill(box, red)
				x.Restore()
			})
			add(func(x gfx.Canvas) {
				x.ClipPath(box)
				x.SaveFilterLayer(1, mode, f)
				x.FillRect(all, gfx.RGBA(0, 90, 0, 90))
				x.Restore()
			})
			add(func(x gfx.Canvas) { x.ClipRect(gfx.Rect{X: 5, Y: 5}); x.SaveFilterLayer(1, mode, f); x.Restore() })
		}
	}
	for _, f := range []gfx.Filter{nil, {gfx.Blur(0)}, {gfx.Blur(2)}, {gfx.Blur(25)}, {gfx.Blur(256)}, {visible},
		{gfx.DropShadow(gfx.Pt(600, -600), 4, red)}, {gfx.DropShadow(gfx.Pt(-7, 3), 50, red), gfx.Blur(3)}} {
		for _, path := range []*gfx.Path{box, dot, away, edge, nil, new(gfx.Path).Rect(all), new(gfx.Path).Rect(gfx.Rect{X: 40, Y: 30, W: 1, H: 1})} {
			add(func(x gfx.Canvas) { x.BackdropFilter(path, f) })
			add(func(x gfx.Canvas) {
				x.SaveLayer(0.7, gfx.SrcOver)
				x.Fill(box, gfx.RGBA(0, 200, 90, 150))
				x.BackdropFilter(path, f)
				x.Restore()
			})
			add(func(x gfx.Canvas) {
				x.ClipRect(gfx.Rect{X: 15, Y: 10, W: 50, H: 45})
				x.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(4)})
				x.DrawImage(img, gfx.Rect{X: -30, Y: -20, W: w, H: h})
				x.BackdropFilter(path, f)
				x.Restore()
			})
			add(func(x gfx.Canvas) {
				x.ClipPath(box)
				x.SetAlpha(0.2)
				x.SetBlendMode(gfx.Src)
				x.BackdropFilter(path, f)
			})
		}
	}
	bad, total, most := 0, 0, 0
	draw := func(x gfx.Canvas, i int) {
		x.Clear(gfx.Color{})
		x.DrawImage(img, all)
		x.Save()
		cases[i](x)
		x.Restore()
	}
	for i, want := range ahead(len(cases), func(i int) *gfx.Surface { s := gfx.NewSurface(w, h); draw(s, i); return s }) {
		begin(t, c)
		draw(c, i)
		end(t, c)
		got := read(t, c)
		if n, worst := difference(got, want, 8); n > 0 {
			t.Errorf("case %d: %d pixels, %s", i, n, worst)
		}
		n, _ := difference(got, want, 3)
		bad, total = bad+n, total+w*h
		for j := range want.Pix {
			most = max(most, int(got.Pix[j])-int(want.Pix[j]), int(want.Pix[j])-int(got.Pix[j]))
		}
	}
	t.Logf("%d cases: %d of %d pixels are off by more than 3, the worst by %d", len(cases), bad, total, most)
}

// A layer with a blur on a canvas as wide as textures can be has no room
// for what the blur reaches, and is drawn with what there is.
func TestWideCanvas(t *testing.T) {
	defer hangtest.Scene(t, func() { TestWideCanvas(t) })()
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	w, h := d.Info().MaxTexture, 8
	c := newCanvas(t, p, w, h)
	defer c.Close()
	img := newGen(5, 90, h).picture(90, h, 8)
	for i, f := range []func(x gfx.Canvas){
		func(x gfx.Canvas) {
			x.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(2)})
			x.DrawImage(img, gfx.Rect{X: float64(w - 400), W: 90, H: float64(h)})
			x.FillRect(gfx.Rect{X: -50, W: 500, H: 5}, gfx.RGB(200, 0, 0))
			x.Restore()
		},
		func(x gfx.Canvas) {
			x.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(40), gfx.DropShadow(gfx.Pt(5, 1), 6, gfx.RGB(0, 0, 0))})
			x.FillRect(gfx.Rect{X: 100, W: float64(w) - 200, H: 5}, gfx.RGB(200, 0, 0))
			x.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(1)})
			x.Fill(new(gfx.Path).Circle(400, 4, 4), gfx.RGB(0, 0, 200))
			x.Restore()
			x.Restore()
		},
		func(x gfx.Canvas) {
			x.DrawShadow(new(gfx.Path).Rect(gfx.Rect{X: -100, Y: 2, W: float64(w) + 200, H: 3}), gfx.Pt(1, 1), 6, gfx.RGB(0, 0, 0))
			x.DrawShadow(new(gfx.Path).Rect(gfx.Rect{X: -100, Y: 2, W: float64(w) + 200, H: 3}), gfx.Pt(0, 2), 90, gfx.RGB(0, 0, 0))
		},
		func(x gfx.Canvas) {
			x.DrawImage(img, gfx.Rect{X: 30, W: 90, H: float64(h)})
			x.BackdropFilter(new(gfx.Path).Rect(gfx.Rect{X: -10, W: float64(w) + 20, H: float64(h)}), gfx.Filter{gfx.Blur(1.5), gfx.Blur(20)})
		},
	} {
		want := gfx.NewSurface(w, h)
		begin(t, c)
		for _, x := range []gfx.Canvas{want, c} {
			x.Clear(gfx.RGB(240, 240, 240))
			f(x)
		}
		end(t, c)
		got := read(t, c)
		// A Surface has room for what is off the canvas, and so differs
		// near the ends.
		margin := 0
		if i < 3 {
			margin = 200
		}
		inside := image.Rect(margin, 0, w-margin, h)
		if n, worst := difference(part(got, inside), part(want, inside), 4); n > 0 {
			t.Errorf("case %d: %d pixels, %s", i, n, worst)
		}
	}
}

// part returns the pixels of s inside r, without copying them.
func part(s *gfx.Surface, r image.Rectangle) *gfx.Surface {
	return gfx.NewSurfaceFrom(s.Pix[r.Min.Y*s.Stride+r.Min.X*4:], r.Dx(), r.Dy(), s.Stride)
}

// Two canvases that are drawn at once borrow textures for their effects
// from the same painter.
func TestEffectsTwoCanvases(t *testing.T) {
	defer hangtest.Scene(t, func() { TestEffectsTwoCanvases(t) })()
	const w, h = 120, 90
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	a, b := newCanvas(t, p, w, h), newCanvas(t, p, w, h)
	defer a.Close()
	defer b.Close()
	img := newGen(9, w, h).picture(w, h, 8)
	draw := func(x gfx.Canvas, sigma float64, col gfx.Color) {
		x.Clear(col)
		x.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(sigma), gfx.Sepia(0.5)})
		x.DrawImage(img, gfx.Rect{X: 10, Y: 5, W: w, H: h})
		x.Restore()
		x.DrawShadow(new(gfx.Path).Circle(60, 40, 25), gfx.Pt(3, 3), 3*sigma, col)
		x.BackdropFilter(new(gfx.Path).Rect(gfx.Rect{X: 20, Y: 20, W: 70, H: 50}), gfx.Filter{gfx.Blur(sigma)})
	}
	wa, wb := gfx.NewSurface(w, h), gfx.NewSurface(w, h)
	draw(wa, 2, gfx.RGB(200, 30, 0))
	draw(wb, 11, gfx.RGB(0, 90, 200))
	for range 3 {
		begin(t, a)
		begin(t, b)
		draw(a, 2, gfx.RGB(200, 30, 0))
		draw(b, 11, gfx.RGB(0, 90, 200))
		end(t, b)
		end(t, a)
		for i, x := range []*Canvas{a, b} {
			if n, worst := difference(read(t, x), []*gfx.Surface{wa, wb}[i], 4); n > w*h/1000 {
				t.Errorf("canvas %d: %d pixels, %s", i, n, worst)
			}
		}
	}
}

// BenchmarkEffects draws what a UI is likely to, one effect a frame.
func BenchmarkEffects(b *testing.B) {
	d := open(b)
	b.Log(d.Info().Name)
	const w, h = 3840, 2160
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(b, p, w, h)
	defer c.Close()
	dialog := new(gfx.Path).RoundRect(gfx.Rect{X: 1120, Y: 580, W: 1600, H: 1000}, 16)
	panel := new(gfx.Path).RoundRect(gfx.Rect{X: 200, Y: 200, W: 1200, H: 800}, 16)
	card := new(gfx.Path).RoundRect(gfx.Rect{W: 300, H: 160}, 12)
	for _, x := range []struct {
		name string
		draw func()
	}{
		{"nothing", func() {}},
		{"dialog shadow 40, first", func() {
			forgetShadows(p)
			c.DrawShadow(dialog, gfx.Pt(0, 12), 40, gfx.RGBA(0, 0, 0, 120))
		}},
		{"dialog shadow 40", func() { c.DrawShadow(dialog, gfx.Pt(0, 12), 40, gfx.RGBA(0, 0, 0, 120)) }},
		{"100 card shadows", func() {
			for i := range 100 {
				c.Save()
				c.Translate(float64(20+i%10*380), float64(20+i/10*210))
				c.DrawShadow(card, gfx.Pt(0, 6), 18, gfx.RGBA(0, 0, 0, 120))
				c.Restore()
			}
		}},
		{"toast filter", func() {
			c.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.DropShadow(gfx.Pt(0, 4), 12, gfx.RGBA(0, 0, 0, 120))})
			c.FillRect(gfx.Rect{X: 1700, Y: 1900, W: 400, H: 80}, gfx.RGB(250, 250, 250))
			c.Restore()
		}},
		{"window blur 7.9", func() {
			c.BackdropFilter(new(gfx.Path).Rect(gfx.Rect{W: w, H: h}), gfx.Filter{gfx.Blur(7.9)})
		}},
		{"backdrop blur 20", func() { c.BackdropFilter(panel, gfx.Filter{gfx.Blur(20)}) }},
		{"drop shadow filter", func() {
			c.Save()
			c.ClipRect(gfx.Rect{X: 100, Y: 100, W: 1400, H: 1000})
			c.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.DropShadow(gfx.Pt(0, 8), 24, gfx.RGBA(0, 0, 0, 160))})
			c.Fill(panel, gfx.RGB(250, 250, 250))
			c.Restore()
			c.Restore()
		}},
		{"blur 256", func() { c.BackdropFilter(panel, gfx.Filter{gfx.Blur(256)}) }},
		{"blur 31", func() { c.BackdropFilter(panel, gfx.Filter{gfx.Blur(31)}) }},
	} {
		b.Run(x.name, func(b *testing.B) {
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

// Content farther than gfx.MaxFilterReach from the canvas doesn't show on a
// Surface; nor may it on the card.
func TestFarContent(t *testing.T) {
	defer hangtest.Scene(t, func() { TestFarContent(t) })()
	const w, h = 200, 60
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	black := gfx.RGB(0, 0, 0)
	for i, f := range []func(x gfx.Canvas){
		func(x gfx.Canvas) { // a drop shadow
			x.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.DropShadow(gfx.Pt(500, 0), 80, black)})
			x.FillRect(gfx.Rect{X: -700, Y: -100, W: 180, H: 300}, gfx.RGB(200, 0, 0))
			x.Restore()
		},
		func(x gfx.Canvas) { // one large blur
			x.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(256)})
			x.FillRect(gfx.Rect{X: 712, Y: -1000, W: 1000, H: 2000}, black)
			x.Restore()
		},
		func(x gfx.Canvas) { // two blurs
			x.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(120), gfx.Blur(120)})
			x.FillRect(gfx.Rect{X: 712, Y: -1000, W: 1000, H: 2000}, black)
			x.Restore()
		},
	} {
		got, want := both(t, c, f)
		if n, worst := difference(got, want, 4); n > 0 {
			t.Errorf("case %d: %d pixels, %s", i, n, worst)
		}
	}
}

// A colour matrix after a blur multiplies what the blur is off by.
func TestBlurThenContrast(t *testing.T) {
	defer hangtest.Scene(t, func() { TestBlurThenContrast(t) })()
	const w, h = 320, 240
	p := New(open(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	img := newGen(7, w, h).picture(w, h, 25)
	all := new(gfx.Path).Rect(gfx.Rect{W: w, H: h})
	for _, sigma := range []float64{6, 13, 30} {
		for _, outer := range []bool{false, true} {
			got, want := both(t, c, func(x gfx.Canvas) {
				f := gfx.Filter{gfx.Blur(sigma), gfx.Contrast(20)}
				if outer { // the matrix is that of the layer around
					x.SaveFilterLayer(1, gfx.SrcOver, f[1:])
					defer x.Restore()
					f = f[:1]
				}
				x.DrawImage(img, gfx.Rect{W: w, H: h})
				x.BackdropFilter(all, f)
			})
			// One level of the blur is up to 20 here.
			if n, worst := difference(got, want, 16); n > 600 {
				t.Errorf("sigma %v, outer %v: %d pixels, %s", sigma, outer, n, worst)
			}
		}
	}
}

// However many large blurs a filter has, its layer is no larger than what a
// Surface looks at.
func TestFilterMemory(t *testing.T) {
	defer hangtest.Scene(t, func() { TestFilterMemory(t) })()
	d := &largest{Device: open(t)}
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 100, 100)
	defer c.Close()
	begin(t, c)
	c.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(256), gfx.Blur(256), gfx.Blur(256)})
	c.FillRect(gfx.Rect{W: 5, H: 5}, gfx.RGB(1, 1, 1))
	c.Restore()
	if _, err := c.End(nil); err != nil {
		t.Fatal(err)
	}
	if most := 100 + 2*gfx.MaxFilterReach + 64; d.side > most {
		t.Errorf("a texture of %d pixels wide or high for a canvas of 100", d.side)
	}
}

type largest struct {
	device.Device
	side int
}

func (l *largest) NewTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	l.side = max(l.side, w, h)
	return l.Device.NewTexture(f, w, h, target)
}
