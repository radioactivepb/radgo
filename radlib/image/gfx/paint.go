package gfx

import (
	"encoding/binary"
	"math"
)

// Stop is a colour at an offset along a gradient, from 0 to 1.
type Stop struct {
	Offset float64
	Color  Color
}

// Spread says what a gradient paints beyond its first and last stop.
type Spread uint8

const (
	Pad     Spread = iota // extend the end colours
	Repeat                // start over
	Reflect               // run back and forth
)

// LinearGradient varies along the line from Start to End, given in user
// coordinates (the transform at the time of drawing applies). Stops are
// used in order; an offset smaller than the one before is raised to it,
// so two stops at one offset make a hard edge. With no stops, or with
// Start equal to End, nothing is painted.
//
// Colours are interpolated with premultiplied alpha, as CSS does, so a
// fade to transparent has no dark fringe. Unpremultiplied interpolates
// colour and alpha separately, as the HTML canvas does. Dither adds an
// ordered dither of under one level, which hides the banding of slow
// gradients over large areas (all gradient types have it).
type LinearGradient struct {
	Start, End      Point
	Stops           []Stop
	Spread          Spread
	Unpremultiplied bool
	Dither          bool
}

// RadialGradient is the HTML canvas's two-circle gradient: offset 0 is
// the circle (C0, R0) and offset 1 the circle (C1, R1), and the colour
// at a point comes from the largest circle in between, or beyond under
// Spread, that passes through it. Points no such circle reaches are not
// painted. A plain radial gradient has C0 == C1 and R0 == 0; see Radial.
type RadialGradient struct {
	C0              Point
	R0              float64
	C1              Point
	R1              float64
	Stops           []Stop
	Spread          Spread
	Unpremultiplied bool
	Dither          bool
}

// Radial returns the radial gradient of radius r around c.
func Radial(c Point, r float64, stops ...Stop) RadialGradient {
	return RadialGradient{C0: c, C1: c, R1: r, Stops: stops}
}

// ConicGradient sweeps once around Center, clockwise on screen, starting
// at Angle radians from the positive x axis (the HTML canvas's
// createConicGradient). CSS's "from" angle, measured from the top, is
// Angle = from - π/2.
type ConicGradient struct {
	Center          Point
	Angle           float64
	Stops           []Stop
	Unpremultiplied bool
	Dither          bool
}

// Pattern paints an image. Transform maps the image's pixel coordinates
// to user coordinates (the transform at the time of drawing applies on
// top); the zero Affine means the identity. RepeatX and RepeatY tile it; elsewhere outside the image nothing
// is painted. The image is sampled bilinearly unless Nearest is set.
type Pattern struct {
	Image            *Surface
	Transform        Affine
	RepeatX, RepeatY bool
	Nearest          bool
}

func (LinearGradient) isPaint() {}
func (RadialGradient) isPaint() {}
func (ConicGradient) isPaint()  {}
func (Pattern) isPaint()        {}

// lutN is the number of colours a gradient is resolved to.
const lutN = 1024

// GradientTable holds the premultiplied colours that a gradient is painted
// with: a pixel at t, from 0 to 1, gets entry int(t*1023 + 0.5). It is for
// canvases that paint elsewhere, such as on a GPU, and are to look the
// same as a Surface.
//
// Experimental: made for gfx/gpu, and may change with it.
type GradientTable struct {
	// Colors are the colours, with blue in the lowest byte, then green,
	// red and alpha.
	Colors [1024]uint32
	// Fine is nil unless the gradient is dithered. Then the colour is that
	// of this table: blue, green, red and alpha in 1/256 levels, to which
	// the pixel's threshold is added. The thresholds repeat every four
	// pixels; for the first four rows and columns of a surface they are
	//
	//	  8 136  40 168
	//	200  72 232 104
	//	 56 184  24 152
	//	248 120 216  88
	Fine *[1024][4]uint16
}

// bayer4 is the 4×4 ordered-dither threshold matrix, in 1/256 levels.
var bayer4 = [4][4]uint32{
	{8, 136, 40, 168},
	{200, 72, 232, 104},
	{56, 184, 24, 152},
	{248, 120, 216, 88},
}

// at returns the colour at t in [0, 1] for device pixel (x, y).
func (l *GradientTable) at(t float64, x, y int) uint32 {
	i := lutIndex(t)
	if l.Fine == nil {
		return l.Colors[i]
	}
	v := &l.Fine[i]
	th := bayer4[y&3][x&3]
	a := min(255, (uint32(v[3])+th)>>8)
	b := min(a, (uint32(v[0])+th)>>8)
	g := min(a, (uint32(v[1])+th)>>8)
	r := min(a, (uint32(v[2])+th)>>8)
	return b | g<<8 | r<<16 | a<<24
}

