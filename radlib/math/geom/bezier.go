package geom

import "math"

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
// the receiver, U the parameter on the other curve, segment or line (on a
// segment or line the point is A + U·(B−A)), and P the point, computed on
// the receiver.
type CurveHit struct {
	T, U float64
	P    Point
}

// Eval returns the point at t, computed with de Casteljau's algorithm
// (so Eval(0) is exactly P0 and Eval(1) exactly P2). t outside [0, 1]
// extrapolates.
func (q QuadBez) Eval(t float64) Point {
	return q.P0.Lerp(q.P1, t).Lerp(q.P1.Lerp(q.P2, t), t)
}

// Split returns the two halves of q at t, so that a runs from P0 to
// q.Eval(t) and b from there to P2. The shared point is the same value in
// both. t is clamped to [0, 1].
func (q QuadBez) Split(t float64) (a, b QuadBez) {
	t = clamp01(t)
	p01, p12 := q.P0.Lerp(q.P1, t), q.P1.Lerp(q.P2, t)
	m := p01.Lerp(p12, t)
	return QuadBez{q.P0, p01, m}, QuadBez{m, p12, q.P2}
}

// Sub returns the part of q from t0 to t1 (reversed if t1 < t0), both
// clamped to [0, 1].
func (q QuadBez) Sub(t0, t1 float64) QuadBez {
	t0, t1 = clamp01(t0), clamp01(t1)
	if t1 < t0 {
		return q.Sub(t1, t0).Reverse()
	}
	a, _ := q.Split(t1)
	if t1 == 0 {
		return QuadBez{q.P0, q.P0, q.P0}
	}
	_, b := a.Split(t0 / t1)
	return b
}

// Deriv returns the derivative of q, the hodograph: a straight segment
// from 2(P1−P0) to 2(P2−P1). Deriv().Eval(t) is the tangent vector at t.
func (q QuadBez) Deriv() Segment {
	return Segment{q.P1.Sub(q.P0).Mul(2), q.P2.Sub(q.P1).Mul(2)}
}

// Cubic returns q as an equal cubic (degree elevation), exact up to the
// rounding of the two new control points.
func (q QuadBez) Cubic() CubicBez {
	return CubicBez{q.P0, q.P0.Lerp(q.P1, 2.0/3), q.P2.Lerp(q.P1, 2.0/3), q.P2}
}

// Reverse returns q traversed from P2 to P0.
func (q QuadBez) Reverse() QuadBez { return QuadBez{q.P2, q.P1, q.P0} }

// Transform returns q with its points transformed by m (affine maps keep
// Bézier curves Bézier curves exactly).
func (q QuadBez) Transform(m Affine) QuadBez {
	return QuadBez{m.Apply(q.P0), m.Apply(q.P1), m.Apply(q.P2)}
}

// Bounds returns the tight bounding box of the curve (not of its control
// points), from its end points and the extrema where Deriv is zero.
// Non-finite points are skipped.
func (q QuadBez) Bounds() Rect {
	r := BoundsOf(q.P0, q.P2)
	for _, t := range [2]float64{
		extremum(q.P0.X, q.P1.X, q.P2.X),
		extremum(q.P0.Y, q.P1.Y, q.P2.Y),
	} {
		if t > 0 && t < 1 {
			r = r.Extend(q.Eval(t))
		}
	}
	return r
}

// extremum returns the parameter of the extremum of the 1D quadratic
// Bézier a, b, c, or -1.
func extremum(a, b, c float64) float64 {
	d := a - 2*b + c
	if d == 0 {
		return -1
	}
	return (a - b) / d
}

// wangSegments returns the number of uniform parameter steps that keep a
// Bézier of the given degree, whose largest second difference of control
// points has length m, within tol of its chords (Wang's formula),
// clamped to [1, DefaultMaxFlattenSegments].
func wangSegments(degree int, m, tol float64) int {
	if !(tol > 0) || !finite(tol) || !finite(m) {
		return DefaultMaxFlattenSegments
	}
	n := math.Ceil(math.Sqrt(float64(degree*(degree-1)) * m / (8 * tol)))
	switch {
	case !(n >= 1):
		return 1
	case n > DefaultMaxFlattenSegments:
		return DefaultMaxFlattenSegments
	}
	return int(n)
}

