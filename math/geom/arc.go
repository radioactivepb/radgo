package geom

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

// Eval returns the point at the fraction t of the sweep (angle
// Start + t·Sweep): the start point at t = 0, the end point at t = 1.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (a Arc) Eval(t float64) Point { panic(unimplemented) }

// StartPoint returns Eval(0).
//
// Not implemented yet: it panics with "geom: unimplemented".
func (a Arc) StartPoint() Point { panic(unimplemented) }

// EndPoint returns Eval(1).
//
// Not implemented yet: it panics with "geom: unimplemented".
func (a Arc) EndPoint() Point { panic(unimplemented) }

// Bounds returns the tight bounding box of the arc.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (a Arc) Bounds() Rect { panic(unimplemented) }

// Length returns the arc length within tol: exact for circular arcs,
// adaptive quadrature of the elliptic integral otherwise.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (a Arc) Length(tol float64) float64 { panic(unimplemented) }

// Reverse returns the same arc traversed the other way.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (a Arc) Reverse() Arc { panic(unimplemented) }

// Transform returns the arc mapped by m, which is again an elliptical arc
// (its axes found from the singular value decomposition of m's linear
// part). ok is false when m is singular or not finite; a mirroring m
// flips the sweep direction.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (a Arc) Transform(m Affine) (b Arc, ok bool) { panic(unimplemented) }

// Flatten appends points within tol of the arc to dst, after the start
// point and ending with the end point, and returns the extended slice.
// Bad tolerances are handled as in [QuadBez.Flatten].
//
// Not implemented yet: it panics with "geom: unimplemented".
func (a Arc) Flatten(tol float64, dst []Point) []Point { panic(unimplemented) }

// Cubics appends cubic Béziers approximating the arc within tol to dst
// and returns the extended slice. Each covers at most a quarter turn;
// smaller tolerances split further. The first starts exactly at
// StartPoint and the last ends exactly at EndPoint; consecutive curves
// share end points exactly.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (a Arc) Cubics(tol float64, dst []CubicBez) []CubicBez { panic(unimplemented) }

// SVG returns the arc in SVG endpoint parameterisation (appendix B.2.3).
// ok is false when the arc cannot be written that way: a full ellipse
// (|Sweep| ≥ 2π), a zero sweep, or a non-finite field.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (a Arc) SVG() (s SVGArc, ok bool) { panic(unimplemented) }

// Bulge returns tan(Sweep/4), the bulge of the circular arc as a polyline
// vertex value in DXF and DWG (positive counter-clockwise). ok is false
// when the arc is not circular (Rx ≠ Ry) or |Sweep| ≥ 2π.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (a Arc) Bulge() (b float64, ok bool) { panic(unimplemented) }

// ArcFromBulge returns the circular arc from p0 to p1 whose bulge is
// bulge (tan of a quarter of the signed sweep, positive counter-clockwise,
// the DXF LWPOLYLINE convention). ok is false when bulge is 0 (a straight
// segment), p0 == p1, or a value is not finite.
//
// Not implemented yet: it panics with "geom: unimplemented".
func ArcFromBulge(p0, p1 Point, bulge float64) (a Arc, ok bool) { panic(unimplemented) }

// CircleThrough returns the centre and radius of the circle through a, b
// and c. ok is false when the points are exactly collinear (by [Orient])
// or the result is not finite. The centre is computed relative to a so it
// keeps its precision far from the origin.
//
// Not implemented yet: it panics with "geom: unimplemented".
func CircleThrough(a, b, c Point) (center Point, r float64, ok bool) { panic(unimplemented) }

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
// B.2.4, including the radius correction of B.2.5: radii too small to
// reach from From to To are scaled up uniformly until they just do. ok is
// false for the out-of-range cases of B.2.5, which SVG draws as a
// straight line from From to To (when Rx or Ry is 0) or not at all (when
// From == To), and when a value is not finite.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (s SVGArc) Center() (a Arc, ok bool) { panic(unimplemented) }
