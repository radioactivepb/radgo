package geom

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

// polyCrossings returns where the n-segment polylines through c and d
// (uniform in t) cross, with the sine of the crossing angle.
func polyCrossings(c, d CubicBez, n int) (pts []Point, sines []float64) {
	pc, pd := make([]Point, n+1), make([]Point, n+1)
	for i := range pc {
		t := float64(i) / float64(n)
		pc[i], pd[i] = c.Eval(t), d.Eval(t)
	}
	for i := range n {
		a := Segment{pc[i], pc[i+1]}
		box := a.Bounds()
		for j := range n {
			b := Segment{pd[j], pd[j+1]}
			if !box.Overlaps(b.Bounds()) {
				continue
			}
			if in := a.Intersect(b); in.Kind == PointIntersection {
				dup := false
				for _, p := range pts {
					if p.Dist(in.P) <= 1e-12 {
						dup = true // at a polyline vertex
					}
				}
				if dup {
					continue
				}
				u, v := a.B.Sub(a.A), b.B.Sub(b.A)
				pts = append(pts, in.P)
				sines = append(sines, math.Abs(u.Cross(v))/(u.Len()*v.Len()))
			}
		}
	}
	return pts, sines
}

// checkHits checks the documented properties of IntersectCubic's
// result and that no clear crossing of the curves is missed.
func checkHits(t *testing.T, c, d CubicBez, tol float64, hits []CurveHit, overlap bool) {
	t.Helper()
	box := BoundsOf(c.P0, c.P1, c.P2, c.P3, d.P0, d.P1, d.P2, d.P3)
	size := max(box.Dx(), box.Dy())
	eff := max(tol, cubicFloor(c, d))
	if len(hits) > 9 && !overlap {
		t.Fatalf("%d hits", len(hits))
	}
	for i, h := range hits {
		if i > 0 && h.T < hits[i-1].T {
			t.Fatalf("hits not sorted by T: %v", hits)
		}
		if !(h.T >= 0 && h.T <= 1 && h.U >= 0 && h.U <= 1) {
			t.Fatalf("parameter out of range: %+v", h)
		}
		if h.P.Dist(c.Eval(h.T)) > 1e-12*size {
			t.Fatalf("P %v is not c at T %v (%v)", h.P, h.T, c.Eval(h.T))
		}
		if g := h.P.Dist(d.Eval(h.U)); g > eff*1.001 {
			t.Fatalf("hit %+v: gap %v to d.Eval(U) is over tol %v\nc=%v\nd=%v", h, g, eff, c, d)
		}
	}
	if overlap || eff > 1e-6*size {
		// With a large tol, crossings closer than about tol merge.
		return
	}
	pts, sines := polyCrossings(c, d, 250)
	for i, x := range pts {
		if sines[i] < 0.2 {
			continue
		}
		found := false
		for _, h := range hits {
			if h.P.Dist(x) <= 1e-3*size+2*eff/sines[i] {
				found = true
			}
		}
		if !found {
			t.Fatalf("missed the crossing near %v (sin %v); hits %v\nc=%v\nd=%v", x, sines[i], hits, c, d)
		}
	}
}

// cubicFloor is IntersectCubic's smallest tol: 1e-12 of the curves'
// size, at least 2^-48 of the scale 2^k of the largest |coordinate|.
func cubicFloor(c, d CubicBez) float64 {
	box := BoundsOf(c.P0, c.P1, c.P2, c.P3, d.P0, d.P1, d.P2, d.P3)
	m := max(math.Abs(box.Min.X), math.Abs(box.Min.Y), math.Abs(box.Max.X), math.Abs(box.Max.Y))
	_, k := math.Frexp(m)
	return max(1e-12*max(box.Dx(), box.Dy()), math.Ldexp(0x1p-48, k))
}

func randomCubic(rng *rand.Rand) CubicBez {
	p := func() Point { return Pt(rng.Float64(), rng.Float64()) }
	return CubicBez{p(), p(), p(), p()}
}

func TestIntersectCubicRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(51, 52))
	n := 1000 * geomStress
	if testing.Short() {
		n = 200
	}
	for i := range n {
		c, d := randomCubic(rng), randomCubic(rng)
		tol := []float64{1e-9, 1e-6, 1e-3, 0}[i%4]
		hits, overlap := c.IntersectCubic(d, tol)
		if overlap {
			t.Fatalf("random curves overlap: %v %v", c, d)
		}
		checkHits(t, c, d, tol, hits, overlap)
		// Swapped, the same number of hits (with a large tol, two
		// crossings closer than about tol may merge one way only).
		back, _ := d.IntersectCubic(c, tol)
		if len(back) != len(hits) && tol <= 1e-6 {
			pts, _ := polyCrossings(c, d, 1000)
			t.Fatalf("%d hits one way, %d the other (polyline crossings %d)\nc=%v\nd=%v\n%v\n%v", len(hits), len(back), len(pts), c, d, hits, back)
		}
	}
}

