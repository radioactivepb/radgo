package cleanup

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

func pt(x, y float64) drawing.Point { return drawing.Point{X: x, Y: y} }

func line(a, b drawing.Point) Piece { return Piece{Kind: KindLine, P0: a, P1: b} }

func arcPiece(c drawing.Point, r, a0, sweep float64) Piece {
	p := func(a float64) drawing.Point { return pt(c.X+r*math.Cos(a), c.Y+r*math.Sin(a)) }
	return Piece{Kind: KindArc, Center: c, Radius: r, P0: p(a0), P1: p(a0 + sweep), Sweep: sweep}
}

func TestMergeCollinearBucketEdges(t *testing.T) {
	// Two halves of one line, whose directions fall either side of a
	// direction bucket edge (5 µrad), were never compared.
	a := line(pt(0, 0), pt(100, 100*4.99e-6))
	b := line(pt(100, 100*4.99e-6), pt(200, 200*5.01e-6))
	if got := MergeCollinear([]Piece{a, b}, 0.01); len(got) != 1 {
		t.Errorf("straddling a bucket edge: %d lines, want 1", len(got))
	}
	// A horizontal line drawn right to left, a hair under horizontal,
	// has a direction of just under π.
	c := line(pt(0, 0), pt(100, 0))
	d := line(pt(100, 0), pt(0, 1e-4))
	if got := MergeCollinear([]Piece{c, d}, 0.01); len(got) != 1 {
		t.Errorf("across the wrap at π: %d lines, want 1", len(got))
	}
}

// Two overlapping halves of one line merge whatever its direction, drawn
// either way: directions across the whole half turn, including both
// sides of 0 and of ±w/2, where the buckets used to wrap.
func TestMergeCollinearAllDirections(t *testing.T) {
	var angs []float64
	for _, a := range []float64{0, angleBucket / 2, angleBucket, math.Pi / 4, math.Pi / 2, math.Pi} {
		for _, d := range []float64{-1.2e-6, -0.6e-6, -0.1e-6, 0, 0.1e-6, 0.6e-6, 1.2e-6} {
			angs = append(angs, a+d, a-angleBucket/2+d, -a+d)
		}
	}
	for i := 0; i < 2000; i++ {
		angs = append(angs, float64(i)*math.Pi/2000+1.7e-7*float64(i%7))
	}
	for _, a := range angs {
		for _, da := range []float64{-1e-6, 0, 1e-6} {
			u := pt(math.Cos(a), math.Sin(a))
			v := pt(math.Cos(a+da), math.Sin(a+da))
			for _, flip := range []bool{false, true} {
				p := line(u.Scale(0), u.Scale(60))
				q := line(v.Scale(40), v.Scale(100))
				if flip {
					q.P0, q.P1 = q.P1, q.P0
				}
				got := MergeCollinear([]Piece{p, q}, 0.01)
				if len(got) != 1 {
					t.Fatalf("direction %.9f and %.9f (reversed %v): %d lines, want 1", a, a+da, flip, len(got))
				}
				if l := got[0].P1.Sub(got[0].P0).Len(); math.Abs(l-100) > 0.02 {
					t.Fatalf("direction %.9f: merged length %v, want 100", a, l)
				}
			}
		}
	}
}

func TestMergeCollinearDegenerateAndHuge(t *testing.T) {
	zero := line(pt(5, 5), pt(5, 5))
	if got := MergeCollinear([]Piece{zero, line(pt(0, 0), pt(1, 0))}, 0); len(got) != 1 {
		t.Errorf("zero-length line at tol 0: %d pieces, want 1", len(got))
	}
	// Finite end points whose differences and sums overflow must not
	// reach the sort as NaN.
	huge := []Piece{line(pt(-1.5e308, 1e308), pt(1.5e308, -1e308)), line(pt(0, 0), pt(1, 1)), line(pt(2, 2), pt(3, 3))}
	if got := MergeCollinear(huge, 0.01); len(got) != 3 && len(got) != 2 {
		t.Errorf("%d pieces", len(got))
	}
}

func TestMergeArcsExactAndDegenerate(t *testing.T) {
	// With tol 0 every centre and radius quantised to the same key, so
	// unrelated arcs were merged into the first one.
	arcs := []Piece{arcPiece(pt(0, 0), 10, 0, math.Pi/2), arcPiece(pt(100, 0), 20, 0, math.Pi/2)}
	for _, tol := range []float64{0, -1, math.NaN()} {
		if got := MergeArcs(arcs, tol); len(got) != 2 {
			t.Errorf("tol %v: %d arcs, want 2", tol, len(got))
		}
	}
	// Exactly touching arcs still merge at tol 0.
	touch := []Piece{arcPiece(pt(0, 0), 10, 0, 1), arcPiece(pt(0, 0), 10, 1, 1)}
	if got := MergeArcs(touch, 0); len(got) != 1 {
		t.Errorf("touching arcs at tol 0: %d, want 1", len(got))
	}
	// Far-apart arcs whose quantised centres overflow an int64.
	far := []Piece{arcPiece(pt(1e300, 0), 10, 0, 1), arcPiece(pt(2e300, 0), 10, 0, 1)}
	if got := MergeArcs(far, 0.01); len(got) != 2 {
		t.Errorf("far arcs: %d, want 2", len(got))
	}
	// A zero-radius arc is not a full circle.
	zr := []Piece{{Kind: KindArc, Radius: 0, Sweep: 1}, {Kind: KindArc, Radius: 0, Sweep: 2}}
	for _, p := range MergeArcs(zr, 0.01) {
		if p.IsFullCircle() {
			t.Errorf("zero-radius arcs became a full circle")
		}
	}
}

