package geom

// Segment is the straight line segment from A to B, including both ends.
// A segment with A == B is degenerate (a point); every method handles it.
// The zero value is the degenerate segment at the origin.
type Segment struct{ A, B Point }

// Eval returns the point a fraction t of the way from A to B (A.Lerp(B, t)).
func (s Segment) Eval(t float64) Point { panic(errUnimplemented) }

// Len returns the length of s.
func (s Segment) Len() float64 { panic(errUnimplemented) }

// Reverse returns the segment from B to A.
func (s Segment) Reverse() Segment { panic(errUnimplemented) }

// Bounds returns the bounding box of s.
func (s Segment) Bounds() Rect { panic(errUnimplemented) }

// Transform returns s with both ends transformed by m.
func (s Segment) Transform(m Affine) Segment { panic(errUnimplemented) }

// Line returns the infinite line through A and B.
func (s Segment) Line() Line { panic(errUnimplemented) }

// Closest returns the point of s nearest p and its parameter t in [0, 1]
// (so that the point is s.Eval(t)). For a degenerate s it returns A and 0.
func (s Segment) Closest(p Point) (q Point, t float64) { panic(errUnimplemented) }

// Dist returns the distance from p to the nearest point of s.
func (s Segment) Dist(p Point) float64 { panic(errUnimplemented) }

// Contains reports whether p lies exactly on s (exact: it uses [Orient]
// and exact comparisons, no tolerance).
func (s Segment) Contains(p Point) bool { panic(errUnimplemented) }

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
func (s Segment) Intersect(o Segment) SegmentIntersection { panic(errUnimplemented) }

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
func (l Line) Dir() Point { panic(errUnimplemented) }

// Side returns which side of l the point p is on, exactly: CounterClockwise
// for left of A→B, Clockwise for right, Collinear for on the line.
func (l Line) Side(p Point) Orientation { panic(errUnimplemented) }

// Project returns the point of l nearest p and its parameter t (so that
// the point is A + t·(B−A)); t may be any real number.
func (l Line) Project(p Point) (q Point, t float64) { panic(errUnimplemented) }

// Dist returns the signed distance from l to p: positive on the left of
// A→B, negative on the right.
func (l Line) Dist(p Point) float64 { panic(errUnimplemented) }

// Intersect returns the point where l and o cross. ok is false when they
// are parallel or identical (exactly, by [Orient]) or not finite. The
// point is rounded; its error grows as the lines approach parallel.
func (l Line) Intersect(o Line) (p Point, ok bool) { panic(errUnimplemented) }

// Transform returns l with both defining points transformed by m.
func (l Line) Transform(m Affine) Line { panic(errUnimplemented) }