func TestIntersectCubicCases(t *testing.T) {
	line := func(a, b Point) CubicBez { return CubicBez{a, a.Lerp(b, 1.0/3), a.Lerp(b, 2.0/3), b} }
	near := func(got, want float64) bool { return math.Abs(got-want) <= 1e-6 }

	// Nine crossings: y = 0.5 + 100(x−0.2)(x−0.5)(x−0.8) and the same
	// curve mirrored in y = x.
	wave := CubicBez{Pt(0, -7.5), Pt(1.0/3, 14.5), Pt(2.0/3, -13.5), Pt(1, 8.5)}
	turned := CubicBez{Pt(-7.5, 0), Pt(14.5, 1.0/3), Pt(-13.5, 2.0/3), Pt(8.5, 1)}
	if pts, _ := polyCrossings(wave, turned, 1000); len(pts) != 9 {
		t.Fatalf("test curves cross %d times, want 9", len(pts))
	}
	hits, overlap := wave.IntersectCubic(turned, 1e-9)
	if len(hits) != 9 || overlap {
		t.Errorf("nine crossings: %d hits, overlap %v", len(hits), overlap)
	}
	checkHits(t, wave, turned, 1e-9, hits, overlap)

	// Tangency: a parabola touching a line.
	cup := QuadBez{Pt(-1, 1), Pt(0, -1), Pt(1, 1)}.Cubic()
	flat := line(Pt(-1, 0), Pt(1, 0))
	hits, overlap = cup.IntersectCubic(flat, 1e-9)
	if len(hits) != 1 || overlap || !near(hits[0].T, 0.5) || !near(hits[0].U, 0.5) {
		t.Errorf("tangency: %v, %v", hits, overlap)
	}

	// Two crossing lines.
	hits, _ = line(Pt(0, 0), Pt(2, 2)).IntersectCubic(line(Pt(0, 2), Pt(2, 0)), 1e-12)
	if len(hits) != 1 || hits[0].P.Dist(Pt(1, 1)) > 1e-12 {
		t.Errorf("crossing lines: %v", hits)
	}

	// Overlaps.
	c := CubicBez{Pt(0, 0), Pt(1, 2), Pt(3, -1), Pt(4, 1)}
	for _, tc := range []struct {
		name string
		d    CubicBez
		t, u []float64
	}{
		{"part", c.Sub(0.2, 0.7), []float64{0.2, 0.7}, []float64{0, 1}},
		{"reversed", c.Reverse(), []float64{0, 1}, []float64{1, 0}},
		{"same", c, []float64{0, 1}, []float64{0, 1}},
		{"reversed part", c.Sub(0.3, 1).Reverse(), []float64{0.3, 1}, []float64{1, 0}},
	} {
		hits, overlap := c.IntersectCubic(tc.d, 1e-9)
		if !overlap || len(hits) != 2 || !near(hits[0].T, tc.t[0]) || !near(hits[1].T, tc.t[1]) ||
			!near(hits[0].U, tc.u[0]) || !near(hits[1].U, tc.u[1]) {
			t.Errorf("overlap %s: %v, %v", tc.name, hits, overlap)
		}
	}
	closed := CubicBez{Pt(-8, -8), Pt(-8, 1), Pt(1, -8), Pt(-8, -8)}
	if hits, overlap := closed.IntersectCubic(closed, 0); !overlap || len(hits) != 2 || hits[0].T != 0 || hits[1].T != 1 {
		t.Errorf("a closed curve with itself: %v, %v", hits, overlap)
	}
	hits, overlap = line(Pt(0, 0), Pt(3, 0)).IntersectCubic(line(Pt(2, 0), Pt(5, 0)), 1e-9)
	if !overlap || len(hits) != 2 || hits[0].P.Dist(Pt(2, 0)) > 1e-9 || hits[1].P.Dist(Pt(3, 0)) > 1e-9 {
		t.Errorf("collinear lines: %v, %v", hits, overlap)
	}

	// A degenerate cubic that is one point.
	p := c.Eval(0.3)
	hits, overlap = c.IntersectCubic(CubicBez{p, p, p, p}, 1e-9)
	if len(hits) != 1 || overlap || !near(hits[0].T, 0.3) {
		t.Errorf("point on the curve: %v, %v", hits, overlap)
	}
	q := p.Add(Pt(0, 0.01))
	if hits, _ := c.IntersectCubic(CubicBez{q, q, q, q}, 1e-9); len(hits) != 0 {
		t.Errorf("point off the curve: %v", hits)
	}
	if hits, _ := (CubicBez{p, p, p, p}).IntersectCubic(CubicBez{p, p, p, p}, 0); len(hits) != 1 {
		t.Errorf("two equal points: %v", hits)
	}

	// Curves that share only an end point.
	hits, overlap = c.IntersectCubic(CubicBez{c.P3, Pt(5, 3), Pt(6, 0), Pt(7, 2)}, 1e-9)
	if len(hits) != 1 || overlap || hits[0].T != 1 || hits[0].U != 0 {
		t.Errorf("shared end point: %v, %v", hits, overlap)
	}
	// Disjoint.
	if hits, _ := c.IntersectCubic(c.Transform(Translate(0, 10)), 1e-9); len(hits) != 0 {
		t.Errorf("disjoint: %v", hits)
	}
	// A loop crossed by a line.
	loop := CubicBez{Pt(0, 0), Pt(3, 3), Pt(-1, 3), Pt(2, 0)}
	hits, _ = loop.IntersectCubic(line(Pt(-1, 1.5), Pt(3, 1.5)), 1e-9)
	checkHits(t, loop, line(Pt(-1, 1.5), Pt(3, 1.5)), 1e-9, hits, false)
	if len(hits) != 2 {
		t.Errorf("loop and line: %v", hits)
	}
	// Curves that nearly coincide near a shared end (they differ only in
	// the last control point of c reversed, so they agree to fourth
	// order there) and also cross once: the crossing is still found.
	c4 := CubicBez{Pt(-4, -3), Pt(-8, -8), Pt(-8, -5), Pt(4, 4)}
	d4 := CubicBez{Pt(4, 4), Pt(-8, -5), Pt(-8, -8), Pt(0, 0)}
	for _, tol := range []float64{0, 1e-9, 1e-3} {
		hits, overlap := c4.IntersectCubic(d4, tol)
		if overlap || len(hits) != 2 || hits[0].P.Dist(Pt(-5.40984015, -4.6216985)) > 1e-6 || hits[1].P != Pt(4, 4) {
			t.Errorf("near coincidence, tol %g: %v, %v", tol, hits, overlap)
		}
	}
	// The same with curves that differ only in P0.
	c5 := CubicBez{Pt(6, 5), Pt(5, -8), Pt(5, 5), Pt(-8, -8)}
	d5 := CubicBez{Pt(5, 4), Pt(5, -8), Pt(5, 5), Pt(-8, -8)}
	for _, tol := range []float64{0, 1e-9, 1e-3} {
		hits, overlap := c5.IntersectCubic(d5, tol)
		if overlap || len(hits) != 2 || hits[0].P.Dist(Pt(4.70987372, -1.32873833)) > 1e-6 || hits[1].P != Pt(-8, -8) {
			t.Errorf("curves that differ in P0, tol %g: %v, %v", tol, hits, overlap)
		}
	}
	// A straight curve that doubles back over a line (x from 0 up to
	// 6t(1−t)+t³'s top, about 1.657, and back to 1): it covers x in
	// [1.2, 1.657] twice, in either argument order.
	back := CubicBez{Pt(0, 0), Pt(2, 0), Pt(2, 0), Pt(1, 0)}
	tTop := (12 - math.Sqrt(72)) / 6
	xTop := 6*tTop*(1-tTop) + tTop*tTop*tTop
	fwd := line(Pt(1.2, 0), Pt(3, 0))
	for _, swap := range []bool{false, true} {
		a, b := back, fwd
		if swap {
			a, b = b, a
		}
		// Two shared runs, out to the turning point and back, so three
		// ends: 1.2, the top, 1.2.
		hits, overlap := a.IntersectCubic(b, 1e-9)
		if !overlap || len(hits) != 3 {
			t.Fatalf("doubling back (swap %v): %v, %v", swap, hits, overlap)
		}
		var xs []float64
		for _, h := range hits {
			xs = append(xs, h.P.X)
		}
		slices.Sort(xs)
		if math.Abs(xs[0]-1.2) > 1e-9 || math.Abs(xs[1]-1.2) > 1e-9 || math.Abs(xs[2]-xTop) > 1e-6 {
			t.Errorf("doubling back (swap %v): ends at x %v, want 1.2, 1.2 and %v", swap, xs, xTop)
		}
		for _, h := range hits {
			if g := h.P.Dist(b.Eval(h.U)); g > 1e-9 {
				t.Errorf("doubling back (swap %v): gap %v at %+v", swap, g, h)
			}
		}
	}
	// A straight curve that runs out past a segment and back over it:
	// a shared part for each run, and a wobble within tol/2 of the line
	// changes nothing.
	for _, w := range [][2]float64{{0, 0}, {0.8e-6, -0.8e-6}, {1.2e-6, 1.2e-6}} {
		out := CubicBez{Pt(0, 0), Pt(3, w[0]), Pt(3, w[1]), Pt(-1, 0)}
		seg := line(Pt(-1, 0), Pt(0.5, 0))
		hits, overlap := out.IntersectCubic(seg, 1e-6)
		var xs []float64
		for _, h := range hits {
			xs = append(xs, math.Round(h.P.X*1e4)/1e4)
		}
		if !overlap || !slices.Equal(xs, []float64{0, 0.5, 0.5, -1}) {
			t.Errorf("out and back over a segment (wobble %v): %v, %v", w, hits, overlap)
		}
		checkHits(t, out, seg, 1e-6, hits, overlap)
	}
	// A straight curve that stops and goes on (its speed is zero at
	// t = 0.5) is one run.
	stop := CubicBez{Pt(0, 0), Pt(1.0/3, 0), Pt(0, 0), Pt(1.0/3, 0)}
	if hits, overlap := stop.IntersectCubic(line(Pt(0, 0), Pt(1.0/3, 0)), 1e-9); !overlap || len(hits) != 2 {
		t.Errorf("a line that stops and goes on: %v, %v", hits, overlap)
	}
	// A curve whose loop's double point lies on a line: a hit for each
	// of the two parameters at that point, in either order.
	vert := line(Pt(1, -1), Pt(1, 3))
	hits, _ = loop.IntersectCubic(vert, 1e-9)
	if len(hits) != 3 || !near(hits[1].T, 0.5) || hits[0].P.Dist(hits[2].P) > 1e-6 || near(hits[0].T, hits[2].T) {
		t.Errorf("double point on a line: %v", hits)
	}
	back2, _ := vert.IntersectCubic(loop, 1e-9)
	if len(back2) != 3 {
		t.Errorf("line through a double point: %v", back2)
	}
	// Touches: the parabola's lowest point is 0.4·tol from a line (a
	// hit), or 1.5·tol (none).
	for _, c := range []struct {
		off  float64
		want int
	}{{0.4, 1}, {1.5, 0}} {
		tol := 1e-6
		l := line(Pt(-1, -c.off*tol), Pt(1, -c.off*tol))
		if hits, _ := cup.IntersectCubic(l, tol); len(hits) != c.want {
			t.Errorf("touch at %g·tol: %v", c.off, hits)
		}
	}
	// Not finite.
	if hits, overlap := c.IntersectCubic(CubicBez{Pt(math.NaN(), 0), Pt(1, 1), Pt(2, 2), Pt(3, 3)}, 1e-9); hits != nil || overlap {
		t.Errorf("NaN: %v, %v", hits, overlap)
	}
	// Huge and tiny coordinates give the same parameters.
	for _, s := range []float64{1e300, 1e-300} {
		m := Scale(s, s)
		big, _ := wave.Transform(m).IntersectCubic(turned.Transform(m), 0)
		if len(big) != 9 {
			t.Fatalf("scale %g: %d hits", s, len(big))
		}
		for i := range big {
			if !near(big[i].T, hits9(wave, turned)[i].T) {
				t.Errorf("scale %g: hit %d at T %v", s, i, big[i].T)
			}
		}
	}
}

