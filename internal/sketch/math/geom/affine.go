package geom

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
//
// Not implemented yet: it panics with "geom: unimplemented".
func Translate(x, y float64) Affine { panic(unimplemented) }

// Scale returns the scale by sx along x and sy along y about the origin.
//
// Not implemented yet: it panics with "geom: unimplemented".
func Scale(sx, sy float64) Affine { panic(unimplemented) }

// Rotate returns the rotation by rad radians about the origin,
// counter-clockwise with y up (so clockwise on a y-down screen; this is
// the same matrix as image/gfx's Rotate).
//
// Not implemented yet: it panics with "geom: unimplemented".
func Rotate(rad float64) Affine { panic(unimplemented) }

// RotateAbout returns the rotation by rad radians about c.
//
// Not implemented yet: it panics with "geom: unimplemented".
func RotateAbout(rad float64, c Point) Affine { panic(unimplemented) }

// Skew returns the shear that moves x by tan(ax)·y and y by tan(ay)·x,
// with ax and ay in radians (SVG's skewX and skewY combined).
//
// Not implemented yet: it panics with "geom: unimplemented".
func Skew(ax, ay float64) Affine { panic(unimplemented) }

// AffineFromArray returns the transform with A..F taken from m[0]..m[5],
// the order PDF and the canvas use. doc/pdf's Matrix converts with
// geom.AffineFromArray(m).
//
// Not implemented yet: it panics with "geom: unimplemented".
func AffineFromArray(m [6]float64) Affine { panic(unimplemented) }

// Array returns [A, B, C, D, E, F]. pdf.Matrix(m.Array()) converts to
// doc/pdf's Matrix.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (m Affine) Array() [6]float64 { panic(unimplemented) }

// Apply returns p transformed by m.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (m Affine) Apply(p Point) Point { panic(unimplemented) }

// ApplyVector returns v transformed by the linear part of m, ignoring the
// translation (for directions and displacements).
//
// Not implemented yet: it panics with "geom: unimplemented".
func (m Affine) ApplyVector(v Point) Point { panic(unimplemented) }

// Then returns the transform that applies m first and n second:
// m.Then(n).Apply(p) == n.Apply(m.Apply(p)) up to rounding. (image/gfx
// calls this Then too; doc/pdf calls it Mul.)
//
// Not implemented yet: it panics with "geom: unimplemented".
func (m Affine) Then(n Affine) Affine { panic(unimplemented) }

// Det returns the determinant A·D − B·C of the linear part: the factor by
// which m scales areas, negative when m mirrors.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (m Affine) Det() float64 { panic(unimplemented) }

// Invert returns the inverse transform. ok is false, and inv the zero
// Affine, when m is singular (Det is 0) or not finite.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (m Affine) Invert() (inv Affine, ok bool) { panic(unimplemented) }

// MaxScale returns the largest factor by which m stretches any vector
// (the largest singular value of the linear part). Multiply a tolerance
// meant for the output space by 1/MaxScale to get one for the input space.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (m Affine) MaxScale() float64 { panic(unimplemented) }

// IsIdentity reports whether m is exactly [Identity].
//
// Not implemented yet: it panics with "geom: unimplemented".
func (m Affine) IsIdentity() bool { panic(unimplemented) }

// IsFinite reports whether all six fields are finite.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (m Affine) IsFinite() bool { panic(unimplemented) }
