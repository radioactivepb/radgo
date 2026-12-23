package geom

import "math"

// Arc is an elliptical arc in centre parameterisation (SVG 2 appendix
// B.2.4): the points
//
//	Center + R(Rotation)·(Rx·cos θ, Ry·sin θ)  for θ from Start to Start+Sweep
//
// where R(Rotation) turns counter-clockwise (y up) by Rotation radians.
// All angles are radians. Sweep > 0 runs counter-clockwise, Sweep < 0
// clockwise; |Sweep| ≥ 2π is a full ellipse. θ is the eccentric anomaly
// (the angle before stretching by Rx and Ry), not the visual angle of the
// point, unless Rx == Ry.
//
// Rx and Ry are used as their absolute values. The zero value is the
// degenerate arc at the origin. A circular arc (Rx == Ry) is what CAD
// formats call an arc; [ArcFromBulge] and [Arc.Bulge] convert from and to
// polyline bulges.
type Arc struct {
	Center   Point
	Rx, Ry   float64
	Rotation float64
	Start    float64
	Sweep    float64
}

// at returns the point at angle theta.
func (a Arc) at(theta float64) Point {
	s, c := sincos(theta)
	rs, rc := sincos(a.Rotation)
	x, y := math.Abs(a.Rx)*c, math.Abs(a.Ry)*s
	return Point{a.Center.X + rc*x - rs*y, a.Center.Y + rs*x + rc*y}
}

// Eval returns the point at the fraction t of the sweep (angle
// Start + t·Sweep): the start point at t = 0, the end point at t = 1.
func (a Arc) Eval(t float64) Point { return a.at(a.Start + t*a.Sweep) }

// StartPoint returns Eval(0).
func (a Arc) StartPoint() Point { return a.Eval(0) }

// EndPoint returns Eval(1).
func (a Arc) EndPoint() Point { return a.Eval(1) }

// covers reports whether angle theta is on the arc's sweep.
func (a Arc) covers(theta float64) bool {
	if math.Abs(a.Sweep) >= 2*math.Pi {
		return true
	}
	d := theta - a.Start
	if a.Sweep < 0 {
		d = -d
	}
	d = math.Mod(d, 2*math.Pi)
	if d < 0 {
		d += 2 * math.Pi
	}
	return d <= math.Abs(a.Sweep)
}

// Bounds returns the tight bounding box of the arc, from its end points
// and the extremes of the ellipse that lie on the sweep. Non-finite
// fields give EmptyRect.
func (a Arc) Bounds() Rect {
	if !a.finite() {
		return EmptyRect
	}
	r := BoundsOf(a.StartPoint(), a.EndPoint())
	rx, ry := math.Abs(a.Rx), math.Abs(a.Ry)
	rs, rc := sincos(a.Rotation)
	tx := math.Atan2(-ry*rs, rx*rc) // dx/dθ = 0
	ty := math.Atan2(ry*rc, rx*rs)  // dy/dθ = 0
	for _, th := range [4]float64{tx, tx + math.Pi, ty, ty + math.Pi} {
		if a.covers(th) {
			r = r.Extend(a.at(th))
		}
	}
	return r
}

func (a Arc) finite() bool {
	return a.Center.IsFinite() && finite(a.Rx) && finite(a.Ry) && finite(a.Rotation) &&
		finite(a.Start) && finite(a.Sweep)
}

// Length returns the arc length within about tol: exact for circular
// arcs, adaptive quadrature of the elliptic integral otherwise. A tol that
// is not positive and finite means 1e-9 of the arc's size. NaN if a field
// is not finite.
func (a Arc) Length(tol float64) float64 {
	if !a.finite() {
		return math.NaN()
	}
	rx, ry := math.Abs(a.Rx), math.Abs(a.Ry)
	if rx == ry {
		return rx * math.Abs(a.Sweep)
	}
	speed := func(t float64) float64 {
		s, c := math.Sincos(a.Start + t*a.Sweep)
		return math.Hypot(rx*s, ry*c) * math.Abs(a.Sweep)
	}
	return arcLength(speed, math.Max(rx, ry)*math.Abs(a.Sweep), tol)
}

