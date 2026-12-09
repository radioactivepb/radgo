package geom

// QuadBez is a quadratic Bézier curve from P0 to P2 with control point
// P1, parameterised by t in [0, 1]. The zero value is the degenerate curve
// at the origin; every method handles degenerate curves.
type QuadBez struct{ P0, P1, P2 Point }

// CubicBez is a cubic Bézier curve from P0 to P3 with control points P1
// and P2, parameterised by t in [0, 1]. The zero value is the degenerate
// curve at the origin; every method handles degenerate curves (coincident
// points, cusps, collinear control points).
type CubicBez struct{ P0, P1, P2, P3 Point }

// CurveHit is one intersection found on a curve. T is the parameter on
// the receiver, U the parameter on the other curve, segment or line (for
// a [Line], U is measured so that the point is A + U·(B−A)), and P the
// point, computed on the receiver.
type CurveHit struct {
	T, U float64
	P    Point
}

// Eval returns the point at t, computed with de Casteljau's algorithm
// (so Eval(0) is exactly P0 and Eval(1) exactly P2). t outside [0, 1]
// extrapolates.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) Eval(t float64) Point { panic(unimplemented) }

// Split returns the two halves of q at t, so that a runs from P0 to
// q.Eval(t) and b from there to P2. The shared point is the same value in
// both. t is clamped to [0, 1].
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) Split(t float64) (a, b QuadBez) { panic(unimplemented) }

// Sub returns the part of q from t0 to t1 (reversed if t1 < t0), both
// clamped to [0, 1].
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) Sub(t0, t1 float64) QuadBez { panic(unimplemented) }

// Deriv returns the derivative of q, the hodograph: a straight segment
// from 2(P1−P0) to 2(P2−P1). Deriv().Eval(t) is the tangent vector at t.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) Deriv() Segment { panic(unimplemented) }

// Cubic returns q as an exactly equal cubic (degree elevation).
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) Cubic() CubicBez { panic(unimplemented) }

// Reverse returns q traversed from P2 to P0.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) Reverse() QuadBez { panic(unimplemented) }

// Transform returns q with its points transformed by m (affine maps keep
// Bézier curves Bézier curves exactly).
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) Transform(m Affine) QuadBez { panic(unimplemented) }

// Bounds returns the tight bounding box of the curve (not of its control
// points), from its end points and the extrema where Deriv is zero.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) Bounds() Rect { panic(unimplemented) }

// Flatten appends to dst points approximating q by line segments and
// returns the extended slice. It appends the points after P0, ending with
// P2 exactly, so the flattenings of a chain of curves concatenate into one
// polyline after the first P0.
//
// Every point of the curve is within tol of the polyline P0, dst..., and
// vice versa (the bound uses Wang's formula, so it holds rigorously, at
// the cost of a few more points than optimal). tol is in coordinate
// units; a tol that is not positive and finite, or that would need more
// than [DefaultMaxFlattenSegments] segments, gives that many segments and
// a larger error. A curve with a non-finite point appends only P2.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) Flatten(tol float64, dst []Point) []Point { panic(unimplemented) }

// Length returns the arc length of q within tol (closed form for
// quadratics, falling back to adaptive quadrature when nearly
// degenerate). NaN if a point is not finite.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) Length(tol float64) float64 { panic(unimplemented) }

// Nearest returns the parameter t in [0, 1] of the point of q nearest p
// and the distance to it. It solves the cubic equation for the
// stationary points of the squared distance and also checks both ends,
// so it finds the global minimum.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) Nearest(p Point) (t, dist float64) { panic(unimplemented) }

// IntersectLine returns the points where q crosses or touches l, at most
// 2, sorted by T. It returns nil when q lies entirely on l (infinitely
// many points) or l is degenerate.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) IntersectLine(l Line) []CurveHit { panic(unimplemented) }

// IntersectSegment is like IntersectLine but keeps only hits with U in
// [0, 1].
//
// Not implemented yet: it panics with "geom: unimplemented".
func (q QuadBez) IntersectSegment(s Segment) []CurveHit { panic(unimplemented) }

// Eval returns the point at t, computed with de Casteljau's algorithm
// (Eval(0) is exactly P0 and Eval(1) exactly P3).
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) Eval(t float64) Point { panic(unimplemented) }

// Split returns the two halves of c at t (clamped to [0, 1]); the shared
// point is the same value in both.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) Split(t float64) (a, b CubicBez) { panic(unimplemented) }

// Sub returns the part of c from t0 to t1 (reversed if t1 < t0), both
// clamped to [0, 1].
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) Sub(t0, t1 float64) CubicBez { panic(unimplemented) }

// Deriv returns the derivative of c, the quadratic hodograph with control
// points 3(P1−P0), 3(P2−P1), 3(P3−P2). Deriv().Eval(t) is the tangent
// vector at t; it is zero at a cusp and at an end whose control point
// coincides with it.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) Deriv() QuadBez { panic(unimplemented) }

// Tangent returns the unit tangent direction at t. Where the derivative
// vanishes it uses the second (then third) derivative, so the direction
// is the limit direction of the curve; it is the zero Point only for a
// curve that is a single point.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) Tangent(t float64) Point { panic(unimplemented) }

// Inflections returns the parameters in (0, 1) where the curvature of c
// changes sign, at most 2, sorted.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) Inflections() []float64 { panic(unimplemented) }

// Reverse returns c traversed from P3 to P0.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) Reverse() CubicBez { panic(unimplemented) }

// Transform returns c with its points transformed by m.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) Transform(m Affine) CubicBez { panic(unimplemented) }

// Bounds returns the tight bounding box of the curve, from its end points
// and the extrema where Deriv is zero.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) Bounds() Rect { panic(unimplemented) }

// Flatten appends to dst points approximating c within tol, after P0 and
// ending with P3 exactly; see [QuadBez.Flatten] for the guarantee and
// the handling of bad tolerances.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) Flatten(tol float64, dst []Point) []Point { panic(unimplemented) }

// Length returns the arc length of c within tol, by adaptive
// Gauss–Legendre quadrature with subdivision. NaN if a point is not
// finite.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) Length(tol float64) float64 { panic(unimplemented) }

// Nearest returns the parameter t in [0, 1] of the point of c nearest p
// and the distance to it, within tol in distance. It isolates the roots
// of the degree-5 stationarity polynomial by subdivision and checks both
// ends, so it finds the global minimum.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) Nearest(p Point, tol float64) (t, dist float64) { panic(unimplemented) }

// IntersectLine returns the points where c crosses or touches l, at most
// 3, sorted by T, found by solving a cubic. It returns nil when c lies
// entirely on l or l is degenerate.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) IntersectLine(l Line) []CurveHit { panic(unimplemented) }

// IntersectSegment is like IntersectLine but keeps only hits with U in
// [0, 1].
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) IntersectSegment(s Segment) []CurveHit { panic(unimplemented) }

// IntersectCubic returns the points where c and d cross or touch, at most
// 9, sorted by T, with each hit's parameters accurate to tol in distance
// (Bézier clipping with fat lines, falling back to subdivision). overlap
// is true, and hits holds the end points of the shared pieces, when the
// curves share a piece of positive length (infinitely many points).
// Tangential touches are reported once. Work is bounded independent of
// tol: tol below 1e-12 of the curves' size is raised to that.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (c CubicBez) IntersectCubic(d CubicBez, tol float64) (hits []CurveHit, overlap bool) {
	panic(unimplemented)
}