func hits9(c, d CubicBez) []CurveHit {
	h, _ := c.IntersectCubic(d, 0)
	return h
}

func FuzzIntersectCubic(f *testing.F) {
	f.Add(byte(0), []byte{0, 0, 3, 9, 6, 0, 9, 9, 0, 9, 3, 0, 6, 9, 9, 0})
	f.Add(byte(3), []byte{0, 0, 1, 1, 2, 2, 3, 3, 0, 0, 1, 1, 2, 2, 3, 3})
	f.Add(byte(7), []byte{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1})
	f.Fuzz(func(t *testing.T, mode byte, data []byte) {
		v := geomFuzzFloats(data)
		for len(v) < 16 {
			v = append(v, 0)
		}
		c := CubicBez{Pt(v[0], v[1]), Pt(v[2], v[3]), Pt(v[4], v[5]), Pt(v[6], v[7])}
		d := CubicBez{Pt(v[8], v[9]), Pt(v[10], v[11]), Pt(v[12], v[13]), Pt(v[14], v[15])}
		tol := []float64{0, 1e-9, 1e-3, 0.5, math.NaN(), -1, 1e-300, 10}[mode%8]
		hits, overlap := c.IntersectCubic(d, tol)
		box := BoundsOf(c.P0, c.P1, c.P2, c.P3, d.P0, d.P1, d.P2, d.P3)
		size := max(box.Dx(), box.Dy())
		if math.IsInf(size, 0) || math.IsNaN(size) || size > 1e150 {
			if len(hits) > 9 && !overlap {
				t.Fatalf("%d hits", len(hits))
			}
			return
		}
		eff := cubicFloor(c, d)
		if tol > eff {
			eff = tol
		}
		if len(hits) > 9 && !overlap {
			t.Fatalf("%d hits", len(hits))
		}
		for i, h := range hits {
			if i > 0 && h.T < hits[i-1].T {
				t.Fatalf("not sorted: %v", hits)
			}
			if !(h.T >= 0 && h.T <= 1 && h.U >= 0 && h.U <= 1) {
				t.Fatalf("parameter out of range: %+v", h)
			}
			if g := h.P.Dist(d.Eval(h.U)); g > eff*1.001+1e-300 {
				t.Fatalf("gap %v over %v: %+v (overlap %v)", g, eff, h, overlap)
			}
		}
		if overlap || size < 1e-100 || size > 1e100 || eff > 1e-6*size {
			return
		}
		// No clear crossing of the curves is missed.
		pts, sines := polyCrossings(c, d, 100)
		for i, x := range pts {
			if sines[i] < 0.3 {
				continue
			}
			found := false
			for _, h := range hits {
				if h.P.Dist(x) <= 1e-2*size {
					found = true
				}
			}
			if found {
				continue
			}
			// A polyline of 100 segments can cross where the curve passes
			// just beyond the other's end; ask a finer one.
			fine, _ := polyCrossings(c, d, 2000)
			if slices.ContainsFunc(fine, func(p Point) bool { return p.Dist(x) <= 1e-2*size }) {
				t.Fatalf("missed the crossing near %v; hits %v", x, hits)
			}
		}
	})
}

