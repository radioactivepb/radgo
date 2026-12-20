package cleanup

import (
	"math"

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
)

// Kind is the kind of a [Piece]. The zero value is [KindLine].
type Kind int

// Piece kinds.
const (
	KindLine   Kind = iota // a straight line from P0 to P1
	KindArc                // a circular arc from P0 to P1 around Center
	KindBezier             // a cubic Bézier from P0 to P1 with controls C1, C2
)

// Piece is one elementary curve: a line, a circular arc or a cubic Bézier.
// Which fields matter depends on Kind; the others are ignored and are zero
// in pieces this package makes. The zero value is a zero-length line at
// the origin. Coordinates are in drawing units, y up.
//
// For an arc, P0 and P1 lie on the circle (Center, Radius) and Sweep is
// the signed angle from P0 to P1; a full circle has P0 == P1 and a Sweep
// of ±2π. Nothing checks that the fields agree.
type Piece struct {
	Kind   Kind
	P0, P1 drawing.Point // start and end point
	C1, C2 drawing.Point // Bézier control points
	Center drawing.Point // arcs: centre of the circle
	Radius float64       // arcs: radius, in drawing units
	Sweep  float64       // arcs: signed sweep in radians, + = counter-clockwise from P0 to P1
	Style  drawing.Style // layer, colour and line style, carried to the output
}

// Reverse returns the piece traversed in the opposite direction: P0 and
// P1 swapped, C1 and C2 swapped and Sweep negated.
func (p Piece) Reverse() Piece {
	q := p
	q.P0, q.P1 = p.P1, p.P0
	q.C1, q.C2 = p.C2, p.C1
	q.Sweep = -p.Sweep
	return q
}

// Length returns the length of the piece in drawing units; for a Bézier,
// the length of its control polygon, which is at least the length of the
// curve.
func (p Piece) Length() float64 {
	switch p.Kind {
	case KindArc:
		return math.Abs(p.Sweep) * p.Radius
	case KindBezier:
		return p.P0.Dist(p.C1) + p.C1.Dist(p.C2) + p.C2.Dist(p.P1)
	}
	return p.P0.Dist(p.P1)
}

// Bulge returns the DXF LWPOLYLINE bulge (tan(Sweep/4), positive
// counter-clockwise) for the piece in its current direction, and 0 for a
// line or Bézier. A full circle has no usable bulge (about ±1.6e16):
// split it into two arcs first.
func (p Piece) Bulge() float64 {
	if p.Kind != KindArc {
		return 0
	}
	return math.Tan(p.Sweep / 4)
}

// StartAngle returns the angle of P0 around Center, in radians in
// [-π, π], counter-clockwise from +X. It is meaningful only for an arc.
func (p Piece) StartAngle() float64 { return math.Atan2(p.P0.Y-p.Center.Y, p.P0.X-p.Center.X) }

// BezierPoint evaluates the cubic Bézier from p0 to p1 with control
// points c1 and c2 at parameter t: p0 at t = 0, p1 at t = 1. A t outside
// [0, 1] extrapolates.
func BezierPoint(p0, c1, c2, p1 drawing.Point, t float64) drawing.Point {
	u := 1 - t
	a, b, c, d := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
	return drawing.Point{
		X: a*p0.X + b*c1.X + c*c2.X + d*p1.X,
		Y: a*p0.Y + b*c1.Y + c*c2.Y + d*p1.Y,
	}
}

// Flatten approximates a piece with points, excluding P0 and ending
// exactly at P1, in a new slice. A line gives one point. An arc gives at
// most 256 points, enough for its chords to stay within tol (drawing
// units) of the circle: one when the radius is at most tol (also when
// both are 0), 4 when tol is not positive and the radius is more than tol
// or is not finite. A Bézier gives 2
// to 64 points spaced evenly in t, more for a longer control polygon
// relative to tol; their deviation is not guaranteed. If a Bézier
// coordinate is infinite, the last point can be NaN instead of P1.
func (p Piece) Flatten(tol float64) []drawing.Point {
	switch p.Kind {
	case KindLine:
		return []drawing.Point{p.P1}
	case KindArc:
		n := segmentsForArc(p.Radius, math.Abs(p.Sweep), tol)
		a0 := p.StartAngle()
		out := make([]drawing.Point, 0, n)
		for i := 1; i <= n; i++ {
			a := a0 + p.Sweep*float64(i)/float64(n)
			out = append(out, drawing.Point{X: p.Center.X + p.Radius*math.Cos(a), Y: p.Center.Y + p.Radius*math.Sin(a)})
		}
		out[len(out)-1] = p.P1
		return out
	default:
		l := p.Length()
		n := int(math.Ceil(math.Sqrt(l / math.Max(tol, 1e-9) / 8)))
		n = max(2, min(n, 64))
		out := make([]drawing.Point, 0, n)
		for i := 1; i <= n; i++ {
			out = append(out, BezierPoint(p.P0, p.C1, p.C2, p.P1, float64(i)/float64(n)))
		}
		return out
	}
}

func segmentsForArc(r, sweep, tol float64) int {
	if r <= tol {
		return 1
	}
	// 2*acos(1-tol/r), written so that a tol far below r does not round
	// 1-tol/r to 1 (step 0 would mean 4 chords).
	step := 4 * math.Asin(math.Sqrt(tol/(2*r)))
	if tol <= 0 || step <= 0 || math.IsNaN(step) {
		return 4
	}
	n := math.Ceil(sweep / step)
	if !(n < 256) { // also before int(), which is undefined past MaxInt
		return 256
	}
	return max(1, int(n))
}

