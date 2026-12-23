package geom

import (
	"math"
	"math/rand/v2"
	"testing"
)

func geomRandPt(r *rand.Rand, s float64) Point {
	return Pt((r.Float64()-0.5)*s, (r.Float64()-0.5)*s)
}

func geomRandCubic(r *rand.Rand) CubicBez {
	c := CubicBez{geomRandPt(r, 100), geomRandPt(r, 100), geomRandPt(r, 100), geomRandPt(r, 100)}
	switch r.IntN(6) {
	case 0:
		c.P1 = c.P0 // degenerate end tangent
	case 1:
		c.P2 = c.P1 // possible cusp
	case 2:
		c = CubicBez{Pt(0, 0), Pt(100, 100), Pt(0, 100), Pt(100, 0)} // cusp-free loop
	}
	return c
}

// geomPolyDist returns the distance from p to the polyline pts.
func geomPolyDist(pts []Point, p Point) float64 {
	q, i, _ := Polyline(pts).Closest(p)
	if i < 0 {
		return math.Inf(1)
	}
	return q.Dist(p)
}

func TestCubicEvalSplit(t *testing.T) {
	r := rand.New(rand.NewPCG(13, 14))
	for range geomN(1000) {
		c := geomRandCubic(r)
		if c.Eval(0) != c.P0 || c.Eval(1) != c.P3 {
			t.Fatal("Eval ends not exact")
		}
		tt := r.Float64()
		a, b := c.Split(tt)
		if a.P3 != b.P0 || a.P3.Dist(c.Eval(tt)) > 1e-12 {
			t.Fatal("Split point")
		}
		for _, u := range []float64{0.25, 0.5, 0.75} {
			if a.Eval(u).Dist(c.Eval(u*tt)) > 1e-9 || b.Eval(u).Dist(c.Eval(tt+u*(1-tt))) > 1e-9 {
				t.Fatal("Split halves do not follow the curve")
			}
		}
		t0, t1 := r.Float64(), r.Float64()
		s := c.Sub(t0, t1)
		if s.P0.Dist(c.Eval(t0)) > 1e-9 || s.P3.Dist(c.Eval(t1)) > 1e-9 || s.Eval(0.5).Dist(c.Eval((t0+t1)/2)) > 1e-9 {
			t.Fatalf("Sub(%v, %v)", t0, t1)
		}
		d := c.Deriv()
		h := 1e-6
		num := c.Eval(0.5 + h).Sub(c.Eval(0.5 - h)).Mul(1 / (2 * h))
		if num.Dist(d.Eval(0.5)) > 1e-4*(1+num.Len()) {
			t.Fatal("Deriv")
		}
	}
}

func TestBezierBoundsAndFlatten(t *testing.T) {
	r := rand.New(rand.NewPCG(15, 16))
	for range geomN(500) {
		c := geomRandCubic(r)
		q := QuadBez{c.P0, c.P1, c.P3}
		for k, curve := range []struct {
			eval    func(float64) Point
			bounds  Rect
			flatten func(float64, []Point) []Point
			start   Point
		}{
			{c.Eval, c.Bounds(), c.Flatten, c.P0},
			{q.Eval, q.Bounds(), q.Flatten, q.P0},
		} {
			// Bounds: tight (sampling touches each side) and containing.
			sampled := EmptyRect
			for i := 0; i <= 2000; i++ {
				p := curve.eval(float64(i) / 2000)
				sampled = sampled.Extend(p)
				if !curve.bounds.Inset(-1e-9).Contains(p) {
					t.Fatalf("curve %d: point %v outside Bounds %v", k, p, curve.bounds)
				}
			}
			if curve.bounds.Min.Dist(sampled.Min) > 1e-3 || curve.bounds.Max.Dist(sampled.Max) > 1e-3 {
				t.Fatalf("curve %d: Bounds %v not tight, sampled %v", k, curve.bounds, sampled)
			}
			tol := math.Pow(10, -r.Float64()*3)
			pts := curve.flatten(tol, []Point{curve.start})
			for i := 0; i <= 500; i++ {
				p := curve.eval(float64(i) / 500)
				if d := geomPolyDist(pts, p); d > tol*(1+1e-9) {
					t.Fatalf("curve %d: flatten error %v > tol %v (%d pts)", k, d, tol, len(pts))
				}
			}
		}
	}
	// Bad tolerance and non-finite input.
	c := CubicBez{Pt(0, 0), Pt(1, 1), Pt(2, 1), Pt(3, 0)}
	if n := len(c.Flatten(0, nil)); n != DefaultMaxFlattenSegments {
		t.Errorf("tol 0 gave %d points", n)
	}
	if n := len(c.Flatten(math.NaN(), nil)); n != DefaultMaxFlattenSegments {
		t.Errorf("tol NaN gave %d points", n)
	}
	bad := CubicBez{Pt(0, 0), Pt(math.NaN(), 1), Pt(2, 1), Pt(3, 0)}
	if pts := bad.Flatten(0.1, nil); len(pts) != 1 || pts[0] != bad.P3 {
		t.Errorf("non-finite flatten %v", pts)
	}
	if n := len(c.Flatten(1e9, nil)); n != 1 {
		t.Errorf("huge tol gave %d points", n)
	}
}