// GradientTableOptions are the fields of a gradient, such as a
// [LinearGradient], that a GradientTable depends on besides the stops.
//
// Experimental: made for gfx/gpu, and may change with it.
type GradientTableOptions struct {
	Unpremultiplied bool
	Dither          bool
}

// NewGradientTable returns the colours of a gradient with these stops. A nil
// opt stands for a gradient that sets neither field. It returns nil when
// there are no stops, as such a gradient paints nothing.
//
// Experimental: made for gfx/gpu, and may change with it.
func NewGradientTable(stops []Stop, opt *GradientTableOptions) *GradientTable {
	var set GradientTableOptions
	if opt != nil {
		set = *opt
	}
	if len(stops) == 0 {
		return nil
	}
	// Sanitize offsets: clamp to [0, 1] and make them non-decreasing.
	off := make([]float64, len(stops))
	prev := 0.0
	for i, s := range stops {
		o := s.Offset
		if math.IsNaN(o) {
			o = prev
		}
		o = clamp(o, 0, 1)
		if o < prev {
			o = prev
		}
		off[i], prev = o, o
	}
	type rgba [4]float64
	col := make([]rgba, len(stops))
	for i, s := range stops {
		c := rgba{float64(s.Color.R), float64(s.Color.G), float64(s.Color.B), float64(s.Color.A)}
		if !set.Unpremultiplied {
			a := c[3] / 255
			c[0], c[1], c[2] = c[0]*a, c[1]*a, c[2]*a
		}
		col[i] = c
	}
	lut := new(GradientTable)
	if set.Dither {
		lut.Fine = new([lutN][4]uint16)
	}
	j := 0 // stops[j] is the last stop at or before t
	for i := range lut.Colors {
		t := float64(i) / (lutN - 1)
		for j+1 < len(off) && off[j+1] <= t {
			j++
		}
		var c rgba
		switch {
		case t < off[0]:
			c = col[0]
		case j+1 >= len(off):
			c = col[len(col)-1]
		default:
			f := (t - off[j]) / (off[j+1] - off[j])
			for k := range c {
				c[k] = col[j][k] + (col[j+1][k]-col[j][k])*f
			}
		}
		if set.Unpremultiplied {
			a := c[3] / 255
			c[0], c[1], c[2] = c[0]*a, c[1]*a, c[2]*a
		}
		r, g, b, a := uint32(c[0]+0.5), uint32(c[1]+0.5), uint32(c[2]+0.5), uint32(c[3]+0.5)
		r, g, b = min(r, a), min(g, a), min(b, a)
		lut.Colors[i] = b | g<<8 | r<<16 | a<<24
		if lut.Fine != nil {
			// The thresholds average 128/256, so a pixel's mean is the
			// exact value.
			q := func(v float64) uint16 { return uint16(min(65535, math.Round(v*256))) }
			lut.Fine[i] = [4]uint16{q(c[2]), q(c[1]), q(c[0]), q(c[3])}
		}
	}
	return lut
}

// spreadT maps t into [0, 1] by the spread mode; ok is false for NaN.
func spreadT(t float64, sp Spread) (float64, bool) {
	if math.IsNaN(t) || math.IsInf(t, 0) {
		if sp == Pad && !math.IsNaN(t) {
			return clamp(t, 0, 1), true
		}
		return 0, false
	}
	switch sp {
	case Repeat:
		t -= math.Floor(t)
	case Reflect:
		t = math.Mod(math.Abs(t), 2)
		if t > 1 {
			t = 2 - t
		}
	default:
		t = clamp(t, 0, 1)
	}
	return t, true
}

func lutIndex(t float64) int { return int(t*(lutN-1) + 0.5) }

// putOver composites the packed premultiplied src, scaled by coverage k,
// over the pixel at d.
func putOver(d []byte, src uint32, k uint8) {
	if k != 255 {
		src = scale32(src, uint32(k))
	} else if src>>24 == 255 {
		binary.LittleEndian.PutUint32(d, src)
		return
	}
	if src == 0 {
		return
	}
	binary.LittleEndian.PutUint32(d, over32(binary.LittleEndian.Uint32(d), src))
}

