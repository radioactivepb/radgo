package dwg

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// deBoor evaluates a cubic B-spline.
func deBoor(c []drawing.Point, kv []float64, t float64) drawing.Point {
	k := 3
	for k < len(c)-1 && t >= kv[k+1] {
		k++
	}
	d := append([]drawing.Point(nil), c[k-3:k+1]...)
	for r := 1; r <= 3; r++ {
		for j := 3; j >= r; j-- {
			i := k - 3 + j
			a := (t - kv[i]) / (kv[i+4-r] - kv[i])
			d[j] = drawing.Point{X: d[j-1].X*(1-a) + d[j].X*a, Y: d[j-1].Y*(1-a) + d[j].Y*a}
		}
	}
	return d[3]
}

func TestFitSpline(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	pts := [][3]float64{{0, 0, 0}, {30, 40, 0}, {30, 40, 0}, {80, 40, 0}, {80, 10, 40}, {90, 10, 40}}
	for name, tc := range map[string]struct {
		knots int
		inner []float64 // the parameters of the points
	}{
		"chord":   {knotChord, []float64{0, 50, 100, 150, 160}},
		"root":    {knotSqrt, []float64{0, math.Sqrt(50), 2 * math.Sqrt(50), 3 * math.Sqrt(50), 3*math.Sqrt(50) + math.Sqrt(10)}},
		"uniform": {knotUniform, []float64{0, 1, 2, 3, 4}},
	} {
		c, kv, ok := fitSpline(pts, [3]float64{0, 2, 0}, [3]float64{}, tc.knots)
		if !ok || len(c) != 7 || len(kv) != 11 {
			t.Fatalf("%s: %v %v %v", name, c, kv, ok)
		}
		j := 0
		for i, p := range pts {
			if i == 2 {
				continue // the repeated point
			}
			if !near(kv[j+3], tc.inner[j]) {
				t.Errorf("%s: knot %d is %v, want %v", name, j, kv[j+3], tc.inner[j])
			}
			if q := deBoor(c, kv, kv[j+3]); !near(q.X, p[0]) || !near(q.Y, p[1]) {
				t.Errorf("%s: at point %d the curve is at %v", name, i, q)
			}
			j++
		}
		// The start leaves along its tangent, the end has no curvature.
		h := kv[4]
		if !near(c[1].X, 0) || !near(c[1].Y, 2*h/3) {
			t.Errorf("%s: second control point %v", name, c[1])
		}
		e := kv[7]
		d := (e - kv[6]) / 8
		a, b, z := deBoor(c, kv, e-2*d), deBoor(c, kv, e-d), deBoor(c, kv, e)
		// The second difference of a cubic whose second derivative ends at
		// zero is half as big one step from the end as two steps away.
		a0, b0 := deBoor(c, kv, e-4*d), deBoor(c, kv, e-3*d)
		s1, s3 := a.X-2*b.X+z.X, a0.X-2*b0.X+a.X
		if math.Abs(3*s1-s3) > 1e-9 {
			t.Errorf("%s: the end is curved: %v %v", name, s1, s3)
		}
	}
	if _, _, ok := fitSpline([][3]float64{{1, 1, 0}, {1, 1, 0}}, [3]float64{}, [3]float64{}, knotChord); ok {
		t.Error("one point gave a curve")
	}
	if _, _, ok := fitSpline([][3]float64{{-1e308, 0, 0}, {1e308, 0, 0}, {0, 1, 0}}, [3]float64{}, [3]float64{}, knotChord); ok {
		t.Error("an endless interval gave a curve")
	}
}

// fitTolerance is the one kind of spline through points that Read gives
// otherwise than AutoCAD: through the points themselves.
const fitTolerance = "SPLINE that passes its points at a distance, which Read takes through them"

// looseFit reports whether g and w are such a spline, read from the DWG and
// from the DXF. The one drawing at hand has a tolerance of 1.
func looseFit(g, w drawing.Entity) bool {
	a, ok := g.(*drawing.Spline)
	b, ok2 := w.(*drawing.Spline)
	if !ok || !ok2 || a.Style != b.Style || a.Degree != b.Degree || len(a.ControlPoints) != len(b.ControlPoints) {
		return false
	}
	far := 0.0
	for i, p := range a.ControlPoints {
		far = max(far, p.Dist(b.ControlPoints[i]))
	}
	return far > 0.1 && far < 1.5
}
