package geom

// Segment is the straight line segment from A to B, including both ends.
// A segment with A == B is degenerate (a point); every method handles it.
// The zero value is the degenerate segment at the origin.
type Segment struct{ A, B Point }

// Eval returns the point a fraction t of the way from A to B (A.Lerp(B, t)).
//
// Not implemented yet: it panics with "geom: unimplemented".
func (s Segment) Eval(t float64) Point { panic(unimplemented) }

// Len returns the length of s.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (s Segment) Len() float64 { panic(unimplemented) }

// Reverse returns the segment from B to A.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (s Segment) Reverse() Segment { panic(unimplemented) }

// Bounds returns the bounding box of s.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (s Segment) Bounds() Rect { panic(unimplemented) }

// Transform returns s with both ends transformed by m.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (s Segment) Transform(m Affine) Segment { panic(unimplemented) }

// Line returns the infinite line through A and B.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (s Segment) Line() Line { panic(unimplemented) }

// Closest returns the point of s nearest p and its parameter t in [0, 1]
// (so that the point is s.Eval(t)). For a degenerate s it returns A and 0.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (s Segment) Closest(p Point) (q Point, t float64) { panic(unimplemented) }

// Dist returns the distance from p to the nearest point of s.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (s Segment) Dist(p Point) float64 { panic(unimplemented) }

// Contains reports whether p lies exactly on s (exact: it uses [Orient]
// and exact comparisons, no tolerance).
//
// Not implemented yet: it panics with "geom: unimplemented".
func (s Segment) Contains(p Point) bool { panic(unimplemented) }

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

	// P is the meeting point for PointIntersection, and the start of the
	// shared piece (the end nearer s.A) for OverlapIntersection.
	P Point

	// Q is the end of the shared piece for OverlapIntersection; it equals
	// P for PointIntersection.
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
// either segment, P is that end point exactly. Otherwise P is computed
// in rounded arithmetic, with an error of at most a few ulps of the
// coordinates, and clamped to both segments' bounding boxes so that it
// never lies outside either. If any coordinate is not finite the result
// is NoIntersection.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (s Segment) Intersect(o Segment) SegmentIntersection { panic(unimplemented) }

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
//
// Not implemented yet: it panics with "geom: unimplemented".
func (l Line) Dir() Point { panic(unimplemented) }

// Side returns which side of l the point p is on, exactly: CounterClockwise
// for left of A→B, Clockwise for right, Collinear for on the line.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (l Line) Side(p Point) Orientation { panic(unimplemented) }

// Project returns the point of l nearest p and its parameter t (so that
// the point is A + t·(B−A)); t may be any real number.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (l Line) Project(p Point) (q Point, t float64) { panic(unimplemented) }

// Dist returns the signed distance from l to p: positive on the left of
// A→B, negative on the right.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (l Line) Dist(p Point) float64 { panic(unimplemented) }

// Intersect returns the point where l and o cross. ok is false when they
// are parallel or identical (exactly, by [Orient]) or not finite. The
// point is rounded; its error grows as the lines approach parallel.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (l Line) Intersect(o Line) (p Point, ok bool) { panic(unimplemented) }

// Transform returns l with both defining points transformed by m.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (l Line) Transform(m Affine) Line { panic(unimplemented) }