func BenchmarkIntersectCubic(b *testing.B) {
	rng := rand.New(rand.NewPCG(53, 54))
	pairs := make([][2]CubicBez, 100)
	for i := range pairs {
		pairs[i] = [2]CubicBez{randomCubic(rng), randomCubic(rng)}
	}
	for b.Loop() {
		for _, p := range pairs {
			p[0].IntersectCubic(p[1], 1e-9)
		}
	}
}

// Curves that differ only slightly along their whole length still give
// their shared ends and their crossings, in either argument order.
func TestIntersectCubicNearlyEqual(t *testing.T) {
	cases := []struct {
		name string
		c, d CubicBez
		at   []Point // points that must be among the hits
	}{
		{"one control point moved by 1e-6",
			CubicBez{Pt(5, 5), Pt(3, 1), Pt(5, 3), Pt(3, 4)},
			CubicBez{Pt(3, 4), Pt(5, 3), Pt(3.000001, 1), Pt(5, 5)},
			[]Point{Pt(5, 5), Pt(3, 4), Pt(4.00083, 2.60704)}},
		{"reversed",
			CubicBez{Pt(4, 2), Pt(5, 4), Pt(3, 0), Pt(2, 4)},
			CubicBez{Pt(2, 4), Pt(3, 0), Pt(5.000001, 4), Pt(4, 2)},
			[]Point{Pt(4, 2), Pt(2, 4)}},
	}
	for _, tc := range cases {
		for _, tol := range []float64{0, 1e-9, 1e-8} {
			for _, p := range [2][2]CubicBez{{tc.c, tc.d}, {tc.d, tc.c}} {
				hs, overlap := p[0].IntersectCubic(p[1], tol)
				if overlap {
					t.Errorf("%s, tol %g: overlap", tc.name, tol)
				}
				for _, want := range tc.at {
					if !slices.ContainsFunc(hs, func(h CurveHit) bool { return h.P.Dist(want) < 1e-5 }) {
						t.Errorf("%s, tol %g: no hit at %v in %v", tc.name, tol, want, hs)
					}
				}
			}
		}
	}

	// Two nearly equal curves that go around a loop in opposite
	// directions cross twice at the loop's start.
	c := CubicBez{Pt(2, 7), Pt(7, 0), Pt(8, 7), Pt(3, 4)}
	d := CubicBez{Pt(3, 4), Pt(8.000000000750166, 7.000000003000614),
		Pt(6.999999999572642, 2.061842413775607e-09), Pt(2.0000000008532655, 6.999999994663888)}
	hs, _ := c.IntersectCubic(d, 1e-9)
	n := 0
	for _, h := range hs {
		if h.P.Dist(Pt(4.147771, 4.563576)) < 1e-5 {
			n++
		}
	}
	if n != 2 {
		t.Errorf("opposite loops: %d hits at the crossing point, want one for each parameter: %v", n, hs)
	}

	// Random ones, against places where a dense walk along c sees it
	// change sides of d and Newton steps confirm a crossing.
	r := rand.New(rand.NewPCG(25, 6))
	found := 0
	for i := range 80 {
		v := func() Point { return Pt(float64(r.IntN(9)), float64(r.IntN(9))) }
		c := CubicBez{v(), v(), v(), v()}
		e := math.Pow(10, -2-6*r.Float64())
		move := func(p Point) Point {
			if r.IntN(2) == 0 {
				return p
			}
			return p.Add(Pt(e*(r.Float64()-0.5), e*(r.Float64()-0.5)))
		}
		d := CubicBez{move(c.P0), move(c.P1), move(c.P2), move(c.P3)}
		if i%2 == 0 {
			d = CubicBez{d.P3, d.P2, d.P1, d.P0}
		}
		tol := [3]float64{0, 1e-10, 1e-9}[i%3]
		hs, overlap := c.IntersectCubic(d, tol)
		if overlap {
			continue
		}
		dd := d.Deriv()
		pt, pu, ps := 0.0, 0.0, 0.0
		const n = 1000
		for k := range n + 1 {
			tt := float64(k) / n
			p := c.Eval(tt)
			u, dist := closestT(d, p)
			if dist < 50*max(tol, 1e-11) || u < 0.001 || u > 0.999 {
				continue
			}
			s := dd.Eval(u).Cross(p.Sub(d.Eval(u)))
			if ps*s < 0 && math.Abs(u-pu) < 0.02 && tt-pt < 0.02 && dist < 0.05 {
				x := &cubicX{c: c, d: d, tol: 1e-12}
				tx, ux, gap := (pt+tt)/2, (pu+u)/2, 0.0
				for range 20 {
					tx, ux, gap = x.newton(tx, ux, bpiece{c, 0, 1}, bpiece{d, 0, 1})
				}
				if gap <= 1e-13 && tx > pt-0.001 && tx < tt+0.001 {
					found++
					if !slices.ContainsFunc(hs, func(h CurveHit) bool { return math.Abs(h.T-tx) < 1e-5 }) {
						t.Errorf("case %d, tol %g: no hit at t=%v u=%v\nc=%v\nd=%v\nhits=%v", i, tol, tx, ux, c, d, hs)
					}
				}
			}
			pt, pu, ps = tt, u, s
		}
	}
	if found < 30 {
		t.Errorf("only %d crossings to check", found)
	}
}