// linearPainter: t is affine in device coordinates, t = ax*x + ay*y + c.
type linearPainter struct {
	lut       *GradientTable
	ax, ay, c float64
	spread    Spread
}

func (p *linearPainter) span(s *Surface, x, y int, cov []uint8) {
	px := s.row(x, y, len(cov))
	cy := float64(y) + 0.5
	base := p.ay*cy + p.c
	for j, k := range cov {
		if k == 0 {
			continue
		}
		t, ok := spreadT(p.ax*(float64(x+j)+0.5)+base, p.spread)
		if !ok {
			continue
		}
		putOver(px[j*4:j*4+4:j*4+4], p.lut.at(t, x+j, y), k)
	}
}

// radialPainter solves the two-circle equation per pixel in gradient
// space.
type radialPainter struct {
	lut    *GradientTable
	inv    Affine // device to gradient space
	c0     Point
	r0, dr float64
	cd     Point
	a      float64 // cd·cd - dr²
	spread Spread
}

func (p *radialPainter) t(q Point) (float64, bool) {
	pd := q.Sub(p.c0)
	b := pd.Dot(p.cd) + p.r0*p.dr
	c := pd.Dot(pd) - p.r0*p.r0
	if math.Abs(p.a) < 1e-12 {
		// One root: a ω² - 2bω + c = 0 with a = 0.
		if b == 0 {
			return 0, false
		}
		w := c / (2 * b)
		if p.r0+w*p.dr < 0 {
			return 0, false
		}
		return w, true
	}
	disc := b*b - p.a*c
	if disc < 0 {
		return 0, false
	}
	sq := math.Sqrt(disc)
	w1, w2 := (b+sq)/p.a, (b-sq)/p.a
	if w1 < w2 {
		w1, w2 = w2, w1
	}
	if p.r0+w1*p.dr >= 0 {
		return w1, true
	}
	if p.r0+w2*p.dr >= 0 {
		return w2, true
	}
	return 0, false
}

func (p *radialPainter) span(s *Surface, x, y int, cov []uint8) {
	px := s.row(x, y, len(cov))
	cy := float64(y) + 0.5
	for j, k := range cov {
		if k == 0 {
			continue
		}
		w, ok := p.t(p.inv.Apply(Point{float64(x+j) + 0.5, cy}))
		if !ok {
			continue
		}
		t, ok := spreadT(w, p.spread)
		if !ok {
			continue
		}
		putOver(px[j*4:j*4+4:j*4+4], p.lut.at(t, x+j, y), k)
	}
}

type conicPainter struct {
	lut    *GradientTable
	inv    Affine
	center Point
	angle  float64
}

func (p *conicPainter) span(s *Surface, x, y int, cov []uint8) {
	px := s.row(x, y, len(cov))
	cy := float64(y) + 0.5
	for j, k := range cov {
		if k == 0 {
			continue
		}
		q := p.inv.Apply(Point{float64(x+j) + 0.5, cy}).Sub(p.center)
		t := (math.Atan2(q.Y, q.X) - p.angle) / (2 * math.Pi)
		if math.IsNaN(t) || math.IsInf(t, 0) {
			continue
		}
		t -= math.Floor(t)
		putOver(px[j*4:j*4+4:j*4+4], p.lut.at(t, x+j, y), k)
	}
}

// patternPainter samples an image through m (device to image pixels).
type patternPainter struct {
	img     *Surface
	m       Affine
	rx, ry  bool
	nearest bool
}

func wrapIndex(i, n int, rep bool) (int, bool) {
	if rep {
		i %= n
		if i < 0 {
			i += n
		}
		return i, true
	}
	return i, i >= 0 && i < n
}

func (p *patternPainter) texel(x, y int) uint32 {
	x, okx := wrapIndex(x, p.img.W, p.rx)
	y, oky := wrapIndex(y, p.img.H, p.ry)
	if !okx || !oky {
		return 0
	}
	return binary.LittleEndian.Uint32(p.img.Pix[y*p.img.Stride+x*4:])
}