func TestBezierLength(t *testing.T) {
	// A straight cubic with uneven control points has the chord length.
	c := CubicBez{Pt(0, 0), Pt(1, 0), Pt(9, 0), Pt(10, 0)}
	if l := c.Length(1e-12); math.Abs(l-10) > 1e-9 {
		t.Errorf("straight cubic length %v", l)
	}
	// Quadratic parabola y = x² from 0 to 1: length known in closed form.
	q := QuadBez{Pt(0, 0), Pt(0.5, 0), Pt(1, 1)}
	want := math.Sqrt(5)/2 + math.Asinh(2)/4
	if l := q.Length(1e-12); math.Abs(l-want) > 1e-10 {
		t.Errorf("parabola length %v want %v", l, want)
	}
	r := rand.New(rand.NewPCG(17, 18))
	for range geomN(200) {
		c := geomRandCubic(r)
		pts := c.Flatten(1e-6, []Point{c.P0})
		ref := Polyline(pts).Len()
		if l := c.Length(1e-9); math.Abs(l-ref) > 1e-4*(1+ref) {
			t.Fatalf("length %v, polyline %v", l, ref)
		}
	}
	if !math.IsNaN((CubicBez{P1: Pt(math.Inf(1), 0)}).Length(1)) {
		t.Error("Inf length")
	}
}

func TestBezierNearest(t *testing.T) {
	r := rand.New(rand.NewPCG(19, 20))
	for range geomN(500) {
		c := geomRandCubic(r)
		q := QuadBez{c.P0, c.P1, c.P3}
		p := geomRandPt(r, 150)
		ct, cd := c.Nearest(p, 1e-9)
		qt, qd := q.Nearest(p)
		if c.Eval(ct).Dist(p)-cd > 1e-9 || q.Eval(qt).Dist(p)-qd > 1e-9 {
			t.Fatal("Nearest t and dist disagree")
		}
		for i := 0; i <= 4000; i++ {
			u := float64(i) / 4000
			if d := c.Eval(u).Dist(p); d < cd-1e-8 {
				t.Fatalf("cubic: sample %v at %v nearer than Nearest %v at %v", d, u, cd, ct)
			}
			if d := q.Eval(u).Dist(p); d < qd-1e-8 {
				t.Fatalf("quad: sample %v at %v nearer than Nearest %v at %v", d, u, qd, qt)
			}
		}
	}
}