// A shared piece with a cusp is an overlap at any tolerance and in
// either order, although near the cusp the nearest point of the other
// curve can be on the wrong side of it.
func TestIntersectCubicSharedCusp(t *testing.T) {
	c := CubicBez{Pt(0, 0), Pt(1, 1), Pt(0, 1), Pt(1, 0)}
	d := c.Sub(0.25, 1)
	for _, tol := range []float64{0, 1e-6, 1e-3, 1e-2} {
		for order, p := range [2][2]CubicBez{{c, d}, {d, c}} {
			hs, overlap := p[0].IntersectCubic(p[1], tol)
			if !overlap || len(hs) != 2 || hs[0].P.Dist(d.P0) > tol+1e-12 || hs[1].P.Dist(d.P3) > tol+1e-12 {
				t.Errorf("tol %g, order %d: %v, overlap %v", tol, order, hs, overlap)
			}
		}
	}
	// A closed curve and its reverse.
	e := CubicBez{Pt(0, 0), Pt(3, 2), Pt(-3, 2), Pt(0, 0)}
	if hs, overlap := e.IntersectCubic(CubicBez{e.P3, e.P2, e.P1, e.P0}, 1e-3); !overlap || len(hs) != 2 {
		t.Errorf("closed curve reversed: %v, overlap %v", hs, overlap)
	}
}

