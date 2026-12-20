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
// A point whose y is not finite ends a run; one that maps beyond ±guard
// logical pixels is moved to the guard. The result is valid until the
// next call.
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
		// A spike far off the plot is drawn to a point well outside
		// it, so its lines leave the plot instead of vanishing.
		px, py = max(-guard, min(guard, px)), max(-guard, min(guard, py))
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
		out = append(out, d.pts[start:e:e])
		start = e
	}
	return out
}

// guard bounds plot coordinates, in logical pixels, so the rasterizer
// never sees huge values.
const guard = 1e6

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