// Flatten appends to dst points approximating q by line segments and
// returns the extended slice. It appends the points after P0, ending with
// P2 exactly, so the flattenings of a chain of curves concatenate into one
// polyline after the first P0.
//
// Every point of the curve is within tol of the polyline P0, dst..., and
// vice versa (up to rounding: the segment count comes from Wang's
// formula, which bounds the error rigorously at the cost of a few more
// points than optimal). tol is in coordinate units; a tol that is not
// positive and finite, or that would need more than
// [DefaultMaxFlattenSegments] segments, gives that many segments and a
// larger error. A curve with a non-finite point appends only P2.
func (q QuadBez) Flatten(tol float64, dst []Point) []Point {
	if !q.P0.IsFinite() || !q.P1.IsFinite() || !q.P2.IsFinite() {
		return append(dst, q.P2)
	}
	n := wangSegments(2, q.P0.Sub(q.P1.Mul(2)).Add(q.P2).Len(), tol)
	for i := 1; i < n; i++ {
		dst = append(dst, q.Eval(float64(i)/float64(n)))
	}
	return append(dst, q.P2)
}

// Length returns the arc length of q within about tol, by adaptive
// Gauss–Legendre quadrature with subdivision. A tol that is not positive
// and finite means 1e-9 of the curve's size. NaN if a point is not
// finite.
func (q QuadBez) Length(tol float64) float64 {
	if !q.P0.IsFinite() || !q.P1.IsFinite() || !q.P2.IsFinite() {
		return math.NaN()
	}
	d := q.Deriv()
	size := q.P0.Dist(q.P1) + q.P1.Dist(q.P2)
	return arcLength(func(t float64) float64 { return d.Eval(t).Len() }, size, tol)
}

// Nearest returns the parameter t in [0, 1] of the point of q nearest p
// and the distance to it. It solves the cubic equation for the
// stationary points of the squared distance and also checks both ends,
// so it finds the global minimum. A non-finite input gives t 0 and a NaN
// distance.
func (q QuadBez) Nearest(p Point) (t, dist float64) {
	if !p.IsFinite() || !q.P0.IsFinite() || !q.P1.IsFinite() || !q.P2.IsFinite() {
		return 0, math.NaN()
	}
	// q(t) − p = A t² + B t + C with A = P0−2P1+P2, B = 2(P1−P0),
	// C = P0−p; d/dt |q(t)−p|²/2 = (A t² + B t + C)·(2A t + B).
	A := q.P0.Sub(q.P1.Mul(2)).Add(q.P2)
	B := q.P1.Sub(q.P0).Mul(2)
	C := q.P0.Sub(p)
	c := []float64{C.Dot(B), B.Dot(B) + 2*A.Dot(C), 3 * A.Dot(B), 2 * A.Dot(A)}
	t, dist = 0, q.P0.Dist(p)
	if d := q.P2.Dist(p); d < dist {
		t, dist = 1, d
	}
	for _, r := range rootsIn01(c, true) {
		if d := q.Eval(r).Dist(p); d < dist {
			t, dist = r, d
		}
	}
	return t, dist
}

// IntersectLine returns the points where q crosses or touches l, at most
// 2, sorted by T. It returns nil when q lies entirely on l (infinitely
// many points), l is degenerate or a point is not finite. A tangential
// touch is found when it is exact up to rounding.
func (q QuadBez) IntersectLine(l Line) []CurveHit {
	return intersectLine([]Point{q.P0, q.P1, q.P2}, q.Eval, l, false)
}

// IntersectSegment is like IntersectLine but keeps only hits with U in
// [0, 1].
func (q QuadBez) IntersectSegment(s Segment) []CurveHit {
	return intersectLine([]Point{q.P0, q.P1, q.P2}, q.Eval, Line(s), true)
}

