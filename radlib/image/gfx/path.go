package gfx

import "math"

// FillRule decides which points are inside a self-overlapping path.
type FillRule uint8

const (
	// NonZero fills points with a non-zero winding number.
	NonZero FillRule = iota
	// EvenOdd fills points crossed an odd number of times.
	EvenOdd
)

type verb uint8

const (
	verbMove verb = iota
	verbLine
	verbQuad
	verbCubic
	verbClose
)

// Path is a sequence of subpaths made of lines and Bézier curves. The zero
// value is an empty path that fills with the NonZero rule.
type Path struct {
	// Rule is the fill rule used by Fill.
	Rule FillRule

	verbs []verb
	pts   []Point
	start Point // start of the current subpath
	cur   Point
	open  bool // a subpath is in progress
}

// NewPath returns an empty path.
func NewPath() *Path { return &Path{} }

// Reset empties the path, keeping its storage and fill rule.
func (p *Path) Reset() {
	p.verbs = p.verbs[:0]
	p.pts = p.pts[:0]
	p.open = false
}

// Empty reports whether the path has no segments.
func (p *Path) Empty() bool { return len(p.verbs) == 0 }

// CurrentPoint returns the end of the last segment.
func (p *Path) CurrentPoint() Point { return p.cur }

// MoveTo starts a new subpath at (x, y).
func (p *Path) MoveTo(x, y float64) *Path {
	pt := Point{x, y}
	if n := len(p.verbs); n > 0 && p.verbs[n-1] == verbMove {
		p.pts[len(p.pts)-1] = pt // collapse repeated moves
	} else {
		p.verbs = append(p.verbs, verbMove)
		p.pts = append(p.pts, pt)
	}
	p.start, p.cur, p.open = pt, pt, true
	return p
}

func (p *Path) ensure() {
	if !p.open {
		p.MoveTo(p.cur.X, p.cur.Y)
	}
}

// LineTo adds a straight line. Without a current subpath it starts one at
// the current point.
func (p *Path) LineTo(x, y float64) *Path {
	p.ensure()
	p.verbs = append(p.verbs, verbLine)
	p.cur = Point{x, y}
	p.pts = append(p.pts, p.cur)
	return p
}

// QuadTo adds a quadratic Bézier with control point (cx, cy).
func (p *Path) QuadTo(cx, cy, x, y float64) *Path {
	p.ensure()
	p.verbs = append(p.verbs, verbQuad)
	p.cur = Point{x, y}
	p.pts = append(p.pts, Point{cx, cy}, p.cur)
	return p
}

// CubicTo adds a cubic Bézier with control points (c1x, c1y) and (c2x, c2y).
func (p *Path) CubicTo(c1x, c1y, c2x, c2y, x, y float64) *Path {
	p.ensure()
	p.verbs = append(p.verbs, verbCubic)
	p.cur = Point{x, y}
	p.pts = append(p.pts, Point{c1x, c1y}, Point{c2x, c2y}, p.cur)
	return p
}

// Close closes the current subpath with a straight line to its start.
func (p *Path) Close() *Path {
	if p.open {
		p.verbs = append(p.verbs, verbClose)
		p.cur = p.start
		p.open = false
	}
	return p
}

// Rect adds a closed rectangle.
func (p *Path) Rect(r Rect) *Path {
	return p.MoveTo(r.X, r.Y).LineTo(r.X+r.W, r.Y).LineTo(r.X+r.W, r.Y+r.H).LineTo(r.X, r.Y+r.H).Close()
}

// kappa is the cubic control distance that best approximates a quarter
// circle of radius 1.
const kappa = 0.5522847498307936

// Ellipse adds a closed ellipse centred on (cx, cy).
func (p *Path) Ellipse(cx, cy, rx, ry float64) *Path {
	kx, ky := rx*kappa, ry*kappa
	p.MoveTo(cx+rx, cy)
	p.CubicTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	p.CubicTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	p.CubicTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	p.CubicTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	return p.Close()
}

