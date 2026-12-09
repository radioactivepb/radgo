package geom

// Point is a 2D point or vector in the caller's coordinate units. The
// zero value is the origin.
//
// One type serves as both point and vector (a displacement), as in the
// image/gfx and cad/drawing packages; the methods say which reading they
// use. Point has the same fields as those packages' Point types, so
// geom.Point(q) and gfx.Point(p) convert directly.
//
// Methods do plain float64 arithmetic: NaN and Inf propagate, and no
// method panics.
type Point struct{ X, Y float64 }

// Pt is shorthand for Point{x, y}.
func Pt(x, y float64) Point { panic(errUnimplemented) }

// Add returns p+q.
func (p Point) Add(q Point) Point { panic(errUnimplemented) }

// Sub returns p−q, the vector from q to p.
func (p Point) Sub(q Point) Point { panic(errUnimplemented) }

// Mul returns p scaled by k. (The name matches image/gfx's Point.Mul;
// cad/drawing calls the same operation Scale.)
func (p Point) Mul(k float64) Point { panic(errUnimplemented) }

// Neg returns −p.
func (p Point) Neg() Point { panic(errUnimplemented) }

// Dot returns the dot product p·q.
func (p Point) Dot(q Point) float64 { panic(errUnimplemented) }

// Cross returns the z component of the cross product p×q, positive when
// q points counter-clockwise from p. It is rounded float64 arithmetic;
// use [Orient] when only the sign matters and it must be exact.
func (p Point) Cross(q Point) float64 { panic(errUnimplemented) }

// Len returns the length of p as a vector, computed with math.Hypot so it
// does not overflow for large coordinates.
func (p Point) Len() float64 { panic(errUnimplemented) }

// Dist returns the distance from p to q.
func (p Point) Dist(q Point) float64 { panic(errUnimplemented) }

// Lerp returns the point a fraction t of the way from p to q: p at t = 0
// and exactly q at t = 1. t outside [0, 1] extrapolates.
func (p Point) Lerp(q Point, t float64) Point { panic(errUnimplemented) }

// Normalize returns p scaled to length 1, or the zero Point when p has
// length zero or is not finite.
func (p Point) Normalize() Point { panic(errUnimplemented) }

// Perp returns p turned 90° counter-clockwise: (−Y, X).
func (p Point) Perp() Point { panic(errUnimplemented) }

// Angle returns the direction of p in radians in (−π, π], measured
// counter-clockwise from +X (math.Atan2(p.Y, p.X)).
func (p Point) Angle() float64 { panic(errUnimplemented) }

// IsFinite reports whether both coordinates are neither NaN nor ±Inf.
func (p Point) IsFinite() bool { panic(errUnimplemented) }

// PointLike is any struct type with exactly the fields X, Y float64, such
// as image/gfx's Point or cad/drawing's Point. It lets [PointsFrom] and
// [PointsTo] convert slices without geom importing those packages.
type PointLike interface{ ~struct{ X, Y float64 } }

// PointsFrom returns a new slice with the points of s converted to Point.
// It does not keep s.
//
//	ring := geom.Ring(geom.PointsFrom(drawingPoints))
func PointsFrom[E PointLike](s []E) []Point { panic(errUnimplemented) }

// PointsTo returns a new slice with the points of s converted to E. It
// does not keep s.
//
//	pts := geom.PointsTo[drawing.Point](ring)
func PointsTo[E PointLike](s []Point) []E { panic(errUnimplemented) }