func (p *patternPainter) sample(u, v float64) (uint32, bool) {
	const lim = 1 << 30
	if !(u > -lim && u < lim && v > -lim && v < lim) {
		return 0, false
	}
	if p.nearest {
		return p.texel(int(math.Floor(u)), int(math.Floor(v))), true
	}
	u -= 0.5
	v -= 0.5
	fx, fy := math.Floor(u), math.Floor(v)
	x0, y0 := int(fx), int(fy)
	wx1 := uint32((u-fx)*256 + 0.5)
	wy1 := uint32((v-fy)*256 + 0.5)
	wx0, wy0 := 256-wx1, 256-wy1
	a, b := p.texel(x0, y0), p.texel(x0+1, y0)
	c, d := p.texel(x0, y0+1), p.texel(x0+1, y0+1)
	var out uint32
	for sh := 0; sh < 32; sh += 8 {
		top := (a>>sh&255)*wx0 + (b>>sh&255)*wx1
		bot := (c>>sh&255)*wx0 + (d>>sh&255)*wx1
		out |= ((top*wy0 + bot*wy1 + 1<<15) >> 16) << sh
	}
	return out, true
}

func (p *patternPainter) span(s *Surface, x, y int, cov []uint8) {
	px := s.row(x, y, len(cov))
	cy := float64(y) + 0.5
	for j, k := range cov {
		if k == 0 {
			continue
		}
		cx := float64(x+j) + 0.5
		src, ok := p.sample(p.m.A*cx+p.m.C*cy+p.m.E, p.m.B*cx+p.m.D*cy+p.m.F)
		if !ok {
			continue
		}
		putOver(px[j*4:j*4+4:j*4+4], src, k)
	}
}

// gradientPainter builds the painter for a non-solid paint under the
// transform xf. It returns nil when the paint draws nothing.
func derefPainter[T LinearGradient | RadialGradient | ConicGradient | Pattern](p *T, xf Affine) painter {
	if p == nil {
		return nil
	}
	return gradientPainter(Paint(any(*p).(Paint)), xf)
}

func gradientPainter(paint Paint, xf Affine) painter {
	inv, ok := xf.Invert()
	if !ok {
		return nil
	}
	// Pointers to paints satisfy Paint too (value receivers), so take
	// them as the values they point to.
	switch g := paint.(type) {
	case *LinearGradient:
		return derefPainter(g, xf)
	case *RadialGradient:
		return derefPainter(g, xf)
	case *ConicGradient:
		return derefPainter(g, xf)
	case *Pattern:
		return derefPainter(g, xf)
	case *Color:
		if g == nil {
			return nil
		}
		return solidPainter{g.premul()}
	}
	switch g := paint.(type) {
	case LinearGradient:
		d := g.End.Sub(g.Start)
		l2 := d.Dot(d)
		if !(l2 > 0) || math.IsInf(l2, 0) {
			return nil
		}
		lut := NewGradientTable(g.Stops, &GradientTableOptions{g.Unpremultiplied, g.Dither})
		if lut == nil {
			return nil
		}
		// t = (inv(p) - start)·d / l2, with inv(p) = (A x + C y + E, B x + D y + F).
		k := d.Mul(1 / l2)
		return &linearPainter{
			lut:    lut,
			ax:     inv.A*k.X + inv.B*k.Y,
			ay:     inv.C*k.X + inv.D*k.Y,
			c:      (inv.E-g.Start.X)*k.X + (inv.F-g.Start.Y)*k.Y,
			spread: g.Spread,
		}
	case RadialGradient:
		if g.R0 < 0 || g.R1 < 0 || (g.C0 == g.C1 && g.R0 == g.R1) || !finite(g.C0) || !finite(g.C1) {
			return nil
		}
		lut := NewGradientTable(g.Stops, &GradientTableOptions{g.Unpremultiplied, g.Dither})
		if lut == nil {
			return nil
		}
		cd := g.C1.Sub(g.C0)
		dr := g.R1 - g.R0
		return &radialPainter{lut: lut, inv: inv, c0: g.C0, r0: g.R0, dr: dr, cd: cd, a: cd.Dot(cd) - dr*dr, spread: g.Spread}
	case ConicGradient:
		lut := NewGradientTable(g.Stops, &GradientTableOptions{g.Unpremultiplied, g.Dither})
		if lut == nil || !finite(g.Center) {
			return nil
		}
		return &conicPainter{lut: lut, inv: inv, center: g.Center, angle: g.Angle}
	case Pattern:
		if g.Image == nil || g.Image.W == 0 || g.Image.H == 0 {
			return nil
		}
		t := g.Transform
		if t == (Affine{}) {
			t = Identity
		}
		m, ok := t.Then(xf).Invert()
		if !ok {
			return nil
		}
		return &patternPainter{img: g.Image, m: m, rx: g.RepeatX, ry: g.RepeatY, nearest: g.Nearest}
	}
	panic("gfx: unsupported paint")
}