// Where one curve starts on a point the other passes twice, each pair of
// parameters is one hit, in either order.
func TestIntersectCubicNoDuplicates(t *testing.T) {
	closed := CubicBez{Pt(0, 0), Pt(3, 2), Pt(-3, 2), Pt(0, 0)}
	open := CubicBez{Pt(0, 0), Pt(1, -1), Pt(2, -1), Pt(3, -3)}
	closed2 := CubicBez{Pt(0, 0), Pt(2, -3), Pt(-1, -3), Pt(0, 0)}
	for _, tol := range []float64{0, 1e-9, 1e-6, 1e-3} {
		for _, tc := range []struct {
			c, d CubicBez
			want int
		}{{open, closed, 2}, {closed, open, 2}, {closed, closed2, 4}, {closed2, closed, 4}} {
			if hs, overlap := tc.c.IntersectCubic(tc.d, tol); overlap || len(hs) != tc.want {
				t.Errorf("tol %g: %d hits %v, overlap %v, want %d hits", tol, len(hs), hs, overlap, tc.want)
			}
		}
	}
}

// Neighbouring hits are one when two points can move along the curves
// from one to the other within 2·tol of each other, as documented.
func TestIntersectCubicJoins(t *testing.T) {
	r := rand.New(rand.NewPCG(25, 7))
	pairs := 0
	for i := range 2000 {
		tol := [2]float64{0.1, 0.01}[i%2]
		v := func() Point { return Pt(8*r.Float64(), r.Float64()) }
		c, d := CubicBez{v(), v(), v(), v()}, CubicBez{v(), v(), v(), v()}
		hs, overlap := c.IntersectCubic(d, tol)
		if overlap {
			continue
		}
		for k := 0; k+1 < len(hs); k++ {
			a, b := hs[k], hs[k+1]
			pairs++
			var ps, qs []Point
			for j := range 201 {
				f := float64(j) / 200
				ps = append(ps, c.Eval(a.T+f*(b.T-a.T)))
				qs = append(qs, d.Eval(a.U+f*(b.U-a.U)))
			}
			if discreteWalk(ps, qs) <= 1.98*tol {
				t.Errorf("tol %g: %v and %v should be one\nc=%v\nd=%v", tol, a, b, c, d)
			}
		}
	}
	if pairs < 500 {
		t.Errorf("only %d pairs", pairs)
	}
}

// discreteWalk returns the discrete Fréchet distance of the point lists:
// the smallest possible largest distance between two walkers who jump
// from point to point along them and never go back.
func discreteWalk(ps, qs []Point) float64 {
	row := make([]float64, len(qs))
	for i, p := range ps {
		diag := 0.0
		for j, q := range qs {
			best := 0.0
			switch {
			case i == 0 && j > 0:
				best = row[j-1]
			case i > 0 && j == 0:
				best = row[0]
			case i > 0:
				best = min(diag, row[j], row[j-1])
			}
			diag, row[j] = row[j], max(best, p.Dist(q))
		}
	}
	return row[len(row)-1]
}