// circleThrough returns the circle through three points. The points are
// taken relative to a, so the result does not lose digits far from the
// origin; false means they are collinear (the sine of the angle at a is
// under 1e-9) or not finite.
func circleThrough(a, b, c drawing.Point) (drawing.Point, float64, bool) {
	u, v := b.Sub(a), c.Sub(a)
	u2, v2 := u.Dot(u), v.Dot(v)
	d := 2 * u.Cross(v)
	if !(math.Abs(d) > 2e-9*math.Sqrt(u2*v2)) {
		return drawing.Point{}, 0, false
	}
	ux := (v.Y*u2 - u.Y*v2) / d
	uy := (u.X*v2 - v.X*u2) / d
	ctr := drawing.Point{X: a.X + ux, Y: a.Y + uy}
	if !finite(ctr.X, ctr.Y) {
		return drawing.Point{}, 0, false
	}
	return ctr, math.Hypot(ux, uy), true
}

// arcFromPoints builds an arc piece from P0 to P1 on circle (c, r) passing
// through mid (used to determine direction and sweep).
func arcFromPoints(p0, mid, p1, c drawing.Point, r float64, st drawing.Style) Piece {
	a0 := math.Atan2(p0.Y-c.Y, p0.X-c.X)
	a1 := math.Atan2(p1.Y-c.Y, p1.X-c.X)
	ccw := p1.Sub(p0).Cross(mid.Sub(p0)) < 0 // mid is to the right of chord → CCW
	sweep := a1 - a0
	if ccw {
		for sweep <= 0 {
			sweep += 2 * math.Pi
		}
	} else {
		for sweep >= 0 {
			sweep -= 2 * math.Pi
		}
	}
	if p0.Dist(p1) < 1e-9 { // full circle
		if ccw {
			sweep = 2 * math.Pi
		} else {
			sweep = -2 * math.Pi
		}
	}
	return Piece{Kind: KindArc, P0: p0, P1: p1, Center: c, Radius: r, Sweep: sweep, Style: st}
}

// BezierToArc tests whether the cubic Bézier p (its P0, C1, C2 and P1;
// Kind is not checked) is a circular arc and, if so, returns it as a
// [KindArc] piece with p's Style and true. CAD programs export arcs as one
// Bézier per span of at most 90°, which this recovers exactly.
//
// devPct is the largest deviation allowed from the circle at the sampled
// points, in percent of the radius. The curve must also leave P0 tangent
// to the circle. An arc of more than about 182° is accepted only when P0
// and P1 are within absTol (drawing units) of each other. Curves whose
// radius would exceed 1e7, collinear or non-finite points, and S-curves
// return p unchanged and false.
func BezierToArc(p Piece, devPct, absTol float64) (Piece, bool) {
	mid := BezierPoint(p.P0, p.C1, p.C2, p.P1, 0.5)
	c, r, ok := circleThrough(p.P0, mid, p.P1)
	if !ok || r <= 0 || r > 1e7 {
		return p, false
	}
	// End points of an exported arc lie exactly on the circle and the control
	// polygon is tangent there, so the centre is the intersection of the end
	// normals. This is exact, unlike the 3-point fit through the Bézier
	// midpoint (which carries the ~0.03% Bézier approximation error).
	if c2, ok := normalsIntersection(p); ok {
		r2 := c2.Dist(p.P0)
		if math.Abs(c2.Dist(p.P1)-r2) <= r2*1e-6 && math.Abs(r2-r) <= r*devPct/100 {
			c, r = c2, r2
		}
	}
	tol := math.Max(r*devPct/100, 1e-9)
	for _, t := range []float64{0.125, 0.25, 0.375, 0.625, 0.75, 0.875} {
		q := BezierPoint(p.P0, p.C1, p.C2, p.P1, t)
		if math.Abs(q.Dist(c)-r) > tol {
			return p, false
		}
	}
	// Tangent directions must match the circle (rejects S-curves through 3 points).
	t0 := p.C1.Sub(p.P0)
	if t0.Len() < 1e-12 {
		t0 = p.C2.Sub(p.P0)
	}
	rad := p.P0.Sub(c)
	if t0.Len() > 0 && math.Abs(t0.Dot(rad))/(t0.Len()*rad.Len()) > 0.05 {
		return p, false
	}
	a := arcFromPoints(p.P0, mid, p.P1, c, r, p.Style)
	if math.Abs(a.Sweep) > math.Pi*1.01 && p.P0.Dist(p.P1) > absTol {
		return p, false
	}
	return a, true
}

func normalsIntersection(p Piece) (drawing.Point, bool) {
	t0 := p.C1.Sub(p.P0)
	if t0.Len() < 1e-12 {
		t0 = p.C2.Sub(p.P0)
	}
	t1 := p.P1.Sub(p.C2)
	if t1.Len() < 1e-12 {
		t1 = p.P1.Sub(p.C1)
	}
	n0 := drawing.Point{X: -t0.Y, Y: t0.X}
	n1 := drawing.Point{X: -t1.Y, Y: t1.X}
	den := n0.Cross(n1)
	if math.Abs(den) < 1e-9*n0.Len()*n1.Len() {
		return drawing.Point{}, false
	}
	s := p.P1.Sub(p.P0).Cross(n1) / den
	return p.P0.Add(n0.Scale(s)), true
}

// IsFullCircle reports whether p is an arc whose sweep is ±2π to within
// 1e-6 radians.
func (p Piece) IsFullCircle() bool {
	return p.Kind == KindArc && math.Abs(math.Abs(p.Sweep)-2*math.Pi) < 1e-6
}
