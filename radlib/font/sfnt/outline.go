package sfnt

import "fmt"

// Op is a path segment operation.
type Op uint8

const (
	MoveTo  Op = iota // Args[0] is the new point
	LineTo            // Args[0] is the end point
	QuadTo            // Args[0] is the control point, Args[1] the end
	CubicTo           // Args[0], Args[1] are control points, Args[2] the end
)

// Point is a position in font units, y up.
type Point struct{ X, Y float32 }

// Segment is one step of a glyph outline. Every contour starts with a
// MoveTo and is implicitly closed back to it.
type Segment struct {
	Op   Op
	Args [3]Point
}

// Outline is a glyph outline. Reuse one across LoadGlyph calls to avoid
// allocation. An Outline holds scratch buffers once used, so do not copy
// one after first use (copy its Segments instead), and do not load into
// one from two goroutines at once.
type Outline struct {
	Segments []Segment
	pts      []Point      // scratch for point-matched composite glyphs
	s        *glyfScratch // scratch for parsing and varying glyf glyphs
	work     int
}

// Work returns about how many points and steps the last LoadGlyph into o went
// through, also if it failed. A glyph of a font from a stranger can be put
// together from thousands of parts and take a thousand times as long as a
// real one, with nothing to show for it. A program that loads many can add
// this up and stop.
//
// Experimental: new in 1.5.
func (o *Outline) Work() int { return o.work }

func (o *Outline) moveTo(p Point) {
	o.Segments = append(o.Segments, Segment{Op: MoveTo, Args: [3]Point{p}})
}
func (o *Outline) lineTo(p Point) {
	o.Segments = append(o.Segments, Segment{Op: LineTo, Args: [3]Point{p}})
}
func (o *Outline) quadTo(c, p Point) {
	o.Segments = append(o.Segments, Segment{Op: QuadTo, Args: [3]Point{c, p}})
}
func (o *Outline) cubicTo(a, b, p Point) {
	o.Segments = append(o.Segments, Segment{Op: CubicTo, Args: [3]Point{a, b, p}})
}

// Bounds returns the bounding box of every point of the outline, control
// points included.
func (o *Outline) Bounds() (xMin, yMin, xMax, yMax float32) {
	first := true
	for _, s := range o.Segments {
		n := 1
		switch s.Op {
		case QuadTo:
			n = 2
		case CubicTo:
			n = 3
		}
		for _, p := range s.Args[:n] {
			if first {
				xMin, yMin, xMax, yMax = p.X, p.Y, p.X, p.Y
				first = false
				continue
			}
			xMin, yMin = min(xMin, p.X), min(yMin, p.Y)
			xMax, yMax = max(xMax, p.X), max(yMax, p.Y)
		}
	}
	return
}

// Area returns the signed area enclosed by the outline, exact for the
// Bézier segments: positive for counter-clockwise contours (y up).
func (o *Outline) Area() float64 {
	var a float64
	var start, cur Point
	closeContour := func() {
		a += lineArea(cur, start)
	}
	for i, s := range o.Segments {
		switch s.Op {
		case MoveTo:
			if i > 0 {
				closeContour()
			}
			start, cur = s.Args[0], s.Args[0]
		case LineTo:
			a += lineArea(cur, s.Args[0])
			cur = s.Args[0]
		case QuadTo:
			a += quadArea(cur, s.Args[0], s.Args[1])
			cur = s.Args[1]
		case CubicTo:
			a += cubicArea(cur, s.Args[0], s.Args[1], s.Args[2])
			cur = s.Args[2]
		}
	}
	if len(o.Segments) > 0 {
		closeContour()
	}
	return a
}

func lineArea(p0, p1 Point) float64 {
	return (float64(p0.X)*float64(p1.Y) - float64(p1.X)*float64(p0.Y)) / 2
}

// quadArea is the integral of (x dy - y dx)/2 along a quadratic Bézier.
func quadArea(p0, p1, p2 Point) float64 {
	x0, y0, x1, y1, x2, y2 := float64(p0.X), float64(p0.Y), float64(p1.X), float64(p1.Y), float64(p2.X), float64(p2.Y)
	return (2*(x0*y1-x1*y0) + 2*(x1*y2-x2*y1) + (x0*y2 - x2*y0)) / 6
}

