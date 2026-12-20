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
	pts  []gfx.Point // all runs, back to back
	ends []int       // end of each run in pts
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
	return out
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

// clipSegment cuts segment a-b to the guard box (Liang-Barsky), and
// reports false when none of it is inside. Coordinates beyond ±1e200
// are first brought to it, so differences stay finite.
func clipSegment(a, b gfx.Point) (gfx.Point, gfx.Point, bool) {
	const far = 1e200
	c := func(v float64) float64 { return max(-far, min(far, v)) }
	a, b = gfx.Point{X: c(a.X), Y: c(a.Y)}, gfx.Point{X: c(b.X), Y: c(b.Y)}
	dx, dy := b.X-a.X, b.Y-a.Y
	t0, t1 := 0.0, 1.0
	for _, e := range [4][2]float64{{-dx, a.X + guard}, {dx, guard - a.X}, {-dy, a.Y + guard}, {dy, guard - a.Y}} {
		p, q := e[0], e[1]
		if p == 0 {
			if q < 0 {
				return a, b, false
			}
			continue
		}
		r := q / p
		if p < 0 {
			t0 = max(t0, r)
		} else {
			t1 = min(t1, r)
		}
		if t0 > t1 {
			return a, b, false
		}
	}
	na, nb := a, b
	if t0 > 0 {
		na = gfx.Point{X: a.X + t0*dx, Y: a.Y + t0*dy}
	}
	if t1 < 1 {
		nb = gfx.Point{X: a.X + t1*dx, Y: a.Y + t1*dy}
	}
	return na, nb, true
}

// guard bounds plot coordinates, in logical pixels, so the rasterizer
// never sees huge values.
const guard = 1e6

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
