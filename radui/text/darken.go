package text

import (
	"math"
	"runtime"
	"slices"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Stem darkening (#192).
//
// At small sizes a stem a pixel or less wide is spread over two pixel
// columns of partial coverage and reads as thin and grey. Like FreeType's
// stem darkening, the Renderer emboldens small glyphs a little before
// rasterizing: the outline grows by darken(w) pixels in width and height,
// half on each side, where w is the font's vertical stem width in device
// pixels and darken is FreeType's default darkening curve (its
// darkening-parameters 500,400 1000,275 1667,275 2333,0: stems of half a
// pixel get 0.4 px, of 1 to 1.667 px 0.275 px, of 2.333 px or more
// none), so heavy weights and big sizes are left alone. On top of the
// curve, darkening is full up to 14 device pixels per em and fades out
// by 18, so it only touches small text. By default only dark text on
// Linux and the BSDs has it (textLook). macOS widens strokes its own way
// (macBold), native text on Windows has none, and since glyphs grow
// downwards too, it puts a grey row under the baseline.

// stemDarkenDefault is whether stem darkening is on when
// Renderer.NoStemDarkening is false.
var stemDarkenDefault = runtime.GOOS != "darwin"

const (
	darkenFull = 14 // device px per em up to which darkening is full
	darkenNone = 18 // and from which there is none
)

// macLevels is how much wider macOS draws strokes than their outlines, as
// a share of the em, for each macLevel, and macBoldMax is the most it adds
// in device pixels. Measured from the ink of AppKit's text (macOS 27.3) in
// Helvetica Neue and its bold at 11 to 192 pixels per em: the widening
// that gives the same ink grows with the em up to macBoldMax and is the
// same for both weights.
var macLevels = [5]float64{0.013, 0.019, 0.024, 0.0285, 0.0335}

const macBoldMax = 0.69

// macLevel returns the index in macLevels for text in fg: its luminance in
// linear light, in quarters. AppKit changes the weight at exactly these
// colours: greys 100, 165, 208 and 241, red 202, green 117, 192 and 241.
func macLevel(fg gfx.Color) uint8 {
	lin := func(c uint8) float64 {
		v := float64(c) / 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return uint8(math.Round(4 * (0.2126*lin(fg.R) + 0.7152*lin(fg.G) + 0.0722*lin(fg.B))))
}

// macBold returns the widening in device pixels at ppem device pixels per
// em for a macLevel.
func macBold(ppem float64, level uint8) float64 {
	return min(macLevels[level]*ppem, macBoldMax)
}

// darkenCurve is FreeType's default darkening curve: stem width to
// emboldening, both in device pixels.
var darkenCurve = [4][2]float64{{0.5, 0.4}, {1, 0.275}, {1.667, 0.275}, {2.333, 0}}

// darkenAmount returns the emboldening in device pixels for font f at
// ppem device pixels per em.
func darkenAmount(f *Font, ppem float64) float64 {
	if ppem >= darkenNone || ppem <= 0 {
		return 0
	}
	w := f.stemWidth() / f.data().upem * ppem
	c := darkenCurve
	var d float64
	switch {
	case w <= c[0][0]:
		d = c[0][1]
	case w >= c[3][0]:
		return 0
	default:
		for i := 1; i < 4; i++ {
			if w <= c[i][0] {
				t := (w - c[i-1][0]) / (c[i][0] - c[i-1][0])
				d = c[i-1][1] + t*(c[i][1]-c[i-1][1])
				break
			}
		}
	}
	if ppem > darkenFull {
		d *= (darkenNone - ppem) / (darkenNone - darkenFull)
	}
	return d
}

// stemWidth returns the font's vertical stem width in font units, once
// measured: the width of the first stroke of 'l' (or 'I') across half
// its x-height (or of its cap height, or a quarter em), or 8% of the em
// when neither glyph has one, clamped to 2% to 30% of the em.
func (f *Font) stemWidth() float64 {
	if f.upright != nil {
		return f.upright.stemWidth()
	}
	f.stemOnce.Do(func() {
		d := f.data()
		f.stem = 0.08 * d.upem
		y := float64(d.metrics.XHeight) / 2
		if y <= 0 {
			y = float64(d.metrics.CapHeight) / 2
		}
		if y <= 0 {
			y = d.upem / 4
		}
		var o sfnt.Outline
		for _, r := range []rune{'l', 'I'} {
			id := f.glyph(r)
			if id == 0 || d.sf.LoadGlyph(id, &o) != nil {
				continue
			}
			if w, ok := crossingWidth(o.Segments, y); ok {
				f.stem = min(max(w, 0.02*d.upem), 0.3*d.upem)
				break
			}
		}
	})
	return f.stem
}

// crossingWidth returns the distance between the first two crossings of
// the outline with the horizontal line at y, curves flattened.
func crossingWidth(segs []sfnt.Segment, y float64) (float64, bool) {
	var xs []float64
	var start, cur sfnt.Point
	line := func(a, b sfnt.Point) {
		ay, by := float64(a.Y), float64(b.Y)
		if (ay <= y) == (by <= y) {
			return
		}
		t := (y - ay) / (by - ay)
		xs = append(xs, float64(a.X)+t*float64(b.X-a.X))
	}
	const steps = 8
	for _, s := range segs {
		switch s.Op {
		case sfnt.MoveTo:
			line(cur, start)
			start, cur = s.Args[0], s.Args[0]
			continue
		case sfnt.LineTo:
			line(cur, s.Args[0])
			cur = s.Args[0]
		case sfnt.QuadTo:
			p0, p1, p2 := cur, s.Args[0], s.Args[1]
			prev := p0
			for i := 1; i <= steps; i++ {
				t := float32(i) / steps
				u := 1 - t
				p := sfnt.Point{X: u*u*p0.X + 2*u*t*p1.X + t*t*p2.X, Y: u*u*p0.Y + 2*u*t*p1.Y + t*t*p2.Y}
				line(prev, p)
				prev = p
			}
			cur = p2
		case sfnt.CubicTo:
			p0, p1, p2, p3 := cur, s.Args[0], s.Args[1], s.Args[2]
			prev := p0
			for i := 1; i <= steps; i++ {
				t := float32(i) / steps
				u := 1 - t
				p := sfnt.Point{
					X: u*u*u*p0.X + 3*u*u*t*p1.X + 3*u*t*t*p2.X + t*t*t*p3.X,
					Y: u*u*u*p0.Y + 3*u*u*t*p1.Y + 3*u*t*t*p2.Y + t*t*t*p3.Y,
				}
				line(prev, p)
				prev = p
			}
			cur = p3
		}
	}
	line(cur, start)
	if len(xs) < 2 {
		return 0, false
	}
	slices.Sort(xs)
	return xs[1] - xs[0], xs[1] > xs[0]
}

// embolden grows the outline by s font units in width and height, moving
// each point (control points too) outwards along the bisector of its two
// edges' normals so that each edge moves out by s/2. Sharp corners move
// at most 2s, and a point between edges that turn back on themselves is
// left in place. With xOnly, heights do not change: each point moves by
// the horizontal part only.
func embolden(segs []sfnt.Segment, s float64, xOnly bool, pts *[]sfnt.Point, idx *[][2]int) {
	if s <= 0 || len(segs) == 0 {
		return
	}
	// Orientation: outer contours of TrueType outlines run clockwise and
	// of CFF ones counterclockwise (y up); the outline's total signed
	// area says which this one uses.
	area := 0.0
	forContours(segs, pts, idx, func(p []sfnt.Point, _ [][2]int) {
		for i := range p {
			a, b := p[i], p[(i+1)%len(p)]
			area += float64(a.X)*float64(b.Y) - float64(b.X)*float64(a.Y)
		}
	})
	sign := 1.0 // counterclockwise: the outward normal of (dx, dy) is (dy, -dx)
	if area < 0 {
		sign = -1
	}
	h := s / 2
	forContours(segs, pts, idx, func(p []sfnt.Point, at [][2]int) {
		n := len(p)
		if n < 3 {
			return
		}
		shift := make([][2]float64, n)
		for i := range p {
			// The nearest distinct points before and after.
			j := (i + n - 1) % n
			for j != i && p[j] == p[i] {
				j = (j + n - 1) % n
			}
			k := (i + 1) % n
			for k != i && p[k] == p[i] {
				k = (k + 1) % n
			}
			if j == i || k == i {
				continue
			}
			ix, iy := float64(p[i].X-p[j].X), float64(p[i].Y-p[j].Y)
			ox, oy := float64(p[k].X-p[i].X), float64(p[k].Y-p[i].Y)
			li, lo := math.Hypot(ix, iy), math.Hypot(ox, oy)
			ix, iy, ox, oy = ix/li, iy/li, ox/lo, oy/lo
			d := 1 + ix*ox + iy*oy // 1 + cos of the turn
			if d < 0.05 {
				continue // turns back on itself
			}
			bx, by := sign*(iy+oy), -sign*(ix+ox)
			sx, sy := h*bx/d, h*by/d
			if l := math.Hypot(sx, sy); l > 2*s {
				sx, sy = sx*2*s/l, sy*2*s/l
			}
			if xOnly {
				sy = 0
			}
			shift[i] = [2]float64{sx, sy}
		}
		for i, a := range at {
			pp := &segs[a[0]].Args[a[1]]
			pp.X += float32(shift[i][0])
			pp.Y += float32(shift[i][1])
		}
	})
}

// forContours calls fn with the points of each contour of segs in order
// and, for each, where it is in segs (segment, argument). A closing point
// that repeats the first stays in: embolden skips equal neighbours, so
// both move alike. The slices are reused.
func forContours(segs []sfnt.Segment, pts *[]sfnt.Point, idx *[][2]int, fn func([]sfnt.Point, [][2]int)) {
	flush := func() {
		p, at := *pts, *idx
		if len(p) > 0 {
			fn(p, at)
		}
		*pts, *idx = p[:0], at[:0]
	}
	for si, s := range segs {
		n := 1
		switch s.Op {
		case sfnt.MoveTo:
			flush()
		case sfnt.QuadTo:
			n = 2
		case sfnt.CubicTo:
			n = 3
		}
		for ai := range n {
			*pts = append(*pts, s.Args[ai])
			*idx = append(*idx, [2]int{si, ai})
		}
	}
	flush()
}
