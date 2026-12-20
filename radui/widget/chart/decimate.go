package chart

import (
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
)

// decimator turns a range of a series into polylines with at most four
// points per device pixel column: the first, the lowest, the highest
// and the last point of the column, in their order. Drawn, they cover
// the same pixels as every point would, so the cost of a paint follows
// the plot's width, not the number of points. It keeps its buffers
// between paints.
type decimator struct {
	pts   []gfx.Point // all runs, back to back
	ends  []int       // end of each run in pts
	keep  []bool      // simplify's marks
	stack [][2]int    // simplify's work
	exact bool        // tests: no simplify
}

// column is the points of one device pixel column so far.
type column struct {
	col                     float64
	first, lo, hi, last     gfx.Point
	iFirst, iLo, iHi, iLast int
	n                       int
}

// runs returns the polylines of points [i0, i1) of s, mapped to plot
// coordinates by fx and fy, at scale device pixels per logical pixel.
// A point whose y is not finite ends a run. Lines to points beyond
// ±guard logical pixels are cut at the guard, keeping their direction,
// so a spike far off the plot leaves it at the right angle. The result
// is valid until the next call.
func (d *decimator) runs(s *Series, i0, i1 int, fx, fy func(float64) float64, scale float64) [][]gfx.Point {
	d.pts, d.ends = d.pts[:0], d.ends[:0]
	if scale <= 0 {
		scale = 1
	}
	var c column
	flush := func() {
		if c.n == 0 {
			return
		}
		ia, pa, ib, pb := c.iLo, c.lo, c.iHi, c.hi
		if ia > ib {
			ia, pa, ib, pb = ib, pb, ia, pa
		}
		d.pts = append(d.pts, c.first)
		if ia != c.iFirst {
			d.pts = append(d.pts, pa)
		}
		if ib != ia && ib != c.iFirst {
			d.pts = append(d.pts, pb)
		}
		if c.iLast != ib && c.iLast != c.iFirst {
			d.pts = append(d.pts, c.last)
		}
		c.n = 0
	}
	end := func() {
		flush()
		if n := len(d.ends); n == 0 && len(d.pts) > 0 || n > 0 && d.ends[n-1] < len(d.pts) {
			d.ends = append(d.ends, len(d.pts))
		}
	}
	for i := i0; i < i1; i++ {
		x, y := s.At(i)
		px, py := fx(x), fy(y)
		if !finite(py) || !finite(px) {
			end()
			continue
		}
		p := gfx.Point{X: px, Y: py}
		col := math.Floor(px * scale)
		if c.n > 0 && col != c.col {
			flush()
		}
		if c.n == 0 {
			c = column{col: col, first: p, lo: p, hi: p, last: p, iFirst: i, iLo: i, iHi: i, iLast: i, n: 1}
			continue
		}
		if p.Y < c.lo.Y {
			c.lo, c.iLo = p, i
		}
		if p.Y > c.hi.Y {
			c.hi, c.iHi = p, i
		}
		c.last, c.iLast = p, i
		c.n++
	}
	end()
	out := make([][]gfx.Point, 0, len(d.ends))
	start := 0
	for _, e := range d.ends {
		out = d.clip(out, d.pts[start:e:e])
		start = e
	}
	// Simplify after clipping, inside the guard box, where distances
	// cannot overflow.
	for i, r := range out {
		if !d.exact {
			out[i] = d.simplify(r, simplifyTol/scale)
		}
	}
	return out
}

// simplifyTol is how far, in device pixels, a point left out by
// simplify may be from the line drawn: well under what anti-aliasing
// shows.
const simplifyTol = 0.2

// simplifyChunk bounds the points simplify looks at together, so its
// worst case (Douglas-Peucker is quadratic on unlucky input) stays
// linear in the run's length.
const simplifyChunk = 256

// simplify leaves out points within tol of the line through the points
// kept around them (Douglas-Peucker, on pieces of simplifyChunk points
// that share their ends). A smooth curve drawn from a point per pixel
// keeps a few points per bend, so stroking it costs a fraction; noisy
// data keeps nearly all. The result reuses run's array.
func (d *decimator) simplify(run []gfx.Point, tol float64) []gfx.Point {
	if len(run) < 3 || !(tol > 0) {
		return run
	}
	if cap(d.keep) < len(run) {
		d.keep = make([]bool, len(run))
	}
	keep := d.keep[:len(run)]
	clear(keep)
	for a := 0; a < len(run)-1; a += simplifyChunk {
		b := min(a+simplifyChunk, len(run)-1)
		keep[a], keep[b] = true, true
		d.stack = append(d.stack[:0], [2]int{a, b})
		for len(d.stack) > 0 {
			seg := d.stack[len(d.stack)-1]
			d.stack = d.stack[:len(d.stack)-1]
			i, far := farthest(run, seg[0], seg[1])
			if far > tol {
				keep[i] = true
				d.stack = append(d.stack, [2]int{seg[0], i}, [2]int{i, seg[1]})
			}
		}
	}
	out := run[:0]
	for i, k := range keep {
		if k {
			out = append(out, run[i])
		}
	}
	return out
}

// farthest returns the point strictly between a and b farthest from
// the segment run[a]-run[b], and its distance (0 when there is none).
func farthest(run []gfx.Point, a, b int) (int, float64) {
	p, q := run[a], run[b]
	dx, dy := q.X-p.X, q.Y-p.Y
	l2 := dx*dx + dy*dy
	best, bestD := a, 0.0
	for i := a + 1; i < b; i++ {
		r := run[i]
		var d float64
		if l2 == 0 {
			d = math.Hypot(r.X-p.X, r.Y-p.Y)
		} else {
			t := max(0, min(1, ((r.X-p.X)*dx+(r.Y-p.Y)*dy)/l2))
			d = math.Hypot(r.X-p.X-t*dx, r.Y-p.Y-t*dy)
		}
		if d > bestD {
			best, bestD = i, d
		}
	}
	return best, bestD
}

