package geom

import "math"

// Segment is the straight line segment from A to B, including both ends.
// A segment with A == B is degenerate (a point); every method handles it.
// The zero value is the degenerate segment at the origin.
type Segment struct{ A, B Point }

// Eval returns the point a fraction t of the way from A to B (A.Lerp(B, t)).
func (s Segment) Eval(t float64) Point { return s.A.Lerp(s.B, t) }

// Len returns the length of s.
func (s Segment) Len() float64 { return s.A.Dist(s.B) }

// Reverse returns the segment from B to A.
func (s Segment) Reverse() Segment { return Segment{s.B, s.A} }

// Bounds returns the bounding box of s.
func (s Segment) Bounds() Rect { return BoundsOf(s.A, s.B) }

// Transform returns s with both ends transformed by m.
func (s Segment) Transform(m Affine) Segment { return Segment{m.Apply(s.A), m.Apply(s.B)} }

// Line returns the infinite line through A and B.
func (s Segment) Line() Line { return Line(s) }

// Closest returns the point of s nearest p and its parameter t in [0, 1]
// (so that the point is s.Eval(t)). For a degenerate s it returns A and 0.
// The ends are returned exactly when they are nearest.
func (s Segment) Closest(p Point) (q Point, t float64) {
	d := s.B.Sub(s.A)
	l2 := d.Dot(d)
	if l2 == 0 || !finite(l2) {
		return s.A, 0
	}
	t = p.Sub(s.A).Dot(d) / l2
	switch {
	case t <= 0 || math.IsNaN(t):
		return s.A, 0
	case t >= 1:
		return s.B, 1
	}
	return s.Eval(t), t
}

// Dist returns the distance from p to the nearest point of s.
func (s Segment) Dist(p Point) float64 {
	q, _ := s.Closest(p)
	return q.Dist(p)
}

// Contains reports whether p lies exactly on s (exact: it uses [Orient]
// and exact comparisons, no tolerance).
func (s Segment) Contains(p Point) bool {
	if !p.IsFinite() || !s.A.IsFinite() || !s.B.IsFinite() {
		return false
	}
	return Orient(s.A, s.B, p) == Collinear && inBox(s.A, s.B, p)
}

// inBox reports whether p lies in the bounding box of a and b.
func inBox(a, b, p Point) bool {
	return math.Min(a.X, b.X) <= p.X && p.X <= math.Max(a.X, b.X) &&
		math.Min(a.Y, b.Y) <= p.Y && p.Y <= math.Max(a.Y, b.Y)
}

// IntersectionKind says how two segments meet.
type IntersectionKind uint8

// Intersection kinds.
const (
	// NoIntersection: the segments have no point in common.
	NoIntersection IntersectionKind = iota
	// PointIntersection: the segments meet in exactly one point (they
	// cross, or one touches the other, or they share an end).
	PointIntersection
	// OverlapIntersection: the segments are collinear and share a piece
	// of positive length.
	OverlapIntersection
)

// SegmentIntersection is the result of [Segment.Intersect].
type SegmentIntersection struct {
	// Kind says whether and how the segments meet; the other fields are
	// meaningful only as described for each kind.
	Kind IntersectionKind

	// P is the meeting point for PointIntersection, and the end of the
	// shared piece nearer the receiver's A for OverlapIntersection.
	P Point

	// Q is the other end of the shared piece for OverlapIntersection; it
	// equals P for PointIntersection.
	Q Point

	// T and U are the parameters of P on the receiver and on the other
	// segment, in [0, 1].
	T, U float64
}

// Intersect reports where s and o meet.
//
// The Kind is exact: it is decided only with [Orient] and exact
// comparisons, so two segments are reported as touching exactly when they
// touch in exact arithmetic. When the meeting point is an end point of
// either segment, P is that end point exactly (and the ends of an overlap
// are always end points). Otherwise P is computed in rounded arithmetic,
// with an error of a few ulps of the coordinates for well-separated
// directions, and clamped to both segments' bounding boxes so that it
// never lies outside either. If any coordinate is not finite the result
// is NoIntersection.
func (s Segment) Intersect(o Segment) SegmentIntersection {
	if !s.A.IsFinite() || !s.B.IsFinite() || !o.A.IsFinite() || !o.B.IsFinite() {
		return SegmentIntersection{}
	}
	at := func(p Point) SegmentIntersection {
		_, t := s.Closest(p)
		_, u := o.Closest(p)
		return SegmentIntersection{Kind: PointIntersection, P: p, Q: p, T: t, U: u}
	}
	sdeg, odeg := s.A == s.B, o.A == o.B
	switch {
	case sdeg && odeg:
		if s.A == o.A {
			return at(s.A)
		}
		return SegmentIntersection{}
	case sdeg:
		if o.Contains(s.A) {
			return at(s.A)
		}
		return SegmentIntersection{}
	case odeg:
		if s.Contains(o.A) {
			return at(o.A)
		}
		return SegmentIntersection{}
	}
	o1, o2 := Orient(s.A, s.B, o.A), Orient(s.A, s.B, o.B)
	o3, o4 := Orient(o.A, o.B, s.A), Orient(o.A, o.B, s.B)
	if o1 == Collinear && o2 == Collinear {
		return s.overlap(o)
	}
	if o1*o2 > 0 || o3*o4 > 0 {
		return SegmentIntersection{}
	}
	switch {
	case o1 == Collinear:
		return at(o.A)
	case o2 == Collinear:
		return at(o.B)
	case o3 == Collinear:
		return at(s.A)
	case o4 == Collinear:
		return at(s.B)
	}
	// A proper crossing: the interiors cross at one point.
	d, e := s.B.Sub(s.A), o.B.Sub(o.A)
	den := d.Cross(e)
	w := o.A.Sub(s.A)
	t := clamp01(w.Cross(e) / den)
	u := clamp01(w.Cross(d) / den)
	p := s.Eval(t)
	p = clampBox(clampBox(p, s.A, s.B), o.A, o.B)
	return SegmentIntersection{Kind: PointIntersection, P: p, Q: p, T: t, U: u}
}