// Circle adds a closed circle.
func (p *Path) Circle(cx, cy, r float64) *Path { return p.Ellipse(cx, cy, r, r) }

// RoundRect adds a closed rectangle with circular corners of radius rad,
// clamped to half the shorter side.
func (p *Path) RoundRect(r Rect, rad float64) *Path {
	rad = math.Min(rad, math.Min(r.W, r.H)/2)
	if rad <= 0 {
		return p.Rect(r)
	}
	k := rad * (1 - kappa)
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.W, r.Y+r.H
	p.MoveTo(x0+rad, y0)
	p.LineTo(x1-rad, y0)
	p.CubicTo(x1-k, y0, x1, y0+k, x1, y0+rad)
	p.LineTo(x1, y1-rad)
	p.CubicTo(x1, y1-k, x1-k, y1, x1-rad, y1)
	p.LineTo(x0+rad, y1)
	p.CubicTo(x0+k, y1, x0, y1-k, x0, y1-rad)
	p.LineTo(x0, y0+rad)
	p.CubicTo(x0, y0+k, x0+k, y0, x0+rad, y0)
	return p.Close()
}

// Arc adds a circular arc centred on (cx, cy) from angle start to angle end,
// in radians, measured clockwise on screen from the positive x axis. The arc
// runs in the direction of end-start. If a subpath is open, a line joins its
// current point to the start of the arc; otherwise the arc starts one.
func (p *Path) Arc(cx, cy, r, start, end float64) *Path {
	s0, c0 := math.Sincos(start)
	x0, y0 := cx+r*c0, cy+r*s0
	if p.open {
		p.LineTo(x0, y0)
	} else {
		p.MoveTo(x0, y0)
	}
	sweep := end - start
	if math.Abs(sweep) > 2*math.Pi {
		sweep = math.Copysign(2*math.Pi, sweep)
	}
	n := int(math.Ceil(math.Abs(sweep) / (math.Pi / 2)))
	if n == 0 {
		return p
	}
	step := sweep / float64(n)
	k := 4.0 / 3.0 * math.Tan(step/4)
	a := start
	for i := 0; i < n; i++ {
		sa, ca := math.Sincos(a)
		sb, cb := math.Sincos(a + step)
		p.CubicTo(
			cx+r*(ca-k*sa), cy+r*(sa+k*ca),
			cx+r*(cb+k*sb), cy+r*(sb-k*cb),
			cx+r*cb, cy+r*sb,
		)
		a += step
	}
	return p
}

// Transform applies m to every point of the path in place.
func (p *Path) Transform(m Affine) *Path {
	for i, pt := range p.pts {
		p.pts[i] = m.Apply(pt)
	}
	p.start, p.cur = m.Apply(p.start), m.Apply(p.cur)
	return p
}