// intersectLine intersects the Bézier with control points cp (degree 2
// or 3) and evaluator eval with l.
func intersectLine(cp []Point, eval func(float64) Point, l Line, seg bool) []CurveHit {
	if l.A == l.B || !l.A.IsFinite() || !l.B.IsFinite() {
		return nil
	}
	all := true
	for _, p := range cp {
		if !p.IsFinite() {
			return nil
		}
		if Orient(l.A, l.B, p) != Collinear {
			all = false
		}
	}
	if all {
		return nil
	}
	// Signed distances (scaled) of the control points from l, then the
	// power-basis coefficients of the Bernstein polynomial.
	dir := l.B.Sub(l.A)
	n := len(cp) - 1
	d := make([]float64, len(cp))
	for i, p := range cp {
		d[i] = dir.Cross(p.Sub(l.A))
	}
	var c []float64
	if n == 2 {
		c = []float64{d[0], 2 * (d[1] - d[0]), d[0] - 2*d[1] + d[2]}
	} else {
		c = []float64{d[0], 3 * (d[1] - d[0]), 3 * (d[0] - 2*d[1] + d[2]), -d[0] + 3*d[1] - 3*d[2] + d[3]}
	}
	var hits []CurveHit
	for _, t := range rootsIn01(c, true) {
		p := eval(t)
		_, u := l.Project(p)
		if seg {
			if u < -1e-12 || u > 1+1e-12 {
				continue
			}
			u = clamp01(u)
		}
		hits = append(hits, CurveHit{T: t, U: u, P: p})
	}
	return hits
}

// Eval returns the point at t, computed with de Casteljau's algorithm
// (Eval(0) is exactly P0 and Eval(1) exactly P3). t outside [0, 1]
// extrapolates.
func (c CubicBez) Eval(t float64) Point {
	p01, p12, p23 := c.P0.Lerp(c.P1, t), c.P1.Lerp(c.P2, t), c.P2.Lerp(c.P3, t)
	return p01.Lerp(p12, t).Lerp(p12.Lerp(p23, t), t)
}

// Split returns the two halves of c at t (clamped to [0, 1]); the shared
// point is the same value in both.
func (c CubicBez) Split(t float64) (a, b CubicBez) {
	t = clamp01(t)
	p01, p12, p23 := c.P0.Lerp(c.P1, t), c.P1.Lerp(c.P2, t), c.P2.Lerp(c.P3, t)
	p012, p123 := p01.Lerp(p12, t), p12.Lerp(p23, t)
	m := p012.Lerp(p123, t)
	return CubicBez{c.P0, p01, p012, m}, CubicBez{m, p123, p23, c.P3}
}

// Sub returns the part of c from t0 to t1 (reversed if t1 < t0), both
// clamped to [0, 1].
func (c CubicBez) Sub(t0, t1 float64) CubicBez {
	t0, t1 = clamp01(t0), clamp01(t1)
	if t1 < t0 {
		return c.Sub(t1, t0).Reverse()
	}
	if t1 == 0 {
		return CubicBez{c.P0, c.P0, c.P0, c.P0}
	}
	a, _ := c.Split(t1)
	_, b := a.Split(t0 / t1)
	return b
}

// Deriv returns the derivative of c, the quadratic hodograph with control
// points 3(P1−P0), 3(P2−P1), 3(P3−P2). Deriv().Eval(t) is the tangent
// vector at t; it is zero at a cusp and at an end whose control point
// coincides with it.
func (c CubicBez) Deriv() QuadBez {
	return QuadBez{c.P1.Sub(c.P0).Mul(3), c.P2.Sub(c.P1).Mul(3), c.P3.Sub(c.P2).Mul(3)}
}

// Tangent returns the unit tangent direction at t, the direction of
// travel. Where the derivative vanishes it uses the second (then third)
// derivative, so the direction is the limit direction of the curve (at
// t = 1 the direction of arrival, elsewhere of departure); it is the zero
// Point only for a curve that is a single point.
func (c CubicBez) Tangent(t float64) Point {
	if d := c.Deriv().Eval(t); d != (Point{}) {
		return d.Normalize()
	}
	// c''(t) = 6[(1−t)(P0−2P1+P2) + t(P1−2P2+P3)].
	a := c.P0.Sub(c.P1.Mul(2)).Add(c.P2)
	b := c.P1.Sub(c.P2.Mul(2)).Add(c.P3)
	if d2 := a.Lerp(b, t); d2 != (Point{}) {
		if t >= 1 {
			d2 = d2.Neg()
		}
		return d2.Normalize()
	}
	return b.Sub(a).Normalize()
}

// powerBasis returns A, B, C, D with c(t) = A t³ + B t² + C t + D.
func (c CubicBez) powerBasis() (A, B, C, D Point) {
	A = c.P3.Sub(c.P0).Add(c.P1.Sub(c.P2).Mul(3))
	B = c.P0.Sub(c.P1.Mul(2)).Add(c.P2).Mul(3)
	C = c.P1.Sub(c.P0).Mul(3)
	return A, B, C, c.P0
}

