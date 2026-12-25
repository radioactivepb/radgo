package cleanup

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func circlePts(c drawing.Point, r float64, n int, a0, sweep float64) []drawing.Point {
	var pts []drawing.Point
	for i := 0; i <= n; i++ {
		a := a0 + sweep*float64(i)/float64(n)
		pts = append(pts, drawing.Point{X: c.X + r*math.Cos(a), Y: c.Y + r*math.Sin(a)})
	}
	return pts
}

func TestArcsFromSegments(t *testing.T) {
	c := drawing.Point{X: 10, Y: 5}
	got := ArcsFromSegments(circlePts(c, 3, 24, 0, math.Pi), drawing.Style{}, nil)
	if len(got) != 1 || got[0].Kind != KindArc {
		t.Fatalf("half circle: %d pieces %+v", len(got), got)
	}
	if got[0].Center.Dist(c) > 1e-9 || math.Abs(got[0].Radius-3) > 1e-9 || math.Abs(got[0].Sweep-math.Pi) > 1e-9 {
		t.Errorf("arc %+v", got[0])
	}
	// A closed run: the arc covers all but the last segment, whose turn
	// back onto the start is not part of the run.
	full := ArcsFromSegments(circlePts(c, 3, 36, 0, 2*math.Pi), drawing.Style{}, nil)
	if len(full) == 0 || full[0].Kind != KindArc || math.Abs(full[0].Sweep) < 1.9*math.Pi {
		t.Errorf("full circle: %+v", full)
	}
	// A zigzag stays lines.
	zz := []drawing.Point{{X: 0}, {X: 1, Y: 1}, {X: 2}, {X: 3, Y: 1}, {X: 4}, {X: 5, Y: 1}}
	for _, p := range ArcsFromSegments(zz, drawing.Style{}, nil) {
		if p.Kind != KindLine {
			t.Errorf("zigzag gave %v", p.Kind)
		}
	}
}

// A run whose ends are nearer than the tolerance is a circle only if it goes
// round: a corner rounded in tiny steps is a short arc.
func TestArcsFromSegmentsTinyRun(t *testing.T) {
	c := drawing.Point{X: 5, Y: 5}
	o := &ArcOptions{MaxTurn: 0.9, MaxDeviationPct: 6, Tolerance: 0.02, AbsDeviation: 0.01}
	for _, tc := range []struct {
		name  string
		pts   []drawing.Point
		opt   *ArcOptions
		round bool
	}{
		{"tiny piece of an arc", circlePts(c, 3, 6, 1, 0.005), o, false},
		{"tiny piece, defaults", circlePts(c, 1, 6, 1, 0.009), nil, false},
		{"circle", circlePts(c, 3, 24, 0, 2*math.Pi), o, true},
		{"small circle", circlePts(c, 0.1, 12, 0, 2*math.Pi), o, true},
		{"clockwise", circlePts(c, 3, 24, 0, -2*math.Pi), o, true},
		{"square", circlePts(c, 3, 4, 0, 2*math.Pi), &ArcOptions{MaxTurn: 1.6}, true},
	} {
		got := ArcsFromSegments(tc.pts, drawing.Style{}, tc.opt)
		if len(got) != 1 || got[0].Kind != KindArc || got[0].IsFullCircle() != tc.round {
			t.Errorf("%s: %+v", tc.name, got)
			continue
		}
		if p := got[0]; !tc.round && (math.Abs(p.Sweep) > 0.1 || p.P0 != tc.pts[0] || p.P1 != tc.pts[len(tc.pts)-1]) {
			t.Errorf("%s: %+v", tc.name, p)
		}
	}
}

func TestArcsFromSegmentsBounded(t *testing.T) {
	// A long smooth run must not take quadratic time: 200k vertices.
	pts := circlePts(drawing.Point{}, 1000, 200000, 0, 2*math.Pi)
	got := ArcsFromSegments(pts, drawing.Style{}, &ArcOptions{AbsDeviation: 0.01})
	if len(got) < 200000/DefaultMaxArcSegments {
		t.Errorf("%d pieces", len(got))
	}
}

func TestMergeCollinearAndJoin(t *testing.T) {
	l := func(x0, y0, x1, y1 float64) Piece {
		return Piece{Kind: KindLine, P0: drawing.Point{X: x0, Y: y0}, P1: drawing.Point{X: x1, Y: y1}}
	}
	m := MergeCollinear([]Piece{l(0, 0, 5, 0), l(4, 0, 10, 0), l(10, 0, 12, 0), l(0, 1, 3, 1)}, 0.01)
	if len(m) != 2 {
		t.Fatalf("merged to %d: %+v", len(m), m)
	}
	ch := Join([]Piece{l(0, 0, 1, 0), l(1, 0, 1, 1), l(1, 1, 0, 1), l(0, 1, 0, 0)}, 0.01)
	if len(ch) != 1 || !ch[0].Closed || len(ch[0].Pieces) != 4 {
		t.Errorf("join: %+v", ch)
	}
}

func TestJoinCrowdedPoint(t *testing.T) {
	// Many pieces meeting at one point: bounded work, no joins through it.
	var ps []Piece
	for i := 0; i < 20000; i++ {
		a := float64(i) * 2 * math.Pi / 20000
		ps = append(ps, Piece{Kind: KindLine, P1: drawing.Point{X: math.Cos(a), Y: math.Sin(a)}})
	}
	if got := Join(ps, 0.01); len(got) != len(ps) {
		t.Errorf("%d chains", len(got))
	}
}

