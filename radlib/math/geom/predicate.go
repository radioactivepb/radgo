package geom

import (
	"math"
	"math/big"
)

// Orientation is the turn direction of three points, the sign of
// [Orient2D].
type Orientation int8

// Orientations. The values are the sign of the turn, so they can be
// multiplied and compared with 0.
const (
	Clockwise        Orientation = -1 // c is right of the line a→b
	Collinear        Orientation = 0  // a, b and c lie on one line
	CounterClockwise Orientation = 1  // c is left of the line a→b
)

// String returns "clockwise", "collinear" or "counter-clockwise".
func (o Orientation) String() string {
	switch {
	case o < 0:
		return "clockwise"
	case o > 0:
		return "counter-clockwise"
	}
	return "collinear"
}

const (
	epsilon = 0x1p-53 // half an ulp of 1: the unit roundoff

	// Error bounds of the floating-point filters, from Shewchuk,
	// "Adaptive Precision Floating-Point Arithmetic and Fast Robust
	// Geometric Predicates" (1997), ccwerrboundA and iccerrboundA.
	ccwErrBound = (3 + 16*epsilon) * epsilon
	iccErrBound = (10 + 96*epsilon) * epsilon

	// The filters' relative error bounds assume no underflow. Below this
	// magnitude of the permanent the exact path is taken instead; it
	// leaves a margin of about 2^700 over the absolute error that
	// underflow can add.
	filterMin = 0x1p-300

	// orientMin is the same limit for the orientation filter, whose two
	// products are not multiplied further: the bound's slack of about
	// 2^-106 of the sum stays far above the 2^-1074 of underflow.
	orientMin = 0x1p-900

	// Precisions (bits) that make the big.Float paths exact: a
	// difference of two float64 values is a multiple of 2^-1074 below
	// 2^1025, so it needs at most 2099 bits; a product of k of them k
	// times that, plus a few bits for sums. 2151 (2098+53) per factor
	// leaves a margin over that.
	orientPrec   = 2*2151 + 8
	inCirclePrec = 4*2151 + 16
)

// Orient2D returns a value whose sign is exactly the sign of the
// determinant
//
//	| a.X−c.X  a.Y−c.Y |
//	| b.X−c.X  b.Y−c.Y |
//
// that is, positive when a, b, c turn counter-clockwise (c is left of the
// directed line a→b with y up), negative when they turn clockwise and
// exactly zero only when the three points are exactly collinear. The
// magnitude approximates twice the signed area of the triangle (it may
// be ±Inf or the smallest subnormal when the true value is beyond the
// float64 range).
//
// The sign is exact for every finite input: a floating-point filter with
// Shewchuk's error bound decides the common case, and an exact math/big
// computation decides the rest (nearly collinear points, and
// intermediates that could overflow or underflow float64). If any
// coordinate is NaN or ±Inf the result is NaN.
func Orient2D(a, b, c Point) float64 {
	if !a.IsFinite() || !b.IsFinite() || !c.IsFinite() {
		return math.NaN()
	}
	return crossDiff(c, a, c, b)
}

// crossDiff returns (b−a)×(d−c) with an exact sign, as [Orient2D] does
// (Orient2D(a, b, c) is crossDiff(c, a, c, b)). The inputs must be finite.
func crossDiff(a, b, c, d Point) float64 {
	if v, ok := crossFast(a, b, c, d); ok {
		return v
	}
	return crossExact(a, b, c, d)
}

// crossFast is crossDiff where float64 arithmetic can decide the sign;
// ok is false where it cannot.
func crossFast(a, b, c, d Point) (v float64, ok bool) {
	dx1, dy1, dx2, dy2 := b.X-a.X, b.Y-a.Y, d.X-c.X, d.Y-c.Y
	if (dx1 == 0 || dy2 == 0) && (dy1 == 0 || dx2 == 0) {
		// Both products have an exactly zero factor (a rounded
		// difference is zero only when the operands are equal), so the
		// determinant is exactly zero. This is common on axis-aligned
		// input and saves the exact path.
		return 0, true
	}
	l := dx1 * dy2
	r := dy1 * dx2
	det := l - r
	sum := math.Abs(l) + math.Abs(r)
	if !(sum > orientMin && sum <= math.MaxFloat64) {
		return 0, false
	}
	if math.Abs(det) >= ccwErrBound*sum {
		return det, true
	}
	// Input on a grid (whole numbers, say) often has exact differences.
	// Then l and r are the rounded exact products, so they are in the
	// order of the exact ones, and when they are equal their rounding
	// errors, which FMA gives exactly, decide.
	if diffTail(b.X, a.X, dx1) != 0 || diffTail(b.Y, a.Y, dy1) != 0 ||
		diffTail(d.X, c.X, dx2) != 0 || diffTail(d.Y, c.Y, dy2) != 0 {
		return 0, false
	}
	tail := math.FMA(dx1, dy2, -l) - math.FMA(dy1, dx2, -r)
	if l == r {
		return tail, true
	}
	v = det + tail
	return v, v != 0 && (v > 0) == (det > 0)
}