// Inflections returns the parameters in (0, 1) where the curvature of c
// changes sign, at most 2, sorted.
func (c CubicBez) Inflections() []float64 {
	A, B, C, _ := c.powerBasis()
	// c'(t) × c''(t) = −6(A×B) t² + 6(C×A) t + 2(C×B).
	k := []float64{2 * C.Cross(B), 6 * C.Cross(A), -6 * A.Cross(B)}
	var out []float64
	for _, t := range rootsIn01(k, false) {
		if t > 0 && t < 1 {
			out = append(out, t)
		}
	}
	return out
}

// Reverse returns c traversed from P3 to P0.
func (c CubicBez) Reverse() CubicBez { return CubicBez{c.P3, c.P2, c.P1, c.P0} }

// Transform returns c with its points transformed by m.
func (c CubicBez) Transform(m Affine) CubicBez {
	return CubicBez{m.Apply(c.P0), m.Apply(c.P1), m.Apply(c.P2), m.Apply(c.P3)}
}

// Bounds returns the tight bounding box of the curve, from its end points
// and the extrema where Deriv is zero. Non-finite points are skipped.
func (c CubicBez) Bounds() Rect {
	r := BoundsOf(c.P0, c.P3)
	d := c.Deriv()
	for _, k := range [2][3]float64{{d.P0.X, d.P1.X, d.P2.X}, {d.P0.Y, d.P1.Y, d.P2.Y}} {
		co := []float64{k[0], 2 * (k[1] - k[0]), k[0] - 2*k[1] + k[2]}
		for _, t := range rootsIn01(co, true) {
			if t > 0 && t < 1 {
				r = r.Extend(c.Eval(t))
			}
		}
	}
	return r
}

// Flatten appends to dst points approximating c within tol, after P0 and
// ending with P3 exactly; see [QuadBez.Flatten] for the guarantee and
// the handling of bad tolerances.
func (c CubicBez) Flatten(tol float64, dst []Point) []Point {
	if !c.P0.IsFinite() || !c.P1.IsFinite() || !c.P2.IsFinite() || !c.P3.IsFinite() {
		return append(dst, c.P3)
	}
	m := math.Max(
		c.P0.Sub(c.P1.Mul(2)).Add(c.P2).Len(),
		c.P1.Sub(c.P2.Mul(2)).Add(c.P3).Len())
	n := wangSegments(3, m, tol)
	for i := 1; i < n; i++ {
		dst = append(dst, c.Eval(float64(i)/float64(n)))
	}
	return append(dst, c.P3)
}

// Length returns the arc length of c within about tol, by adaptive
// Gauss–Legendre quadrature with subdivision. A tol that is not positive
// and finite means 1e-9 of the curve's size. NaN if a point is not
// finite.
func (c CubicBez) Length(tol float64) float64 {
	if !c.P0.IsFinite() || !c.P1.IsFinite() || !c.P2.IsFinite() || !c.P3.IsFinite() {
		return math.NaN()
	}
	d := c.Deriv()
	size := c.P0.Dist(c.P1) + c.P1.Dist(c.P2) + c.P2.Dist(c.P3)
	return arcLength(func(t float64) float64 { return d.Eval(t).Len() }, size, tol)
}