// Reverse returns the same arc traversed the other way.
func (a Arc) Reverse() Arc {
	a.Start += a.Sweep
	a.Sweep = -a.Sweep
	return a
}

// Transform returns the arc mapped by m, which is again an elliptical arc
// (its axes found from the singular value decomposition of m's linear
// part), with Rx ≥ Ry. ok is false when m is singular or a value is not
// finite; a mirroring m flips the sweep direction.
func (a Arc) Transform(m Affine) (b Arc, ok bool) {
	if !a.finite() || !m.IsFinite() || m.Det() == 0 {
		return Arc{}, false
	}
	// N = L·R(rot)·diag(rx, ry), with L = [[A C] [B D]].
	rs, rc := sincos(a.Rotation)
	rx, ry := math.Abs(a.Rx), math.Abs(a.Ry)
	n00 := (m.A*rc + m.C*rs) * rx
	n01 := (-m.A*rs + m.C*rc) * ry
	n10 := (m.B*rc + m.D*rs) * rx
	n11 := (-m.B*rs + m.D*rc) * ry
	sx, sy, phi, theta := svd2(n00, n01, n10, n11)
	b = Arc{Center: m.Apply(a.Center), Rx: sx, Ry: sy, Rotation: phi, Start: a.Start + theta, Sweep: a.Sweep}
	if sy < 0 {
		// diag(sx, sy)(cos u, sin u) = diag(sx, |sy|)(cos −u, sin −u).
		b.Ry, b.Start, b.Sweep = -sy, -b.Start, -b.Sweep
	}
	if !b.finite() {
		return Arc{}, false
	}
	return b, true
}

// segments returns how many equal steps of the sweep keep a polygon
// within tol of the arc, clamped to [1, DefaultMaxFlattenSegments].
func (a Arc) segments(tol float64) int {
	r := math.Max(math.Abs(a.Rx), math.Abs(a.Ry))
	sweep := math.Abs(a.Sweep)
	if !(tol > 0) || !finite(tol) {
		return DefaultMaxFlattenSegments
	}
	if tol >= 2*r || sweep == 0 {
		return 1
	}
	// A chord over angle δ of a circle of radius r is r(1 − cos(δ/2))
	// from it; the ellipse is an affine image of a circle with factor at
	// most r.
	step := 2 * math.Acos(1-tol/r)
	n := math.Ceil(sweep / step)
	switch {
	case !(n >= 1):
		return 1
	case n > DefaultMaxFlattenSegments:
		return DefaultMaxFlattenSegments
	}
	return int(n)
}

// Flatten appends points within tol of the arc to dst, after the start
// point and ending with the end point, and returns the extended slice.
// Bad tolerances are handled as in [QuadBez.Flatten]; an arc with a
// non-finite field appends only EndPoint.
func (a Arc) Flatten(tol float64, dst []Point) []Point {
	if !a.finite() {
		return append(dst, a.EndPoint())
	}
	n := a.segments(tol)
	for i := 1; i <= n; i++ {
		dst = append(dst, a.Eval(float64(i)/float64(n)))
	}
	return dst
}