func TestUnionRings(t *testing.T) {
	sq := func(x, y float64) []drawing.Point {
		return []drawing.Point{{X: x, Y: y}, {X: x + 1, Y: y}, {X: x + 1, Y: y + 1}, {X: x, Y: y + 1}}
	}
	loops, ok := UnionRings([][]drawing.Point{sq(0, 0), sq(1, 0), sq(0, 1)}, 1e-6)
	if !ok || len(loops) != 1 {
		t.Fatalf("ok %v loops %d", ok, len(loops))
	}
	if a := math.Abs(ringArea(loops[0])); math.Abs(a-3) > 1e-9 {
		t.Errorf("area %g", a)
	}
}

func TestFits(t *testing.T) {
	c, r, ok := FitCircle(circlePts(drawing.Point{X: 2, Y: 3}, 4, 10, 0.3, 2))
	if !ok || c.Dist(drawing.Point{X: 2, Y: 3}) > 1e-9 || math.Abs(r-4) > 1e-9 {
		t.Errorf("circle %v %g %v", c, r, ok)
	}
	var pts []drawing.Point
	for i := 0; i < 40; i++ {
		a := float64(i) * 2 * math.Pi / 40
		pts = append(pts, drawing.Point{X: 5 + 3*math.Cos(a), Y: 1 + 1.5*math.Sin(a)})
	}
	ec, ax, ay, dev, ok := FitEllipseAxis(pts)
	if !ok || ec.Dist(drawing.Point{X: 5, Y: 1}) > 1e-6 || math.Abs(ax-3) > 1e-6 || math.Abs(ay-1.5) > 1e-6 || dev > 1e-6 {
		t.Errorf("ellipse %v %g %g %g %v", ec, ax, ay, dev, ok)
	}
}

// Non-finite coordinates or tolerance once made MergeCollinear quadratic:
// 100,000 lines with a NaN took minutes. The time is compared with
// MergeCollinear on the same number of finite lines in the same process
// (testutil.CheckRatio), not with a wall-clock bound, which failed under
// -race on a loaded machine (#143). Linear code stays near or under a
// ratio of 1; the quadratic code measured 124 (non-finite coordinates)
// and 100 (NaN tolerance) at 10,000 lines.
func TestMergeCollinearNonFinite(t *testing.T) {
	nonFinite := func(n int) []Piece {
		lines := make([]Piece, 0, n)
		for i := 0; i < n; i++ {
			lines = append(lines, Piece{Kind: KindLine, P0: drawing.Point{X: math.NaN(), Y: float64(i)}, P1: drawing.Point{X: math.Inf(1), Y: float64(i + 1)}})
		}
		return lines
	}
	// Two lines that join, then n parallel lines on separate carriers.
	finiteLines := func(n int) []Piece {
		fin := []Piece{{Kind: KindLine, P1: drawing.Point{X: 1}}, {Kind: KindLine, P0: drawing.Point{X: 1}, P1: drawing.Point{X: 2}}}
		for i := 0; i < n; i++ {
			fin = append(fin, Piece{Kind: KindLine, P0: drawing.Point{Y: float64(i + 1)}, P1: drawing.Point{X: 1, Y: float64(i + 1)}})
		}
		return fin
	}
	tols := []float64{0.01, math.NaN(), math.Inf(1), -1}

	const n = 10000
	fin := finiteLines(n)
	nf := nonFinite(n)
	// Non-finite coordinates at each tolerance, against as many calls on
	// finite lines at a finite tolerance.
	testutil.CheckRatio(t, 3, func() {
		for range tols {
			MergeCollinear(fin, 0.01)
		}
	}, func() {
		for _, tol := range tols {
			MergeCollinear(nf, tol)
		}
	})
	// A NaN tolerance on finite lines against tolerance 0, which it means.
	testutil.CheckRatio(t, 3, func() { MergeCollinear(fin, 0) }, func() { MergeCollinear(fin, math.NaN()) })
	if t.Failed() {
		return // quadratic: 100,000 lines below would take minutes
	}

	lines := nonFinite(100000)
	for _, tol := range tols {
		if got := MergeCollinear(lines, tol); len(got) != len(lines) {
			t.Errorf("tol %v: %d pieces, want %d unchanged", tol, len(got), len(lines))
		}
	}
	fin = finiteLines(50000)
	if got := MergeCollinear(fin, math.NaN()); len(got) != len(fin)-1 {
		t.Errorf("NaN tolerance on finite lines: %d pieces, want %d", len(got), len(fin)-1)
	}
}

func TestMergeCollinearDeterministic(t *testing.T) {
	var in []Piece
	for i := 0; i < 8; i++ {
		st := drawing.Style{Lineweight: 5 * (i + 1)}
		in = append(in, Piece{Kind: KindLine, P0: drawing.Point{}, P1: drawing.Point{X: 10}, Style: st})
	}
	first := MergeCollinear(append([]Piece(nil), in...), 1e-6)
	for n := 0; n < 50; n++ {
		got := MergeCollinear(append([]Piece(nil), in...), 1e-6)
		for i := range got {
			if got[i].Style != first[i].Style {
				t.Fatalf("run %d: piece %d style %v, first run %v", n, i, got[i].Style, first[i].Style)
			}
		}
	}
}