// Nearest returns the parameter t in [0, 1] of the point of c nearest p
// and the distance to it, within tol in distance: no point of c is
// nearer p than dist − tol. It subdivides the curve, discarding pieces
// that provably lie farther than the best distance found, and checks both ends, so it finds the global minimum. A tol
// below 1e-12 of the curve's size (or not finite) is raised to that.
// The search stops after 65536 subdivisions and returns the best point
// found; that only happens when much of the curve is almost exactly
// equidistant from p (such as a circular arc around p), where every
// candidate is nearly as good. A non-finite input gives t 0 and a NaN
// distance.
func (c CubicBez) Nearest(p Point, tol float64) (t, dist float64) {
	if !p.IsFinite() || !c.P0.IsFinite() || !c.P1.IsFinite() || !c.P2.IsFinite() || !c.P3.IsFinite() {
		return 0, math.NaN()
	}
	size := BoundsOf(c.P0, c.P1, c.P2, c.P3)
	floor := 1e-12 * math.Max(size.Dx(), size.Dy())
	if !(tol >= floor) || !finite(tol) {
		tol = floor
	}
	t, dist = 0, c.P0.Dist(p)
	if d := c.P3.Dist(p); d < dist {
		t, dist = 1, d
	}
	type piece struct {
		c      CubicBez
		t0, t1 float64
	}
	stack := []piece{{c, 0, 1}}
	for steps := 0; len(stack) > 0 && steps < 1<<16; steps++ {
		pc := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		box := BoundsOf(pc.c.P0, pc.c.P1, pc.c.P2, pc.c.P3)
		if cubicLowerBound(pc.c, box, p) >= dist-tol {
			continue
		}
		tm := pc.t0 + (pc.t1-pc.t0)/2
		pm := pc.c.Eval(0.5)
		if d := pm.Dist(p); d < dist {
			t, dist = tm, d
		}
		if math.Hypot(box.Dx(), box.Dy()) <= tol {
			continue
		}
		a, b := pc.c.Split(0.5)
		// Visit the nearer half first so pruning bites early.
		if a.P0.Dist(p)+a.P3.Dist(p) <= b.P0.Dist(p)+b.P3.Dist(p) {
			stack = append(stack, piece{b, tm, pc.t1}, piece{a, pc.t0, tm})
		} else {
			stack = append(stack, piece{a, pc.t0, tm}, piece{b, tm, pc.t1})
		}
	}
	return t, dist
}

// cubicLowerBound returns a lower bound of the distance from p to the
// curve c whose control-point box is box. The curve lies in the convex
// hull of its control points, which lies within flat (the larger
// distance of P1 and P2 from the chord) of the chord P0P3; that bound
// tightens quadratically under subdivision, the box bound only linearly.
func cubicLowerBound(c CubicBez, box Rect, p Point) float64 {
	chord := Segment{c.P0, c.P3}
	flat := math.Max(chord.Dist(c.P1), chord.Dist(c.P2))
	return math.Max(box.dist(p), chord.Dist(p)-flat)
}

// IntersectLine returns the points where c crosses or touches l, at most
// 3, sorted by T, found by isolating the roots of a cubic. It returns nil
// when c lies entirely on l, l is degenerate or a point is not finite. A
// tangential touch is found when it is exact up to rounding.
func (c CubicBez) IntersectLine(l Line) []CurveHit {
	return intersectLine([]Point{c.P0, c.P1, c.P2, c.P3}, c.Eval, l, false)
}

// IntersectSegment is like IntersectLine but keeps only hits with U in
// [0, 1].
func (c CubicBez) IntersectSegment(s Segment) []CurveHit {
	return intersectLine([]Point{c.P0, c.P1, c.P2, c.P3}, c.Eval, Line(s), true)
}

// Gauss–Legendre nodes and weights on [−1, 1], 8 points.
var (
	glX = [8]float64{-0.9602898564975363, -0.7966664774136267, -0.5255324099163290, -0.1834346424956498,
		0.1834346424956498, 0.5255324099163290, 0.7966664774136267, 0.9602898564975363}
	glW = [8]float64{0.1012285362903763, 0.2223810344533745, 0.3137066458778873, 0.3626837833783620,
		0.3626837833783620, 0.3137066458778873, 0.2223810344533745, 0.1012285362903763}
)

func gauss(f func(float64) float64, a, b float64) float64 {
	h, m := (b-a)/2, (a+b)/2
	var s float64
	for i, x := range glX {
		s += glW[i] * f(m+h*x)
	}
	return s * h
}

// arcLength integrates speed over [0, 1] within about tol by adaptive
// Gauss–Legendre quadrature. A bad tol means 1e-9·size.
func arcLength(speed func(float64) float64, size, tol float64) float64 {
	if !(tol > 0) || !finite(tol) {
		tol = 1e-9 * size
	}
	if size == 0 {
		return 0
	}
	if tol < 1e-15*size {
		tol = 1e-15 * size
	}
	budget := 1 << 12 // subdivisions, so a cusp cannot run away
	var rec func(a, b, whole, tol float64, depth int) float64
	rec = func(a, b, whole, tol float64, depth int) float64 {
		m := a + (b-a)/2
		l, r := gauss(speed, a, m), gauss(speed, m, b)
		budget--
		if depth >= 30 || budget <= 0 || math.Abs(l+r-whole) <= tol {
			return l + r
		}
		return rec(a, m, l, tol/2, depth+1) + rec(m, b, r, tol/2, depth+1)
	}
	return rec(0, 1, gauss(speed, 0, 1), tol, 0)
}