// Cubics appends cubic Béziers approximating the arc within tol to dst
// and returns the extended slice. Each covers at most a quarter turn;
// smaller tolerances split further. The first starts exactly at
// StartPoint and the last ends exactly at EndPoint; consecutive curves
// share end points exactly. Bad tolerances are handled as in
// [QuadBez.Flatten]; an arc with a non-finite field appends nothing.
func (a Arc) Cubics(tol float64, dst []CubicBez) []CubicBez {
	if !a.finite() {
		return dst
	}
	r := math.Max(math.Abs(a.Rx), math.Abs(a.Ry))
	sweep := math.Abs(a.Sweep)
	n := max(1, int(math.Ceil(sweep/(math.Pi/2)-1e-12)))
	// Error of the standard cubic for a unit circular arc of angle δ
	// (Goldapp): (4/27)·sin⁶(δ/4)/cos²(δ/4).
	cubicErr := func(d float64) float64 {
		s, c := math.Sin(d/4), math.Cos(d/4)
		return 4.0 / 27 * math.Pow(s, 6) / (c * c)
	}
	if tol > 0 && finite(tol) {
		for n < DefaultMaxFlattenSegments && r*cubicErr(sweep/float64(n)) > tol {
			n *= 2
		}
	} else {
		n = DefaultMaxFlattenSegments
	}
	n = min(n, DefaultMaxFlattenSegments)
	rx, ry := math.Abs(a.Rx), math.Abs(a.Ry)
	rs, rc := sincos(a.Rotation)
	// The ellipse is the image of the unit circle under E.
	E := Affine{rc * rx, rs * rx, -rs * ry, rc * ry, a.Center.X, a.Center.Y}
	k := 4.0 / 3 * math.Tan(a.Sweep/float64(n)/4)
	p0 := a.StartPoint()
	for i := 0; i < n; i++ {
		t0 := a.Start + a.Sweep*float64(i)/float64(n)
		t1 := a.Start + a.Sweep*float64(i+1)/float64(n)
		s0, c0 := sincos(t0)
		s1, c1 := sincos(t1)
		p3 := a.Eval(float64(i+1) / float64(n))
		dst = append(dst, CubicBez{
			p0,
			E.Apply(Point{c0 - k*s0, s0 + k*c0}),
			E.Apply(Point{c1 + k*s1, s1 - k*c1}),
			p3,
		})
		p0 = p3
	}
	return dst
}

// SVG returns the arc in SVG endpoint parameterisation (appendix B.2.3).
// ok is false when the arc cannot be written that way: a full ellipse
// (|Sweep| ≥ 2π), a zero sweep, a zero radius, or a non-finite field.
func (a Arc) SVG() (s SVGArc, ok bool) {
	if !a.finite() || a.Sweep == 0 || math.Abs(a.Sweep) >= 2*math.Pi || a.Rx == 0 || a.Ry == 0 {
		return SVGArc{}, false
	}
	return SVGArc{
		From: a.StartPoint(), To: a.EndPoint(),
		Rx: math.Abs(a.Rx), Ry: math.Abs(a.Ry), Rotation: a.Rotation,
		Large: math.Abs(a.Sweep) > math.Pi, Sweep: a.Sweep > 0,
	}, true
}

// Bulge returns tan(Sweep/4), the bulge of the circular arc as a polyline
// vertex value in DXF and DWG (positive counter-clockwise). ok is false
// when the arc is not circular (|Rx| ≠ |Ry|), |Sweep| ≥ 2π or a field is
// not finite.
func (a Arc) Bulge() (b float64, ok bool) {
	if !a.finite() || math.Abs(a.Rx) != math.Abs(a.Ry) || math.Abs(a.Sweep) >= 2*math.Pi {
		return 0, false
	}
	return math.Tan(a.Sweep / 4), true
}

// ArcFromBulge returns the circular arc from p0 to p1 whose bulge is
// bulge (tan of a quarter of the signed sweep, positive counter-clockwise,
// the DXF LWPOLYLINE convention). The arc starts exactly at p0; its end
// point is p1 up to rounding. ok is false when bulge is 0 (a straight
// segment), p0 == p1, or a value is not finite.
func ArcFromBulge(p0, p1 Point, bulge float64) (a Arc, ok bool) {
	if bulge == 0 || p0 == p1 || !finite(bulge) || !p0.IsFinite() || !p1.IsFinite() {
		return Arc{}, false
	}
	d := p1.Sub(p0)
	mid := p0.Lerp(p1, 0.5)
	c := mid.Add(d.Perp().Mul((1 - bulge*bulge) / (4 * bulge)))
	r := p0.Dist(c)
	a = Arc{Center: c, Rx: r, Ry: r, Start: p0.Sub(c).Angle(), Sweep: 4 * math.Atan(bulge)}
	if !a.finite() {
		return Arc{}, false
	}
	return a, true
}