// Two curves that go around a loop in opposite directions cross twice at
// the point where they cross themselves, also when one is moved a little
// or goes around the loop at another speed; and a narrow hairpin that
// both follow the same way is one stretch.
func TestIntersectCubicOppositeLoops(t *testing.T) {
	c := CubicBez{Pt(2, 7), Pt(7, 0), Pt(8, 7), Pt(3, 4)}
	const tol = 1e-3
	r := rand.New(rand.NewPCG(25, 8))
	for i := range 300 {
		move := func(p Point) Point {
			return p.Add(Pt(4*tol*(r.Float64()-0.5), 4*tol*(r.Float64()-0.5)))
		}
		d := CubicBez{move(c.P3), move(c.P2), move(c.P1), move(c.P0)}
		hs, overlap := c.IntersectCubic(d, tol)
		if overlap {
			continue
		}
		n := 0
		for _, h := range hs {
			if h.P.Dist(Pt(4.147771, 4.563576)) < 0.05 {
				n++
			}
		}
		if n < 2 {
			t.Errorf("case %d: %d hits at the crossing point, want 2: %v\nd=%v", i, n, hs, d)
		}
	}

	// A near-cusp: a loop far narrower than its length.
	for _, tc := range [][2]float64{{0.03, 1e-6}, {0.01, 1e-6}, {0.005, 1e-6}, {1e-4, 1e-10}} {
		e, tol := tc[0], tc[1]
		// (s², s³−e·s) for s in [−1, 1], as a Bézier curve.
		c := CubicBez{Pt(1, e-1), Pt(-1.0/3, 1+e/3), Pt(-1.0/3, -1-e/3), Pt(1, 1-e)}
		for i := range 8 {
			move := func(p Point) Point {
				return p.Add(Pt(4*tol*(r.Float64()-0.5), 4*tol*(r.Float64()-0.5)))
			}
			d := CubicBez{move(c.P3), move(c.P2), move(c.P1), move(c.P0)}
			hs, overlap := c.IntersectCubic(d, tol)
			if overlap {
				continue
			}
			n := 0
			for _, h := range hs {
				if h.P.Dist(Pt(e, 0)) < e/4 {
					n++
				}
			}
			if n < 2 {
				t.Errorf("e=%v, case %d: %d hits at the crossing point, want 2: %v", e, i, n, hs)
			}
		}
	}
}

// Thin loops run in opposite directions, with crossings far apart along
// the loop.
func TestIntersectCubicThinLoops(t *testing.T) {
	const tol = 1.08434888090683e-6
	c := CubicBez{Pt(0.9925671920439626, 0.7595497423221992), Pt(0.5865279109399552, 0.15507373461135698),
		Pt(0.5042285842466993, 0.027654144889909804), Pt(0.9925671920439626, 0.7595497423221992)}
	d := CubicBez{Pt(0.9925689737528907, 0.7595491432725404), Pt(0.5865279701414307, 0.15507203377831347),
		Pt(0.5042263223242412, 0.02765334355073926), Pt(0.992567326468206, 0.7595481801372733)}
	if hs, _ := c.IntersectCubic(d, tol); !slices.ContainsFunc(hs, func(h CurveHit) bool { return h.T < 1e-3 && h.U > 0.999 }) {
		t.Errorf("no hit at the shared end: %v", hs)
	}
	const w = 1e-8
	c = CubicBez{Pt(1, -5e-5), Pt(-1.0/3, 1.16667e-4), Pt(-1.0/3, -1.16667e-4), Pt(1, 5e-5)}
	d = CubicBez{c.P3.Add(Pt(w, w)), c.P2.Add(Pt(-w, w)), c.P1.Add(Pt(w, 0)), c.P0.Add(Pt(0, -w))}
	hs, _ := c.IntersectCubic(d, w)
	for _, want := range []float64{0.1465, 0.8535} {
		if !slices.ContainsFunc(hs, func(h CurveHit) bool { return math.Abs(h.T-want) < 1e-3 && math.Abs(h.U-want) < 1e-3 }) {
			t.Errorf("no crossing at T = U = %v: %v", want, hs)
		}
	}
}

