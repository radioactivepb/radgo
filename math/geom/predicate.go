package geom

// Orientation is the turn direction of three points, the sign of
// [Orient2D].
type Orientation int8

// Orientations. The values are the sign of the turn, so they can be
// multiplied and compared with 0.
const (
	Clockwise        Orientation = -1 // c is right of the line a→b
	Collinear        Orientation = 0  // a, b and c lie on one line
	CounterClockwise Orientation = 1  // c is left of the line a→b
)

// String returns "clockwise", "collinear" or "counter-clockwise".
//
// Not implemented yet: it panics with "geom: unimplemented".
func (o Orientation) String() string { panic(unimplemented) }

// Orient2D returns a value whose sign is exactly the sign of the
// determinant
//
//	| a.X−c.X  a.Y−c.Y |
//	| b.X−c.X  b.Y−c.Y |
//
// that is, positive when a, b, c turn counter-clockwise (c is left of the
// directed line a→b with y up), negative when they turn clockwise and
// exactly zero only when the three points are exactly collinear. The
// magnitude approximates twice the signed area of the triangle.
//
// The sign is exact for every finite input: the value is computed with
// Shewchuk's adaptive-precision method (fast in the common case, exact
// expansions only near degeneracy) and with math/big when an intermediate
// could overflow or underflow float64. If any coordinate is NaN or ±Inf
// the result is NaN.
//
// Not implemented yet: it panics with "geom: unimplemented".
func Orient2D(a, b, c Point) float64 { panic(unimplemented) }

// Orient returns the exact sign of [Orient2D] as an Orientation. It
// returns Collinear when any coordinate is NaN or ±Inf.
//
// Not implemented yet: it panics with "geom: unimplemented".
func Orient(a, b, c Point) Orientation { panic(unimplemented) }

// InCircle returns a value whose sign is exactly the sign of the in-circle
// determinant: positive when d lies strictly inside the circle through a,
// b and c, negative when strictly outside and zero when exactly on it,
// provided a, b, c turn counter-clockwise; the sign is reversed when they
// turn clockwise. It is zero when a, b, c are collinear and d is on their
// line.
//
// Exactness and NaN behaviour are as for [Orient2D]; this is Shewchuk's
// incircle predicate.
//
// Not implemented yet: it panics with "geom: unimplemented".
func InCircle(a, b, c, d Point) float64 { panic(unimplemented) }