func TestBezierIntersectLine(t *testing.T) {
	r := rand.New(rand.NewPCG(21, 22))
	for range geomN(1000) {
		c := geomRandCubic(r)
		l := Line{geomRandPt(r, 100), geomRandPt(r, 100)}
		hits := c.IntersectLine(l)
		// Every sign change of the side function along the curve must
		// be near a hit, and every hit must be on both.
		prev := l.Dist(c.Eval(0))
		for i := 1; i <= 1000; i++ {
			u := float64(i) / 1000
			cur := l.Dist(c.Eval(u))
			if (prev < 0) != (cur < 0) && prev != 0 && cur != 0 {
				found := false
				for _, h := range hits {
					if h.T >= u-1e-3-1e-9 && h.T <= u+1e-9 {
						found = true
					}
				}
				if !found {
					t.Fatalf("missed crossing near t=%v; hits %v", u, hits)
				}
			}
			prev = cur
		}
		for i, h := range hits {
			if math.Abs(l.Dist(h.P)) > 1e-7 || l.A.Lerp(l.B, h.U).Dist(h.P) > 1e-7 {
				t.Fatalf("hit %+v not on line", h)
			}
			if i > 0 && hits[i-1].T >= h.T {
				t.Fatal("hits not sorted")
			}
		}
		for _, h := range c.IntersectSegment(Segment(l)) {
			if h.U < 0 || h.U > 1 {
				t.Fatalf("segment hit with U %v", h.U)
			}
		}
	}
	// Tangential touch: y = 4t(1−t)·… parabola touching y = 1 at t = 0.5.
	q := QuadBez{Pt(0, 0), Pt(1, 2), Pt(2, 0)}
	hits := q.IntersectLine(Line{Pt(-1, 1), Pt(3, 1)})
	if len(hits) != 1 || math.Abs(hits[0].T-0.5) > 1e-9 || hits[0].P.Dist(Pt(1, 1)) > 1e-9 {
		t.Errorf("tangent hits %v", hits)
	}
	// Curve on the line.
	if h := (CubicBez{Pt(0, 0), Pt(1, 0), Pt(2, 0), Pt(3, 0)}).IntersectLine(Line{Pt(0, 0), Pt(1, 0)}); h != nil {
		t.Errorf("collinear curve hits %v", h)
	}
}

func TestCubicTangentInflections(t *testing.T) {
	c := CubicBez{Pt(0, 0), Pt(0, 0), Pt(1, 1), Pt(2, 1)}
	if tg := c.Tangent(0); tg.Dist(Pt(1, 1).Normalize()) > 1e-12 {
		t.Errorf("tangent at coincident start %v", tg)
	}
	c = CubicBez{Pt(0, 0), Pt(1, 1), Pt(2, 1), Pt(2, 1)}
	if tg := c.Tangent(1); tg.Dist(Pt(1, 0)) > 1e-12 {
		t.Errorf("tangent at coincident end %v", tg)
	}
	if tg := (CubicBez{}).Tangent(0.5); tg != (Point{}) {
		t.Error("point curve tangent")
	}
	// An S curve has one inflection, at 0.5 by symmetry.
	s := CubicBez{Pt(0, 0), Pt(1, 1), Pt(2, -1), Pt(3, 0)}
	if in := s.Inflections(); len(in) != 1 || math.Abs(in[0]-0.5) > 1e-9 {
		t.Errorf("inflections %v", in)
	}
	if in := (CubicBez{Pt(0, 0), Pt(0, 1), Pt(1, 1), Pt(1, 0)}).Inflections(); len(in) != 0 {
		t.Errorf("arch inflections %v", in)
	}
}

func TestQuadMisc(t *testing.T) {
	q := QuadBez{Pt(0, 0), Pt(1, 2), Pt(2, 0)}
	c := q.Cubic()
	for _, u := range []float64{0, 0.3, 0.5, 1} {
		if q.Eval(u).Dist(c.Eval(u)) > 1e-12 {
			t.Fatal("degree elevation")
		}
	}
	if q.Reverse().Eval(0.25).Dist(q.Eval(0.75)) > 1e-12 {
		t.Error("Reverse")
	}
	m := Rotate(1).Then(Translate(3, 4))
	if q.Transform(m).Eval(0.3).Dist(m.Apply(q.Eval(0.3))) > 1e-12 {
		t.Error("Transform")
	}
	a, b := q.Split(0.5)
	if a.P2 != b.P0 || a.P2 != Pt(1, 1) {
		t.Error("Split")
	}
	if q.Sub(1, 0).Eval(0.2).Dist(q.Eval(0.8)) > 1e-12 {
		t.Error("reversed Sub")
	}
}