// Cases where a crossing or an end hit was once merged into a hit that
// is not the same, or one hit was returned twice.
func TestIntersectCubicMergeCases(t *testing.T) {
	for i, tc := range []struct {
		c, d CubicBez
		tol  float64
		want [][2]float64 // parameters that must be among the hits; ends that join these are not listed
		n    int          // number of hits, or 0 to skip
	}{
		{CubicBez{Pt(1, -0.0004112550995432901), Pt(-0.5208498984622782, 5.342699352971796e-05), Pt(-0.4204749907703621, -0.0005672401036773038), Pt(1, 0.00020965150783019021)},
			CubicBez{Pt(0.9999999994893701, -0.0004112577380449244), Pt(-0.5208499008491105, 5.342483591355831e-05), Pt(-0.4204749915748219, -0.0005672401221213635), Pt(1.000000001298533, 0.00020965258289924017)},
			2.37241e-9, [][2]float64{{0.7268235, 0.7268235}}, 0},
		{CubicBez{Pt(1, -2.3378015650201186e-05), Pt(-0.9525328209504954, 2.6139779205038564e-05), Pt(-0.5785491813185636, -7.139214105830498e-05), Pt(1, 1.7492339459156942e-05)},
			CubicBez{Pt(1.0000000152089583, 1.75024190908137e-05), Pt(-0.5785491965593105, -7.138807650046425e-05), Pt(-0.9525328354060474, 2.6150470459646916e-05), Pt(1.0000000175343868, -2.337054577749513e-05)},
			1.17933e-8, [][2]float64{{0.12504, 0.15007}, {0.85003, 0.87504}, {0.65691, 0.34309}}, 0},
		{CubicBez{Pt(0.35981241090827987, 0.1875932309473931), Pt(0.225340895018033, 0.49828903876874053), Pt(0.9618971047371861, 0.6712569160755486), Pt(0.04933383890374954, 0.22447693416483028)},
			CubicBez{Pt(0.040826830225094035, 0.22441585446006346), Pt(0.9771860285005459, 0.6594236414689538), Pt(0.21533706070306072, 0.5118871579393568), Pt(0.3783333465109108, 0.21089396507770253)},
			0.0094381698296481034, [][2]float64{{0.824227667, 0.743039353}}, 0},
		{CubicBez{Pt(0.09972778793947379, 8.293400306154512e-05), Pt(0.6619028698022399, 0.00014950430643423206), Pt(0.46423209886769057, 8.488651747760136e-05), Pt(0.2652171948758154, 0.00013813020537856757)},
			CubicBez{Pt(0.4526512809978909, 0.00011661869571963883), Pt(0.4939319079312898, 0.00011834503400373869), Pt(0.45999729570412623, 0.00012210353384167137), Pt(0.2545685082607272, 0.00010322545860987097)},
			1.75739e-6, nil, 1},
		{CubicBez{Pt(0, 0), Pt(1.7, 1.9), Pt(0.8, 2.8), Pt(0.9, -0.9)},
			CubicBez{Pt(0.0001, 0.00015), Pt(1.700125, 1.899925), Pt(0.800125, 2.800125), Pt(0.90005, -0.899875)},
			1e-4, [][2]float64{{0.040443, 0.040420}, {0.521848, 0.477808}}, 2},
		{CubicBez{Pt(1, 2e-10), Pt(0, -1.5e-10), Pt(-0.2, 1e-10), Pt(1, -2e-10)},
			CubicBez{Pt(1, 2e-10), Pt(0, 2e-10), Pt(-0.2, -1.5e-10), Pt(1, -1.5e-10)},
			1e-10, [][2]float64{{0, 0}}, 2},
	} {
		hs, overlap := tc.c.IntersectCubic(tc.d, tc.tol)
		if overlap || tc.n != 0 && len(hs) != tc.n {
			t.Errorf("case %d: %d hits, want %d (overlap %v): %v", i, len(hs), tc.n, overlap, hs)
		}
		for _, w := range tc.want {
			if !slices.ContainsFunc(hs, func(h CurveHit) bool { return math.Abs(h.T-w[0]) < 1e-3 && math.Abs(h.U-w[1]) < 1e-3 }) {
				t.Errorf("case %d: no hit at %v: %v", i, w, hs)
			}
		}
	}
}

func TestWalkWithin(t *testing.T) {
	// Two walkers on a narrow hairpin at different speeds stay together;
	// around a wide loop in opposite directions they do not.
	hairpin := func(tip int, w float64) (ps []Point) {
		for k := range 49 {
			f := float64(k) / float64(tip)
			y := 0.0
			if k > tip {
				f, y = 1-float64(k-tip)/float64(48-tip), w
			}
			ps = append(ps, Pt(f, y))
		}
		return ps
	}
	a, b := hairpin(14, 0.01), hairpin(34, 0.01)
	if !walkWithin(a, b, 0.011) || walkWithin(a, b[:35], 0.5) {
		t.Error("hairpins")
	}
	// Against the discrete distance on dense points, which is at least
	// the continuous one and at most one step more.
	dense := func(ps []Point) (out []Point, step float64) {
		const n = 60
		for i := range len(ps) - 1 {
			for k := range n {
				out = append(out, ps[i].Lerp(ps[i+1], float64(k)/n))
			}
			step = max(step, ps[i].Dist(ps[i+1])/n)
		}
		return append(out, ps[len(ps)-1]), step
	}
	r := rand.New(rand.NewPCG(25, 9))
	for range 200 {
		line := func() (ps []Point) {
			for range 2 + r.IntN(5) {
				ps = append(ps, Pt(r.Float64(), r.Float64()))
			}
			return ps
		}
		p, q := line(), line()
		dp, sp := dense(p)
		dq, sq := dense(q)
		far := discreteWalk(dp, dq)
		if !walkWithin(p, q, far+1e-9) {
			t.Fatalf("not within the discrete distance %v\n%v\n%v", far, p, q)
		}
		if step := max(sp, sq); walkWithin(p, q, far-step-1e-9) {
			t.Fatalf("within %v, less than the discrete distance %v by over a step\n%v\n%v", far-step, far, p, q)
		}
	}
}