func TestUnionRingsBadEps(t *testing.T) {
	r1 := []drawing.Point{pt(0, 0), pt(1, 0), pt(1, 1), pt(0, 1)}
	r2 := []drawing.Point{pt(1, 0), pt(2, 0), pt(2, 1), pt(1, 1)}
	// eps 0 sent every point to one key, every edge cancelled and the
	// result was no loops with ok true.
	for _, eps := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if loops, ok := UnionRings([][]drawing.Point{r1, r2}, eps); ok || loops != nil {
			t.Errorf("eps %v: %v %v", eps, loops, ok)
		}
	}
	if _, ok := UnionRings([][]drawing.Point{{pt(0, 0), pt(math.NaN(), 0), pt(1, 1)}}, 0.01); ok {
		t.Error("NaN point")
	}
	if _, ok := UnionRings([][]drawing.Point{{pt(0, 0), pt(1e300, 0), pt(1, 1)}}, 0.01); ok {
		t.Error("point too large for eps")
	}
	if loops, ok := UnionRings([][]drawing.Point{r1, r2}, 1e-3); !ok || len(loops) != 1 {
		t.Errorf("good eps: %v %v", loops, ok)
	}
}

func circlePoints(c drawing.Point, r float64, n int) []drawing.Point {
	var pts []drawing.Point
	for i := 0; i < n; i++ {
		a := float64(i) * 0.05
		pts = append(pts, pt(c.X+r*math.Cos(a), c.Y+r*math.Sin(a)))
	}
	return pts
}

func countArcs(ps []Piece) (n int) {
	for _, p := range ps {
		if p.Kind == KindArc {
			n++
		}
	}
	return
}

func TestArcsFromSegmentsScaleAndOffset(t *testing.T) {
	// The collinearity tests were absolute, so the result depended on
	// the units and on how far from the origin the arc was.
	for _, tc := range []struct {
		name   string
		c      drawing.Point
		r, tol float64
	}{
		{"origin", pt(0, 0), 1, 0},
		{"1e7 away", pt(1e7, 1e7), 1, 0},
		{"1e-6 radius", pt(0, 0), 1e-6, 1e-9},
		{"1e-3 radius, 1e5 away", pt(1e5, 0), 1e-3, 1e-6},
	} {
		out := ArcsFromSegments(circlePoints(tc.c, tc.r, 20), drawing.Style{}, &ArcOptions{Tolerance: tc.tol})
		if countArcs(out) != 1 || len(out) != 1 {
			t.Errorf("%s: %d pieces, %d arcs, want one arc", tc.name, len(out), countArcs(out))
			continue
		}
		if a := out[0]; math.Abs(a.Radius-tc.r) > tc.r*1e-2 || a.Center.Dist(tc.c) > tc.r*1e-2 {
			t.Errorf("%s: arc %v r %v, want %v r %v", tc.name, a.Center, a.Radius, tc.c, tc.r)
		}
	}
	// With AbsDeviation the least-squares fit is used.
	for _, s := range []float64{1e-6, 1, 1e6} {
		pts := circlePoints(pt(3*s, 4*s), s, 20)
		out := ArcsFromSegments(pts, drawing.Style{}, &ArcOptions{Tolerance: s * 1e-4, AbsDeviation: s * 1e-4})
		if countArcs(out) != 1 {
			t.Errorf("scale %g (fit): %d arcs", s, countArcs(out))
		}
	}
}

func TestFitEllipseAxisScale(t *testing.T) {
	for _, s := range []float64{1e-6, 1, 1e6} {
		var pts []drawing.Point
		for i := 0; i < 40; i++ {
			a := float64(i) * 2 * math.Pi / 40
			pts = append(pts, pt(s*(10+3*math.Cos(a)), s*(20+2*math.Sin(a))))
		}
		c, ax, ay, dev, ok := FitEllipseAxis(pts)
		if !ok || math.Abs(ax-3*s) > 1e-6*s || math.Abs(ay-2*s) > 1e-6*s || c.Dist(pt(10*s, 20*s)) > 1e-6*s || dev > 1e-6*s {
			t.Errorf("scale %g: %v %v %v dev %v ok %v", s, c, ax, ay, dev, ok)
		}
	}
}

func TestFitCircleScale(t *testing.T) {
	for _, s := range []float64{1e-6, 1, 1e6} {
		c, r, ok := FitCircle(circlePoints(pt(s, 2*s), s, 20))
		if !ok || math.Abs(r-s) > 1e-6*s || c.Dist(pt(s, 2*s)) > 1e-6*s {
			t.Errorf("scale %g: %v %v %v", s, c, r, ok)
		}
	}
	if _, _, ok := FitCircle([]drawing.Point{pt(0, 0), pt(1e-6, 1e-6), pt(2e-6, 2e-6)}); ok {
		t.Error("collinear points at a small scale fitted")
	}
}
