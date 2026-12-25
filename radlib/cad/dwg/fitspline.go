package dwg

import (
	"math"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// How the parameters of a spline through fit points follow from the points,
// the knot parameter of a SPLINE from R2013 on. Older files have chords.
const (
	knotChord   = 0 // the distance between two points
	knotSqrt    = 1 // its square root
	knotUniform = 2 // 1
)

// fitSpline gives the control points and knots of the cubic spline that passes
// through the points, with a continuous second derivative. The tangents are
// the derivatives at the two ends; a zero one leaves the end free, with no
// curvature. A point equal to the one before it is left out. ok is false if
// fewer than two are left, or if the numbers are too large.
//
// Each parameter interval h[i] goes with one Bézier piece. The derivatives m
// at the points come from the usual tridiagonal system, and the control points
// from the pieces: next to an inner point i lies the point where the line
// through the last two control points of piece i-1 reaches t[i+1].
func fitSpline(points [][3]float64, start, end [3]float64, knots int) (ctrl []drawing.Point, kv []float64, ok bool) {
	var p [][3]float64
	var h []float64
	for i, q := range points {
		if i > 0 {
			l := p[len(p)-1]
			d := math.Hypot(math.Hypot(q[0]-l[0], q[1]-l[1]), q[2]-l[2])
			if d == 0 {
				continue
			}
			switch knots {
			case knotSqrt:
				d = math.Sqrt(d)
			case knotUniform:
				d = 1
			}
			h = append(h, d)
		}
		p = append(p, q)
	}
	n := len(p)
	if n < 2 {
		return nil, nil, false
	}
	// Only X and Y are kept: the curve seen from above is the curve through
	// the points seen from above, with the same parameters.
	var m [2][]float64
	c := make([]float64, n) // the upper diagonal after elimination
	for ax := range m {
		d := make([]float64, n)
		for i := range d {
			var lo, di, up, r float64
			switch {
			case i == 0 && start != [3]float64{}:
				di, r = 1, start[ax]
			case i == 0:
				di, up, r = 2, 1, 3*(p[1][ax]-p[0][ax])/h[0]
			case i == n-1 && end != [3]float64{}:
				di, r = 1, end[ax]
			case i == n-1:
				lo, di, r = 1, 2, 3*(p[i][ax]-p[i-1][ax])/h[i-1]
			default:
				// Divided by h[i-1]+h[i], so that nothing grows.
				s := h[i-1] + h[i]
				lo, di, up = h[i]/s, 2, h[i-1]/s
				r = 3 * (lo*(p[i][ax]-p[i-1][ax])/h[i-1] + up*(p[i+1][ax]-p[i][ax])/h[i])
			}
			if i > 0 {
				di -= lo * c[i-1]
				r -= lo * d[i-1]
			}
			c[i], d[i] = up/di, r/di
		}
		for i := n - 2; i >= 0; i-- {
			d[i] -= c[i] * d[i+1]
		}
		m[ax] = d
	}
	at := func(i int, off float64) drawing.Point {
		return drawing.Point{X: p[i][0] + m[0][i]*off, Y: p[i][1] + m[1][i]*off}
	}
	ctrl = append(ctrl, at(0, 0), at(0, h[0]/3))
	kv = append(kv, 0, 0, 0, 0)
	t := 0.0
	for i := 1; i < n-1; i++ {
		t += h[i-1]
		kv = append(kv, t)
		a, b := at(i-1, h[i-1]/3), at(i, -h[i-1]/3)
		f := h[i] / h[i-1]
		ctrl = append(ctrl, drawing.Point{X: b.X + (b.X-a.X)*f, Y: b.Y + (b.Y-a.Y)*f})
	}
	t += h[n-2]
	kv = append(kv, t, t, t, t)
	ctrl = append(ctrl, at(n-1, -h[n-2]/3), at(n-1, 0))
	for _, q := range ctrl {
		if s := q.X - q.X + q.Y - q.Y + t - t; s != 0 { // not a number or infinite
			return nil, nil, false
		}
	}
	return ctrl, kv, true
}
