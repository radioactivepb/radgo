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
func Translate(x, y float64) Affine { panic(errUnimplemented) }

// Scale returns the scale by sx along x and sy along y about the origin.
func Scale(sx, sy float64) Affine { panic(errUnimplemented) }

// Rotate returns the rotation by rad radians about the origin,
// counter-clockwise with y up (so clockwise on a y-down screen; this is
// the same matrix as image/gfx's Rotate).
func Rotate(rad float64) Affine { panic(errUnimplemented) }

// RotateAbout returns the rotation by rad radians about c.
func RotateAbout(rad float64, c Point) Affine { panic(errUnimplemented) }

// Skew returns the shear that moves x by tan(ax)·y and y by tan(ay)·x,
// with ax and ay in radians (SVG's skewX and skewY combined).
func Skew(ax, ay float64) Affine { panic(errUnimplemented) }

// AffineFromArray returns the transform with A..F taken from m[0]..m[5],
// the order PDF and the canvas use. doc/pdf's Matrix converts with
// geom.AffineFromArray(m).
func AffineFromArray(m [6]float64) Affine { panic(errUnimplemented) }

// Array returns [A, B, C, D, E, F]. pdf.Matrix(m.Array()) converts to
// doc/pdf's Matrix.
func (m Affine) Array() [6]float64 { panic(errUnimplemented) }

// Apply returns p transformed by m.
func (m Affine) Apply(p Point) Point { panic(errUnimplemented) }

// ApplyVector returns v transformed by the linear part of m, ignoring the
// translation (for directions and displacements).
func (m Affine) ApplyVector(v Point) Point { panic(errUnimplemented) }

// Then returns the transform that applies m first and n second:
// m.Then(n).Apply(p) == n.Apply(m.Apply(p)) up to rounding. (image/gfx
// calls this Then too; doc/pdf calls it Mul.)
func (m Affine) Then(n Affine) Affine { panic(errUnimplemented) }

// Det returns the determinant A·D − B·C of the linear part: the factor by
// which m scales areas, negative when m mirrors.
func (m Affine) Det() float64 { panic(errUnimplemented) }

// Invert returns the inverse transform. ok is false, and inv the zero
// Affine, when m is singular (Det is 0) or not finite.
func (m Affine) Invert() (inv Affine, ok bool) { panic(errUnimplemented) }

// MaxScale returns the largest factor by which m stretches any vector
// (the largest singular value of the linear part). Multiply a tolerance
// meant for the output space by 1/MaxScale to get one for the input space.
func (m Affine) MaxScale() float64 { panic(errUnimplemented) }

// IsIdentity reports whether m is exactly [Identity].
func (m Affine) IsIdentity() bool { panic(errUnimplemented) }

// IsFinite reports whether all six fields are finite.
func (m Affine) IsFinite() bool { panic(errUnimplemented) }
