package geom

import "math"

// Affine is a 2D affine transform. It maps (x, y) to
//
//	(A·x + C·y + E, B·x + D·y + F)
//
// which is the convention of PostScript, PDF (the matrix [a b c d e f])
// and the HTML canvas (setTransform(a, b, c, d, e, f)). image/gfx's Affine
// has the same fields and meaning, so gfx.Affine(m) and geom.Affine(g)
// convert directly; a transform stored as six numbers in that order (such
// as doc/pdf's Matrix) converts with [AffineFromArray] and [Affine.Array].
//
// The zero value maps every point to the origin; it is not the identity.
// Use [Identity] or one of the constructors. Affine is a plain value and
// safe for concurrent use.
type Affine struct{ A, B, C, D, E, F float64 }

// Identity is the transform that changes nothing. Do not modify it.
var Identity = Affine{A: 1, D: 1}

// Translate returns the translation by (x, y).
func Translate(x, y float64) Affine { return Affine{1, 0, 0, 1, x, y} }

// Scale returns the scale by sx along x and sy along y about the origin.
func Scale(sx, sy float64) Affine { return Affine{sx, 0, 0, sy, 0, 0} }

// Rotate returns the rotation by rad radians about the origin,
// counter-clockwise with y up (so clockwise on a y-down screen; this is
// the same matrix as image/gfx's Rotate). Multiples of π/2 give exact
// zeros and ones.
func Rotate(rad float64) Affine {
	s, c := sincos(rad)
	return Affine{c, s, -s, c, 0, 0}
}

// sincos is math.Sincos with exact results at multiples of π/2, so that
// quarter turns do not leave 6e-17 residues.
func sincos(rad float64) (s, c float64) {
	if q := rad / (math.Pi / 2); q == math.Trunc(q) && math.Abs(q) < 1<<52 {
		switch int64(math.Mod(q, 4)+4) % 4 {
		case 0:
			return 0, 1
		case 1:
			return 1, 0
		case 2:
			return 0, -1
		default:
			return -1, 0
		}
	}
	return math.Sincos(rad)
}

// RotateAbout returns the rotation by rad radians about c.
func RotateAbout(rad float64, c Point) Affine {
	return Translate(-c.X, -c.Y).Then(Rotate(rad)).Then(Translate(c.X, c.Y))
}

// Skew returns the shear that moves x by tan(ax)·y and y by tan(ay)·x,
// with ax and ay in radians (SVG's skewX and skewY combined).
func Skew(ax, ay float64) Affine { return Affine{1, math.Tan(ay), math.Tan(ax), 1, 0, 0} }

// AffineFromArray returns the transform with A..F taken from m[0]..m[5],
// the order PDF and the canvas use. doc/pdf's Matrix converts with
// geom.AffineFromArray(m).
func AffineFromArray(m [6]float64) Affine { return Affine{m[0], m[1], m[2], m[3], m[4], m[5]} }

// Array returns [A, B, C, D, E, F]. pdf.Matrix(m.Array()) converts to
// doc/pdf's Matrix.
func (m Affine) Array() [6]float64 { return [6]float64{m.A, m.B, m.C, m.D, m.E, m.F} }

// Apply returns p transformed by m.
func (m Affine) Apply(p Point) Point {
	return Point{m.A*p.X + m.C*p.Y + m.E, m.B*p.X + m.D*p.Y + m.F}
}

// ApplyVector returns v transformed by the linear part of m, ignoring the
// translation (for directions and displacements).
func (m Affine) ApplyVector(v Point) Point {
	return Point{m.A*v.X + m.C*v.Y, m.B*v.X + m.D*v.Y}
}

// Then returns the transform that applies m first and n second:
// m.Then(n).Apply(p) == n.Apply(m.Apply(p)) up to rounding. (image/gfx
// calls this Then too; doc/pdf calls it Mul.)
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

// Det returns the determinant A·D − B·C of the linear part: the factor by
// which m scales areas, negative when m mirrors.
func (m Affine) Det() float64 { return m.A*m.D - m.B*m.C }

// Invert returns the inverse transform. ok is false, and inv the zero
// Affine, when m is singular (Det is 0) or not finite.
func (m Affine) Invert() (inv Affine, ok bool) {
	det := m.Det()
	if det == 0 || !finite(det) || !m.IsFinite() {
		return Affine{}, false
	}
	id := 1 / det
	inv.A = m.D * id
	inv.B = -m.B * id
	inv.C = -m.C * id
	inv.D = m.A * id
	inv.E = -(inv.A*m.E + inv.C*m.F)
	inv.F = -(inv.B*m.E + inv.D*m.F)
	if !inv.IsFinite() {
		return Affine{}, false
	}
	return inv, true
}

// MaxScale returns the largest factor by which m stretches any vector
// (the largest singular value of the linear part). Multiply a tolerance
// meant for the output space by 1/MaxScale to get one for the input space.
func (m Affine) MaxScale() float64 {
	sx, sy, _, _ := svd2(m.A, m.C, m.B, m.D)
	return math.Max(math.Abs(sx), math.Abs(sy))
}

// svd2 decomposes the 2×2 matrix [[a, b], [c, d]] (row major) as
// Rot(phi)·diag(sx, sy)·Rot(theta), with sx ≥ |sy|; sy is negative when
// the matrix mirrors.
func svd2(a, b, c, d float64) (sx, sy, phi, theta float64) {
	e, f := (a+d)/2, (a-d)/2
	g, h := (c+b)/2, (c-b)/2
	q, r := math.Hypot(e, h), math.Hypot(f, g)
	sx, sy = q+r, q-r
	a1, a2 := math.Atan2(g, f), math.Atan2(h, e)
	return sx, sy, (a2 + a1) / 2, (a2 - a1) / 2
}

// IsIdentity reports whether m is exactly [Identity].
func (m Affine) IsIdentity() bool { return m == Identity }

// IsFinite reports whether all six fields are finite.
func (m Affine) IsFinite() bool {
	return finite(m.A) && finite(m.B) && finite(m.C) && finite(m.D) && finite(m.E) && finite(m.F)
}