// Bounds returns the bounding box of the path's points, including control
// points, so it may be larger than the drawn shape.
func (p *Path) Bounds() Rect {
	if len(p.pts) == 0 {
		return Rect{}
	}
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, pt := range p.pts {
		x0, y0 = math.Min(x0, pt.X), math.Min(y0, pt.Y)
		x1, y1 = math.Max(x1, pt.X), math.Max(y1, pt.Y)
	}
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

// polyline is one flattened subpath.
type polyline struct {
	pts    []Point
	closed bool
}

// flatten converts the path to polylines after transforming it by m.
// Curves are subdivided so no point strays more than tol from the curve.
func (p *Path) flatten(m Affine, tol float64) []polyline {
	return p.flattenInto(nil, m, tol)
}

// flattenInto is flatten appending to out[:0], reusing the point slices
// of out's polylines (up to its capacity) so repeated calls allocate only
// when a path needs more than any before it.
func (p *Path) flattenInto(out []polyline, m Affine, tol float64) []polyline {
	out = out[:0]
	var cur *polyline
	add := func(pt Point) {
		if !finite(pt) {
			return
		}
		if n := len(cur.pts); n > 0 {
			if q := cur.pts[n-1]; q == pt {
				return
			}
		}
		cur.pts = append(cur.pts, pt)
	}
	var last Point
	i := 0
	for _, v := range p.verbs {
		switch v {
		case verbMove:
			if len(out) < cap(out) {
				out = out[:len(out)+1]
				out[len(out)-1] = polyline{pts: out[len(out)-1].pts[:0]}
			} else {
				out = append(out, polyline{})
			}
			cur = &out[len(out)-1]
			last = m.Apply(p.pts[i])
			add(last)
			i++
		case verbLine:
			last = m.Apply(p.pts[i])
			add(last)
			i++
		case verbQuad:
			c, e := m.Apply(p.pts[i]), m.Apply(p.pts[i+1])
			dd := last.Sub(c.Mul(2)).Add(e).Len()
			n := segments(dd/4, tol)
			for j := 1; j < n; j++ {
				t := float64(j) / float64(n)
				add(last.Lerp(c, t).Lerp(c.Lerp(e, t), t))
			}
			add(e)
			last = e
			i += 2
		case verbCubic:
			c1, c2, e := m.Apply(p.pts[i]), m.Apply(p.pts[i+1]), m.Apply(p.pts[i+2])
			d1 := last.Sub(c1.Mul(2)).Add(c2).Len()
			d2 := c1.Sub(c2.Mul(2)).Add(e).Len()
			n := segments(0.75*math.Max(d1, d2), tol)
			for j := 1; j < n; j++ {
				t := float64(j) / float64(n)
				a, b, c := last.Lerp(c1, t), c1.Lerp(c2, t), c2.Lerp(e, t)
				ab, bc := a.Lerp(b, t), b.Lerp(c, t)
				add(ab.Lerp(bc, t))
			}
			add(e)
			last = e
			i += 3
		case verbClose:
			cur.closed = true
			if n := len(cur.pts); n > 1 && cur.pts[0] == cur.pts[n-1] {
				cur.pts = cur.pts[:n-1]
			}
			if len(cur.pts) > 0 {
				last = cur.pts[0]
			}
		}
	}
	return out
}

// segments returns how many line segments approximate a curve whose
// chord error with n segments is err/n².
func segments(err, tol float64) int {
	n := math.Ceil(math.Sqrt(err / tol))
	switch {
	case !(n >= 1):
		return 1
	case n > 1000:
		return 1000
	}
	return int(n)
}

func finite(p Point) bool {
	return !math.IsNaN(p.X) && !math.IsNaN(p.Y) && !math.IsInf(p.X, 0) && !math.IsInf(p.Y, 0)
}

// PathOp is one element of a path, as Path.Walk reports it.
type PathOp uint8

const (
	PathMoveTo  PathOp = iota // one point: the start of a subpath
	PathLineTo                // one point: the end of a line
	PathQuadTo                // two points: control, end
	PathCubicTo               // three points: two controls, end
	PathClose                 // no points: a line back to the subpath's start
)

// Walk calls fn for each element of the path in order, with its points
// (see PathOp). It is for drawing paths with another backend, such as a
// PDF or SVG writer; fn must not keep pts.
func (p *Path) Walk(fn func(op PathOp, pts []Point)) {
	i := 0
	for _, v := range p.verbs {
		switch v {
		case verbMove:
			fn(PathMoveTo, p.pts[i:i+1])
			i++
		case verbLine:
			fn(PathLineTo, p.pts[i:i+1])
			i++
		case verbQuad:
			fn(PathQuadTo, p.pts[i:i+2])
			i += 2
		case verbCubic:
			fn(PathCubicTo, p.pts[i:i+3])
			i += 3
		case verbClose:
			fn(PathClose, nil)
		}
	}
}

// Clone returns a copy of the path, for transforming without changing
// the original.
func (p *Path) Clone() *Path {
	q := *p
	q.verbs = append([]verb(nil), p.verbs...)
	q.pts = append([]Point(nil), p.pts...)
	return &q
}