// clip appends run to out, cut to the guard box: the parts outside it
// are left out, and a run that leaves the box and comes back becomes
// two runs. Runs inside the box are appended as they are.
func (d *decimator) clip(out [][]gfx.Point, run []gfx.Point) [][]gfx.Point {
	in := func(p gfx.Point) bool { return math.Abs(p.X) <= guard && math.Abs(p.Y) <= guard }
	all := true
	for _, p := range run {
		if !in(p) {
			all = false
			break
		}
	}
	if all {
		return append(out, run)
	}
	var cur []gfx.Point
	flush := func() {
		if len(cur) > 0 {
			out = append(out, cur)
		}
		cur = nil
	}
	if len(run) == 1 {
		return out // a single point outside the box
	}
	for i := 1; i < len(run); i++ {
		a, b, ok := clipSegment(run[i-1], run[i])
		if !ok {
			flush()
			continue
		}
		if len(cur) == 0 || cur[len(cur)-1] != a {
			flush()
			cur = append(cur, a)
		}
		cur = append(cur, b)
	}
	flush()
	return out
}

// clipSegment cuts segment a-b to the guard box (Cohen-Sutherland),
// and reports false when none of it, or only a point, is inside. Each
// cut is measured from the other end, the nearer one first, so that a
// line from inside the plot to a point at 1e300 keeps its direction.
// Coordinates beyond ±1e300 are first brought to it, so differences
// stay finite.
func clipSegment(a, b gfx.Point) (gfx.Point, gfx.Point, bool) {
	const far = 1e300
	c := func(p gfx.Point) gfx.Point {
		return gfx.Point{X: max(-far, min(far, p.X)), Y: max(-far, min(far, p.Y))}
	}
	a, b = c(a), c(b)
	size := func(p gfx.Point) float64 { return max(math.Abs(p.X), math.Abs(p.Y)) }
	if oa, ob := outcode(a), outcode(b); oa != 0 && ob != 0 && oa&ob == 0 {
		// Both ends far out: measured from either, a cut is only as
		// good as the far end's precision allows, which can move the
		// line by more than the plot. Split at the point nearest the
		// origin (the plot) when that is inside, so that each cut is
		// measured from there.
		if m, ok := nearestOrigin(a, b, max(size(a), size(b))); ok && outcode(m) == 0 {
			a, _, oka := clipSegment(a, m)
			_, b, okb := clipSegment(m, b)
			return a, b, oka && okb
		}
	}
	cut := false
	for range 8 {
		oa, ob := outcode(a), outcode(b)
		if oa|ob == 0 {
			return a, b, !cut || a != b
		}
		if oa&ob != 0 {
			return a, b, false
		}
		cut = true
		if oa == 0 || ob != 0 && size(b) > size(a) {
			b = toEdge(b, a, ob)
		} else {
			a = toEdge(a, b, oa)
		}
	}
	return a, b, false
}

// nearestOrigin returns the point of segment a-b nearest (0, 0),
// measured from the end nearer the origin so that a short way along a
// long segment is not lost to rounding. The segment is first scaled by
// 1/s (its largest coordinate) so that the products cannot overflow.
func nearestOrigin(a, b gfx.Point, s float64) (gfx.Point, bool) {
	if !(s > 0) {
		return gfx.Point{}, false
	}
	if max(math.Abs(a.X), math.Abs(a.Y)) > max(math.Abs(b.X), math.Abs(b.Y)) {
		a, b = b, a
	}
	ax, ay, dx, dy := a.X/s, a.Y/s, b.X/s-a.X/s, b.Y/s-a.Y/s
	dd := dx*dx + dy*dy
	if !(dd > 0) {
		return gfx.Point{}, false
	}
	t := max(0, min(1, -(ax*dx+ay*dy)/dd))
	return gfx.Point{X: a.X + t*(b.X-a.X), Y: a.Y + t*(b.Y-a.Y)}, true
}

// Outcode bits: which sides of the guard box a point is beyond.
const (
	outLeft = 1 << iota
	outRight
	outTop
	outBottom
)

func outcode(p gfx.Point) int {
	c := 0
	if p.X < -guard {
		c |= outLeft
	} else if p.X > guard {
		c |= outRight
	}
	if p.Y < -guard {
		c |= outTop
	} else if p.Y > guard {
		c |= outBottom
	}
	return c
}

// toEdge moves p, which is beyond the sides in code, along the line
// from q to one of those sides. The fraction of the way is taken first
// and then scaled, so neither step overflows.
func toEdge(p, q gfx.Point, code int) gfx.Point {
	switch {
	case code&outTop != 0:
		return gfx.Point{X: q.X + (-guard-q.Y)/(p.Y-q.Y)*(p.X-q.X), Y: -guard}
	case code&outBottom != 0:
		return gfx.Point{X: q.X + (guard-q.Y)/(p.Y-q.Y)*(p.X-q.X), Y: guard}
	case code&outLeft != 0:
		return gfx.Point{X: -guard, Y: q.Y + (-guard-q.X)/(p.X-q.X)*(p.Y-q.Y)}
	default:
		return gfx.Point{X: guard, Y: q.Y + (guard-q.X)/(p.X-q.X)*(p.Y-q.Y)}
	}
}

// guard bounds plot coordinates, in logical pixels, so the rasterizer
// never sees huge values.
const guard = 1e6

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
