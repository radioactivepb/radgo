package paint

import (
	"fmt"
	"math"
	"math/rand/v2"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// gen makes random drawings.
type gen struct {
	*rand.Rand
	w, h    float64
	images  []*gfx.Surface
	masks   []*gfx.Mask
	effects bool
	plain   bool // only source-over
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
	switch g.IntN(6) {
	case 0, 1, 2:
		r = gfx.Rect{X: math.Round(r.X), Y: math.Round(r.Y), W: math.Ceil(r.W), H: math.Ceil(r.H)}
	case 3:
		half := func(v float64) float64 { return math.Round(2*v) / 2 }
		r = gfx.Rect{X: half(r.X), Y: half(r.Y), W: half(r.W), H: half(r.H)}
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
	kinds := 20
	if g.effects {
		kinds = 22 // so that there are a few
	}
	for range n {
		switch g.IntN(kinds) {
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
			// Quarter turns, mirrored and scaled as for a dense screen:
			// the middles of pixels are on the edges of texels.
			exact := []gfx.Affine{gfx.Scale(1.25, 1.25), gfx.Scale(1.5, 1.5), gfx.Scale(2, 2), {A: -1, D: 1, E: g.w}, {B: 1, C: -1, E: g.w}, {B: 1.5, C: -1.5, E: g.w}, gfx.Translate(0.5, 0.25), {A: 1}}
			n := g.IntN(2 * len(exact))
			do(func(c gfx.Canvas) {
				if n < len(exact) {
					c.SetTransform(exact[n])
				} else if turn {
					c.Translate(p.X/4, p.Y/4)
					c.Rotate(a)
					c.Scale(k, 1)
				} else {
					c.SetTransform(gfx.Identity)
				}
			}, "turn", n, turn, p, a, k)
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
			st := gfx.StrokeStyle{Width: g.Float64()*9 - 0.5, Join: gfx.Join(g.IntN(3)), Cap: gfx.Cap(g.IntN(3))}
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
		case 19, 20, 21:
			if !g.effects {
				continue
			}
			p, o, b, k := g.path(), g.point(), g.sigma()*2, g.color()
			f := g.filter()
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
	if g.plain {
		return gfx.SrcOver
	}
	switch g.IntN(4) {
	case 0:
		return gfx.BlendMode(g.IntN(int(gfx.Luminosity) + 1))
	case 1:
		return gfx.BlendMode(g.IntN(int(gfx.Plus) + 1))
	}
	return gfx.SrcOver
}

// sigma returns the standard deviation of a blur: mostly small ones, and
// sometimes none, hardly any, or the most.
func (g *gen) sigma() float64 {
	switch g.IntN(20) {
	case 0, 1:
		return 0
	case 2, 3:
		return 1e-3
	case 4:
		return gfx.MaxBlurSigma
	case 5, 6, 7, 8:
		return g.Float64() * 50
	}
	return g.Float64() * 8
}

// filter returns a chain of up to three filter functions of any kind.
func (g *gen) filter() gfx.Filter {
	var f gfx.Filter
	for range 1 + g.IntN(3) {
		a := g.Float64() * 1.5
		var x gfx.FilterFunc
		switch g.IntN(13) {
		case 0:
			x = gfx.Brightness(a)
		case 1:
			x = gfx.Contrast(a * 1.5)
		case 2:
			x = gfx.Grayscale(a)
		case 3:
			x = gfx.Sepia(a)
		case 4:
			x = gfx.Saturate(a * 2)
		case 5:
			x = gfx.HueRotate(a * 4)
		case 6:
			x = gfx.Invert(a)
		case 7:
			x = gfx.Opacity(a)
		case 8:
			// Some make what is transparent visible.
			var m [20]float64
			for i := range m {
				m[i] = g.Float64()*1.4 - 0.6
			}
			x = gfx.ColorMatrix(m)
		case 9, 10:
			x = gfx.Blur(g.sigma())
		default:
			o := g.point()
			x = gfx.DropShadow(gfx.Pt(o.X/8-9, o.Y/8-9), g.sigma()*2, g.color())
		}
		f = append(f, x)
	}
	return f
}