// overlap handles two collinear, non-degenerate segments.
func (s Segment) overlap(o Segment) SegmentIntersection {
	// Order points along the dominant axis of s; the comparisons are
	// exact because all four points are on one line.
	key := func(p Point) float64 { return p.X }
	if math.Abs(s.B.X-s.A.X) < math.Abs(s.B.Y-s.A.Y) {
		key = func(p Point) float64 { return p.Y }
	}
	lo := func(a, b Point) Point {
		if key(a) <= key(b) {
			return a
		}
		return b
	}
	hi := func(a, b Point) Point {
		if key(a) <= key(b) {
			return b
		}
		return a
	}
	start := hi(lo(s.A, s.B), lo(o.A, o.B))
	end := lo(hi(s.A, s.B), hi(o.A, o.B))
	if key(start) > key(end) {
		return SegmentIntersection{}
	}
	if key(start) == key(end) {
		_, t := s.Closest(start)
		_, u := o.Closest(start)
		return SegmentIntersection{Kind: PointIntersection, P: start, Q: start, T: t, U: u}
	}
	// Put P at the end nearer s.A.
	if key(s.A) > key(s.B) {
		start, end = end, start
	}
	_, t := s.Closest(start)
	_, u := o.Closest(start)
	return SegmentIntersection{Kind: OverlapIntersection, P: start, Q: end, T: t, U: u}
}

func clamp01(t float64) float64 {
	if t < 0 || math.IsNaN(t) {
		return 0
	}
	if t > 1 {
		return 1
	}
	return t
}

func clampBox(p, a, b Point) Point {
	p.X = math.Max(math.Min(a.X, b.X), math.Min(p.X, math.Max(a.X, b.X)))
	p.Y = math.Max(math.Min(a.Y, b.Y), math.Min(p.Y, math.Max(a.Y, b.Y)))
	return p
}

// Line is the infinite line through A and B, directed from A to B. A and
// B must differ for the line to be defined; methods on a Line with A == B
// treat it as the single point A.
//
// A line is stored by two points rather than by point and direction so
// that [Line.Side] is exact on the caller's own points (a direction
// computed as B−A would already be rounded).
type Line struct{ A, B Point }

// Dir returns the unit direction from A to B, or the zero Point when
// A == B.
func (l Line) Dir() Point { return l.B.Sub(l.A).Normalize() }

// Side returns which side of l the point p is on, exactly: CounterClockwise
// for left of A→B, Clockwise for right, Collinear for on the line (and
// always for a degenerate l).
func (l Line) Side(p Point) Orientation { return Orient(l.A, l.B, p) }

// Project returns the point of l nearest p and its parameter t (so that
// the point is A + t·(B−A)); t may be any real number. A degenerate l
// returns A and 0.
func (l Line) Project(p Point) (q Point, t float64) {
	d := l.B.Sub(l.A)
	l2 := d.Dot(d)
	if l2 == 0 || !finite(l2) {
		return l.A, 0
	}
	t = p.Sub(l.A).Dot(d) / l2
	return l.A.Lerp(l.B, t), t
}

// Dist returns the signed distance from l to p: positive on the left of
// A→B, negative on the right. For a degenerate l it is the (positive)
// distance from A.
func (l Line) Dist(p Point) float64 {
	d := l.B.Sub(l.A)
	n := d.Len()
	if n == 0 {
		return p.Dist(l.A)
	}
	if Orient(l.A, l.B, p) == Collinear {
		return 0
	}
	return d.Cross(p.Sub(l.A)) / n
}

// Intersect returns the point where l and o cross. ok is false when they
// are parallel or identical (exactly, by [Orient]), degenerate or not
// finite. The point is rounded; its error grows as the lines approach
// parallel.
func (l Line) Intersect(o Line) (p Point, ok bool) {
	if l.A == l.B || o.A == o.B || !l.A.IsFinite() || !l.B.IsFinite() || !o.A.IsFinite() || !o.B.IsFinite() {
		return Point{}, false
	}
	// Parallel exactly when (B−A)×(oB−oA) is exactly zero.
	if crossDiff(l.A, l.B, o.A, o.B) == 0 {
		return Point{}, false
	}
	d, e := l.B.Sub(l.A), o.B.Sub(o.A)
	den := d.Cross(e)
	if den == 0 {
		return Point{}, false
	}
	t := o.A.Sub(l.A).Cross(e) / den
	p = l.A.Lerp(l.B, t)
	return p, p.IsFinite()
}

// Transform returns l with both defining points transformed by m.
func (l Line) Transform(m Affine) Line { return Line{m.Apply(l.A), m.Apply(l.B)} }
