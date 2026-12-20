package geom

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestSegmentIntersectCases(t *testing.T) {
	type tc struct {
		s, o Segment
		kind IntersectionKind
		p, q Point
	}
	cases := []tc{
		{Segment{Pt(0, 0), Pt(2, 2)}, Segment{Pt(0, 2), Pt(2, 0)}, PointIntersection, Pt(1, 1), Pt(1, 1)},
		{Segment{Pt(0, 0), Pt(2, 2)}, Segment{Pt(3, 3), Pt(4, 0)}, NoIntersection, Point{}, Point{}},
		{Segment{Pt(0, 0), Pt(2, 0)}, Segment{Pt(1, 0), Pt(1, 5)}, PointIntersection, Pt(1, 0), Pt(1, 0)},
		{Segment{Pt(0, 0), Pt(2, 0)}, Segment{Pt(2, 0), Pt(3, 7)}, PointIntersection, Pt(2, 0), Pt(2, 0)},
		{Segment{Pt(0, 0), Pt(4, 0)}, Segment{Pt(1, 0), Pt(6, 0)}, OverlapIntersection, Pt(1, 0), Pt(4, 0)},
		{Segment{Pt(4, 0), Pt(0, 0)}, Segment{Pt(1, 0), Pt(6, 0)}, OverlapIntersection, Pt(4, 0), Pt(1, 0)},
		{Segment{Pt(0, 0), Pt(4, 0)}, Segment{Pt(4, 0), Pt(6, 0)}, PointIntersection, Pt(4, 0), Pt(4, 0)},
		{Segment{Pt(0, 0), Pt(4, 0)}, Segment{Pt(5, 0), Pt(6, 0)}, NoIntersection, Point{}, Point{}},
		{Segment{Pt(0, 0), Pt(0, 4)}, Segment{Pt(0, 1), Pt(0, 2)}, OverlapIntersection, Pt(0, 1), Pt(0, 2)},
		{Segment{Pt(1, 1), Pt(1, 1)}, Segment{Pt(0, 0), Pt(2, 2)}, PointIntersection, Pt(1, 1), Pt(1, 1)},
		{Segment{Pt(1, 1), Pt(1, 1)}, Segment{Pt(1, 1), Pt(1, 1)}, PointIntersection, Pt(1, 1), Pt(1, 1)},
		{Segment{Pt(1, 1), Pt(1, 1)}, Segment{Pt(0, 0), Pt(2, 2.5)}, NoIntersection, Point{}, Point{}},
		{Segment{Pt(math.NaN(), 0), Pt(1, 1)}, Segment{Pt(0, 0), Pt(2, 2)}, NoIntersection, Point{}, Point{}},
	}
	for i, c := range cases {
		got := c.s.Intersect(c.o)
		if got.Kind != c.kind || got.P != c.p || got.Q != c.q {
			t.Errorf("case %d: got %+v, want kind %d P %v Q %v", i, got, c.kind, c.p, c.q)
		}
		if got.Kind != NoIntersection {
			if c.s.Eval(got.T).Dist(got.P) > 1e-12 || c.o.Eval(got.U).Dist(got.P) > 1e-12 {
				t.Errorf("case %d: T/U do not locate P: %+v", i, got)
			}
		}
	}
}

// TestSegmentIntersectExactKind checks the intersection kind against a
// brute decision from the exact big.Rat orientation on nearly degenerate
// configurations.
func TestSegmentIntersectExactKind(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for range geomN(20000) {
		tr := geomHardTriples(r, 2)
		s := Segment{tr[0][0], tr[0][1]}
		o := Segment{tr[0][2], tr[1][2]}
		if r.IntN(2) == 0 {
			o = Segment{tr[0][2], s.A.Lerp(s.B, r.Float64())}
		}
		got := s.Intersect(o)
		want := geomBruteMeet(s, o)
		if (got.Kind != NoIntersection) != want {
			t.Fatalf("%v × %v: kind %d, exact meet %v", s, o, got.Kind, want)
		}
		if got.Kind == PointIntersection {
			if !s.Bounds().Contains(got.P) || !o.Bounds().Contains(got.P) {
				t.Fatalf("P %v outside the boxes of %v, %v", got.P, s, o)
			}
		}
	}
}

// geomBruteMeet decides exactly whether two segments share a point.
func geomBruteMeet(s, o Segment) bool {
	if s.A == s.B {
		return geomOrientRat(o.A, o.B, s.A) == 0 && inBox(o.A, o.B, s.A)
	}
	if o.A == o.B {
		return geomOrientRat(s.A, s.B, o.A) == 0 && inBox(s.A, s.B, o.A)
	}
	o1, o2 := geomOrientRat(s.A, s.B, o.A), geomOrientRat(s.A, s.B, o.B)
	o3, o4 := geomOrientRat(o.A, o.B, s.A), geomOrientRat(o.A, o.B, s.B)
	if o1 == 0 && o2 == 0 {
		return inBox(s.A, s.B, o.A) || inBox(s.A, s.B, o.B) || inBox(o.A, o.B, s.A) || inBox(o.A, o.B, s.B)
	}
	return o1*o2 <= 0 && o3*o4 <= 0
}

func TestLine(t *testing.T) {
	l := Line{Pt(0, 0), Pt(2, 0)}
	if l.Side(Pt(1, 1)) != CounterClockwise || l.Side(Pt(1, -1)) != Clockwise || l.Side(Pt(5, 0)) != Collinear {
		t.Error("Side")
	}
	if d := l.Dist(Pt(3, -2)); d != -2 {
		t.Errorf("Dist = %v", d)
	}
	q, tt := l.Project(Pt(3, 5))
	if q != Pt(3, 0) || tt != 1.5 {
		t.Errorf("Project = %v %v", q, tt)
	}
	p, ok := l.Intersect(Line{Pt(1, -1), Pt(1, 1)})
	if !ok || p != Pt(1, 0) {
		t.Errorf("Intersect = %v %v", p, ok)
	}
	if _, ok := l.Intersect(Line{Pt(0, 1), Pt(5, 1)}); ok {
		t.Error("parallel lines intersect")
	}
	// Exactly parallel although the rounded directions differ.
	a := Line{Pt(0.1, 0.2), Pt(0.3, 0.6)}
	b := a.Transform(Translate(1, 0))
	if _, ok := a.Intersect(b); ok && crossDiff(a.A, a.B, b.A, b.B) == 0 {
		t.Error("exactly parallel lines intersect")
	}
	if l.Dir() != Pt(1, 0) {
		t.Error("Dir")
	}
}

func TestSegmentClosest(t *testing.T) {
	s := Segment{Pt(0, 0), Pt(10, 0)}
	if q, tt := s.Closest(Pt(-5, 3)); q != s.A || tt != 0 {
		t.Error("before A")
	}
	if q, tt := s.Closest(Pt(15, 3)); q != s.B || tt != 1 {
		t.Error("after B")
	}
	if d := s.Dist(Pt(4, 3)); d != 3 {
		t.Errorf("Dist = %v", d)
	}
	if !s.Contains(Pt(10, 0)) || s.Contains(Pt(10.5, 0)) || s.Contains(Pt(5, 1e-300)) {
		t.Error("Contains")
	}
}