// diffTail returns the rounding error of x = a−b: x plus the result is
// exactly a−b (Knuth's TwoDiff).
func diffTail(a, b, x float64) float64 {
	bv := a - x
	av := x + bv
	return (a - av) + (bv - b)
}

// crossExact is crossDiff with math/big. It takes a microsecond or more
// where crossFast takes a few nanoseconds.
func crossExact(a, b, c, d Point) float64 {
	prec := uint(orientPrec)
	bl := new(big.Float).SetPrec(prec).Mul(bigSub(prec, b.X, a.X), bigSub(prec, d.Y, c.Y))
	br := new(big.Float).SetPrec(prec).Mul(bigSub(prec, b.Y, a.Y), bigSub(prec, d.X, c.X))
	return bigToFloat(bl.Sub(bl, br))
}

func bigSub(prec uint, x, y float64) *big.Float {
	bx := new(big.Float).SetPrec(prec).SetFloat64(x)
	return bx.Sub(bx, new(big.Float).SetFloat64(y))
}

// bigToFloat rounds x to float64 keeping a non-zero x non-zero.
func bigToFloat(x *big.Float) float64 {
	f, _ := x.Float64()
	if f == 0 && x.Sign() != 0 {
		return math.Copysign(math.SmallestNonzeroFloat64, float64(x.Sign()))
	}
	return f
}

// Orient returns the exact sign of [Orient2D] as an Orientation. It
// returns Collinear when any coordinate is NaN or ±Inf.
func Orient(a, b, c Point) Orientation {
	return orientOf(Orient2D(a, b, c))
}

// orientOf returns the sign of d; NaN gives Collinear.
func orientOf(d float64) Orientation {
	switch {
	case d > 0:
		return CounterClockwise
	case d < 0:
		return Clockwise
	}
	return Collinear
}

// InCircle returns a value whose sign is exactly the sign of the in-circle
// determinant: positive when d lies strictly inside the circle through a,
// b and c, negative when strictly outside and zero when exactly on it,
// provided a, b, c turn counter-clockwise; the sign is reversed when they
// turn clockwise. When a, b, c are collinear the "circle" is their line
// and the sign says on which side of it d lies.
//
// Exactness and NaN behaviour are as for [Orient2D]; the filter is
// Shewchuk's incircle bound.
func InCircle(a, b, c, d Point) float64 {
	if !a.IsFinite() || !b.IsFinite() || !c.IsFinite() || !d.IsFinite() {
		return math.NaN()
	}
	adx, ady := a.X-d.X, a.Y-d.Y
	bdx, bdy := b.X-d.X, b.Y-d.Y
	cdx, cdy := c.X-d.X, c.Y-d.Y
	bdxcdy, cdxbdy := bdx*cdy, cdx*bdy
	cdxady, adxcdy := cdx*ady, adx*cdy
	adxbdy, bdxady := adx*bdy, bdx*ady
	alift := adx*adx + ady*ady
	blift := bdx*bdx + bdy*bdy
	clift := cdx*cdx + cdy*cdy
	det := alift*(bdxcdy-cdxbdy) + blift*(cdxady-adxcdy) + clift*(adxbdy-bdxady)
	perm := (math.Abs(bdxcdy)+math.Abs(cdxbdy))*alift +
		(math.Abs(cdxady)+math.Abs(adxcdy))*blift +
		(math.Abs(adxbdy)+math.Abs(bdxady))*clift
	if perm > filterMin && perm <= math.MaxFloat64 && math.Abs(det) >= iccErrBound*perm {
		return det
	}
	return inCircleExact(a, b, c, d)
}

func inCircleExact(a, b, c, d Point) float64 {
	prec := uint(inCirclePrec)
	adx, ady := bigSub(prec, a.X, d.X), bigSub(prec, a.Y, d.Y)
	bdx, bdy := bigSub(prec, b.X, d.X), bigSub(prec, b.Y, d.Y)
	cdx, cdy := bigSub(prec, c.X, d.X), bigSub(prec, c.Y, d.Y)
	nf := func() *big.Float { return new(big.Float).SetPrec(prec) }
	lift := func(x, y *big.Float) *big.Float {
		s := nf().Mul(x, x)
		return s.Add(s, nf().Mul(y, y))
	}
	cross := func(x1, y1, x2, y2 *big.Float) *big.Float {
		s := nf().Mul(x1, y2)
		return s.Sub(s, nf().Mul(y1, x2))
	}
	det := nf().Mul(lift(adx, ady), cross(bdx, bdy, cdx, cdy))
	det.Add(det, nf().Mul(lift(bdx, bdy), cross(cdx, cdy, adx, ady)))
	det.Add(det, nf().Mul(lift(cdx, cdy), cross(adx, ady, bdx, bdy)))
	return bigToFloat(det)
}