// cubicArea is the integral of (x dy - y dx)/2 along a cubic Bézier.
func cubicArea(p0, p1, p2, p3 Point) float64 {
	x0, y0, x1, y1 := float64(p0.X), float64(p0.Y), float64(p1.X), float64(p1.Y)
	x2, y2, x3, y3 := float64(p2.X), float64(p2.Y), float64(p3.X), float64(p3.Y)
	return (6*(x0*y1-x1*y0) + 3*(x0*y2-x2*y0) + (x0*y3 - x3*y0) +
		3*(x1*y2-x2*y1) + 3*(x1*y3-x3*y1) + 6*(x2*y3-x3*y2)) / 20
}

// LoadGlyph replaces o's contents with the outline of glyph g. At an
// instance of a variable font (see Instance) the gvar deltas are applied.
func (f *Font) LoadGlyph(g GlyphID, o *Outline) error {
	o.Segments = o.Segments[:0]
	o.work = 0
	if int(g) >= f.numGlyphs {
		return ErrNoGlyph
	}
	if f.cff != nil {
		var sc []float32
		if f.inst != nil {
			sc = f.inst.cff
		}
		return f.cff.load(int(g), o, sc)
	}
	if f.glyf == nil {
		return nil
	}
	_, err := f.loadGlyf(g, o)
	return err
}

// loadGlyf loads a glyf glyph into o and returns its left and right
// phantom points' x.
func (f *Font) loadGlyf(g GlyphID, o *Outline) ([2]float32, error) {
	o.Segments = o.Segments[:0]
	if o.s == nil {
		o.s = new(glyfScratch)
	}
	l := glyfLoader{f: f, o: o, s: o.s, vary: f.varied() && f.vf.gvar != nil}
	if d := f.glyfData(int(g)); len(d) >= 10 && d.i16(0) < 0 {
		// Only composites can match points; collect them only then.
		l.pts = o.pts[:0]
		if l.pts == nil {
			l.pts = make([]Point, 0, 64)
		}
	}
	ph, err := l.load(int(g), 0, identityXform)
	if l.pts != nil {
		o.pts = l.pts[:0]
	}
	o.s.comp = o.s.comp[:0]
	o.work = l.work + l.points + 16*l.loads
	if err != nil {
		o.Segments = o.Segments[:0]
		return ph, err
	}
	// The glyph's origin is where its left side bearing says it is: a
	// TrueType outline is placed so that its xMin lands on the hmtx left
	// side bearing (or on that of its USE_MY_METRICS component). The two
	// normally agree, but where they do not, every rasterizer (FreeType,
	// HarfBuzz, DirectWrite) moves the outline, and so must this, or the
	// glyph sits off from its advance. At an instance the left phantom
	// point has its gvar delta, so the outline moves with it.
	if dx := -ph[0]; dx != 0 && len(o.Segments) > 0 {
		for i := range o.Segments {
			a := &o.Segments[i].Args
			a[0].X += dx
			a[1].X += dx
			a[2].X += dx
		}
	}
	// Nested 2x2 component transforms can overflow float32 (each of four
	// 0x7FFF entries doubles the scale), and Inf - Inf gives NaN. As for
	// CFF, a glyph whose points are not finite is malformed: such points
	// would reach rasterizers as loop bounds and give side bearings that
	// differ by architecture.
	for _, s := range o.Segments {
		for _, p := range s.Args {
			if !finite(p.X) || !finite(p.Y) {
				o.Segments = o.Segments[:0]
				return ph, fmt.Errorf("%w: glyph coordinate overflow", ErrMalformed)
			}
		}
	}
	return ph, nil
}

// finite reports whether x is neither infinite nor NaN.
func finite(x float32) bool { return x-x == 0 }

// leftSideBearing returns glyph g's left side bearing from hmtx, and
// whether the table actually holds one for it.
func (f *Font) leftSideBearing(g int) (int, bool) {
	if g < 0 || g >= f.numGlyphs || f.numHMetrics == 0 {
		return 0, false
	}
	off := 4*g + 2
	if g >= f.numHMetrics {
		off = 4*f.numHMetrics + 2*(g-f.numHMetrics)
	}
	if off+2 > len(f.hmtx) {
		return 0, false
	}
	return int(f.hmtx.i16(off)), true
}