// CircleThrough returns the centre and radius of the circle through a, b
// and c. ok is false when the points are exactly collinear (by [Orient])
// or the result is not finite. The centre is computed relative to a so it
// keeps its precision far from the origin.
func CircleThrough(a, b, c Point) (center Point, r float64, ok bool) {
	if Orient(a, b, c) == Collinear {
		return Point{}, 0, false
	}
	B, C := b.Sub(a), c.Sub(a)
	d := 2 * B.Cross(C)
	bb, cc := B.Dot(B), C.Dot(C)
	u := Point{(C.Y*bb - B.Y*cc) / d, (B.X*cc - C.X*bb) / d}
	center, r = a.Add(u), u.Len()
	if !center.IsFinite() || !finite(r) {
		return Point{}, 0, false
	}
	return center, r, true
}

// SVGArc is an elliptical arc in SVG endpoint parameterisation, as in the
// path command A (SVG 2 §9.3.8 and appendix B.2): from From to To on an
// ellipse with radii Rx, Ry whose x axis is turned by Rotation radians.
// Large selects the arc of more than 180°, Sweep the one drawn in the
// direction of increasing angle (counter-clockwise with y up; on SVG's
// y-down canvas that looks clockwise, which is SVG's own description).
//
// Rotation is in radians; the SVG attribute is in degrees, so multiply
// by π/180 when reading a path.
type SVGArc struct {
	From, To Point
	Rx, Ry   float64
	Rotation float64
	Large    bool
	Sweep    bool
}

// Center converts to centre parameterisation following SVG 2 appendix
// B.2.4, including the radius correction of B.2.5: negative radii are
// used as their absolute values, and radii too small to reach from From
// to To are scaled up uniformly until they just do. ok is false for the
// out-of-range cases of B.2.5, which SVG draws as a straight line from
// From to To (when Rx or Ry is 0) or not at all (when From == To), and
// when a value is not finite.
func (s SVGArc) Center() (a Arc, ok bool) {
	rx, ry := math.Abs(s.Rx), math.Abs(s.Ry)
	if s.From == s.To || rx == 0 || ry == 0 || !s.From.IsFinite() || !s.To.IsFinite() ||
		!finite(rx) || !finite(ry) || !finite(s.Rotation) {
		return Arc{}, false
	}
	sp, cp := sincos(s.Rotation)
	hx, hy := (s.From.X-s.To.X)/2, (s.From.Y-s.To.Y)/2
	x1 := cp*hx + sp*hy
	y1 := -sp*hx + cp*hy
	if lam := (x1*x1)/(rx*rx) + (y1*y1)/(ry*ry); lam > 1 {
		k := math.Sqrt(lam)
		rx, ry = rx*k, ry*k
	}
	num := rx*rx*ry*ry - rx*rx*y1*y1 - ry*ry*x1*x1
	den := rx*rx*y1*y1 + ry*ry*x1*x1
	co := math.Sqrt(math.Max(0, num/den))
	if s.Large == s.Sweep {
		co = -co
	}
	cx1, cy1 := co*rx*y1/ry, -co*ry*x1/rx
	c := Point{
		cp*cx1 - sp*cy1 + (s.From.X+s.To.X)/2,
		sp*cx1 + cp*cy1 + (s.From.Y+s.To.Y)/2,
	}
	ang := func(ux, uy, vx, vy float64) float64 {
		return math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
	}
	ux, uy := (x1-cx1)/rx, (y1-cy1)/ry
	vx, vy := (-x1-cx1)/rx, (-y1-cy1)/ry
	start := ang(1, 0, ux, uy)
	sweep := ang(ux, uy, vx, vy)
	if !s.Sweep && sweep > 0 {
		sweep -= 2 * math.Pi
	} else if s.Sweep && sweep < 0 {
		sweep += 2 * math.Pi
	}
	a = Arc{Center: c, Rx: rx, Ry: ry, Rotation: s.Rotation, Start: start, Sweep: sweep}
	if !a.finite() {
		return Arc{}, false
	}
	return a, true
}
