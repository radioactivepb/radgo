package gfx

import (
	"image"
	"math"
)

// Point is a 2D point or vector.
type Point struct{ X, Y float64 }

// Pt is shorthand for Point{x, y}.
func Pt(x, y float64) Point { return Point{x, y} }

// Add returns p+q.
func (p Point) Add(q Point) Point { return Point{p.X + q.X, p.Y + q.Y} }

// Sub returns p-q.
func (p Point) Sub(q Point) Point { return Point{p.X - q.X, p.Y - q.Y} }

// Mul returns p scaled by k.
func (p Point) Mul(k float64) Point { return Point{p.X * k, p.Y * k} }

// Dot returns the dot product of p and q.
func (p Point) Dot(q Point) float64 { return p.X*q.X + p.Y*q.Y }

// Cross returns the z component of the cross product of p and q.
func (p Point) Cross(q Point) float64 { return p.X*q.Y - p.Y*q.X }

// Len returns the distance from the origin to p.
func (p Point) Len() float64 { return math.Hypot(p.X, p.Y) }

// Lerp returns the point a fraction t of the way from p to q.
func (p Point) Lerp(q Point, t float64) Point { return Point{p.X + (q.X-p.X)*t, p.Y + (q.Y-p.Y)*t} }

// Rect is an axis-aligned rectangle given by its top-left corner and size.
type Rect struct{ X, Y, W, H float64 }

// Empty reports whether r has no area.
func (r Rect) Empty() bool { return !(r.W > 0 && r.H > 0) }

// Max returns the bottom-right corner.
func (r Rect) Max() Point { return Point{r.X + r.W, r.Y + r.H} }

// Intersect returns the overlap of r and s, or a zero Rect.
func (r Rect) Intersect(s Rect) Rect {
	x0, y0 := math.Max(r.X, s.X), math.Max(r.Y, s.Y)
	x1, y1 := math.Min(r.X+r.W, s.X+s.W), math.Min(r.Y+r.H, s.Y+s.H)
	if x1 <= x0 || y1 <= y0 {
		return Rect{}
	}
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

// Contains reports whether p lies in r. Like image.Point.In, the left and
// top edges are inside and the right and bottom edges are not, so
// adjacent rectangles never both contain a point. An empty r contains
// nothing.
func (r Rect) Contains(p Point) bool {
	return p.X >= r.X && p.X < r.X+r.W && p.Y >= r.Y && p.Y < r.Y+r.H
}

// Inset shrinks r by d on every side (grows it when d is negative).
func (r Rect) Inset(d float64) Rect { return Rect{r.X + d, r.Y + d, r.W - 2*d, r.H - 2*d} }

// RectFrom converts an integer rectangle.
func RectFrom(r image.Rectangle) Rect {
	return Rect{float64(r.Min.X), float64(r.Min.Y), float64(r.Dx()), float64(r.Dy())}
}

// Affine is a 2D affine transform. It maps (x, y) to
// (A*x + C*y + E, B*x + D*y + F), the same convention as HTML canvas and
// PostScript.
type Affine struct{ A, B, C, D, E, F float64 }

// Identity is the transform that changes nothing.
var Identity = Affine{A: 1, D: 1}

// Translate returns a translation.
func Translate(x, y float64) Affine { return Affine{1, 0, 0, 1, x, y} }

// Scale returns a scale about the origin.
func Scale(sx, sy float64) Affine { return Affine{sx, 0, 0, sy, 0, 0} }

// Rotate returns a rotation by rad radians; positive angles turn clockwise
// on screen because y points down.
func Rotate(rad float64) Affine {
	s, c := math.Sincos(rad)
	return Affine{c, s, -s, c, 0, 0}
}

// Apply transforms a point.
func (m Affine) Apply(p Point) Point {
	return Point{m.A*p.X + m.C*p.Y + m.E, m.B*p.X + m.D*p.Y + m.F}
}

// Then returns the transform that applies m first and n second.
func (m Affine) Then(n Affine) Affine {
	return Affine{
		A: n.A*m.A + n.C*m.B,
		B: n.B*m.A + n.D*m.B,
		C: n.A*m.C + n.C*m.D,
		D: n.B*m.C + n.D*m.D,
		E: n.A*m.E + n.C*m.F + n.E,
		F: n.B*m.E + n.D*m.F + n.F,
	}
}

// Det returns the determinant of the linear part.
func (m Affine) Det() float64 { return m.A*m.D - m.B*m.C }

// Invert returns the inverse transform. ok is false if m is singular.
func (m Affine) Invert() (inv Affine, ok bool) {
	det := m.Det()
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return Affine{}, false
	}
	id := 1 / det
	inv.A = m.D * id
	inv.B = -m.B * id
	inv.C = -m.C * id
	inv.D = m.A * id
	inv.E = -(inv.A*m.E + inv.C*m.F)
	inv.F = -(inv.B*m.E + inv.D*m.F)
	return inv, true
}

// scale returns the largest factor by which m stretches a vector, used to
// convert device-space tolerances into user space.
func (m Affine) scale() float64 {
	// Largest singular value of [[A C] [B D]].
	a, b, c, d := m.A, m.B, m.C, m.D
	s1 := a*a + b*b + c*c + d*d
	s2 := math.Sqrt(math.Max(0, (a*a+c*c-b*b-d*d)*(a*a+c*c-b*b-d*d)+4*(a*b+c*d)*(a*b+c*d)))
	return math.Sqrt((s1 + s2) / 2)
}

// axisAligned reports whether m maps axis-aligned rectangles to
// axis-aligned rectangles without flipping.
func (m Affine) axisAligned() bool { return m.B == 0 && m.C == 0 && m.A > 0 && m.D > 0 }
