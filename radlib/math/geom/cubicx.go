package geom

import (
	"cmp"
	"math"
	"math/big"
	"math/bits"
	"slices"
)

// IntersectCubic returns the points where c and d meet, sorted by T (then
// U): the solutions of c(T) = d(U) with both parameters in [0, 1]. Each
// pair of parameters is one hit, however the curves meet there (a
// crossing, a touch, a common end or a cusp), so a point that a loop
// passes twice gives a hit for each time. There are at most 9 unless
// overlap is true.
//
// The hits are exact for the control points as given: every hit is a true
// solution, none is missed and none is listed twice, no matter how close
// together they are or how nearly equal the curves. Only the results are
// rounded: T and U are within 2^-53 of the exact parameters, and exactly
// 0 or 1 at a curve's end. So hits closer than that can have equal T and
// U.
//
// Exact also means that near misses are not hits, at any overlapTol.
// Curves that pass each other by one unit in the last place do not meet.
// In this IntersectCubic differs from [CubicBez.IntersectLine] and
// [CubicBez.IntersectSegment], which also find touches and ends that are
// off by rounding only. A crossing is safe: the halves that Split returns
// have the same point at the cut, so when one of them misses a crossing
// there, the other has it. But rounded control points can turn a touch
// into no hit or two close ones, and an end calculated to lie on the other
// curve, such as d.P0 = c.Eval(t), is a hit only about half the time. To
// find ends that lie on the other curve within a distance, ask
// [CubicBez.Nearest] about each of the four ends; an end that also crosses
// the other curve is then found both ways.
//
// overlap is true when c and d share a piece of positive length: they are
// parts of one curve, or both are straight and cover a common part of one
// line. hits then holds only the parameters at the two ends of the shared
// piece, not other points where the curves may meet. (Straight curves can
// turn back and pass an end more than once; then every pair of parameters
// there is a hit, at most 12.)
//
// overlapTol is for overlaps only. Parts of one curve, such as those that
// Split and Sub return, have rounded control points, so exactly they
// rarely overlap: they miss each other or cross at random points. With an
// overlapTol above 0, pieces count as shared, too, when c and d run along
// them within overlapTol of each other all the way, the parameter of one a
// linear function of the other's, from an end of c or d to another and
// over a distance of more than 4·overlapTol. A good value is 1e-12 times
// the largest coordinate, or more if the parts were computed with larger
// errors. That a piece is within overlapTol is proven (up to rounding of a
// few units in the last place); that every such piece is found is not. If
// overlapTol is 0, negative or not finite, only exact overlaps count.
//
// A curve that is a single point is taken to be there at parameter 0
// only. A non-finite control point gives no hits. Coordinates more than
// 2^200 times smaller than the largest one can be rounded, to multiples
// of 2^-256 of it; a curve that is all that small can become a point.
//
// Curves whose control points a line separates take well under a
// microsecond. For others IntersectCubic calculates with whole numbers of
// hundreds to thousands of bits. That takes about 0.1 ms, and up to about
// 20 ms for the slowest input that a search for slow ones found.
//
// Experimental: new in 0.6.
func (c CubicBez) IntersectCubic(d CubicBez, overlapTol float64) (hits []CurveHit, overlap bool) {
	cp, dp := [4]Point{c.P0, c.P1, c.P2, c.P3}, [4]Point{d.P0, d.P1, d.P2, d.P3}
	for i := range cp {
		if !cp[i].IsFinite() || !dp[i].IsFinite() {
			return nil, false
		}
	}
	// A curve lies within the bounds of its control points.
	if BoundsOf(cp[:]...).Overlaps(BoundsOf(dp[:]...)) && !hullsApart(&cp, &dp, 0) {
		hits, overlap = meetCubics(exactCubics(&cp, &dp))
	}
	if !overlap && overlapTol > 0 && finite(overlapTol) && !hullsApart(&cp, &dp, overlapTol) {
		if ends, ok := nearOverlap(c, d, overlapTol); ok {
			hits, overlap = ends[:], true
		}
	}
	slices.SortFunc(hits, func(a, b CurveHit) int {
		return cmp.Or(cmp.Compare(a.T, b.T), cmp.Compare(a.U, b.U))
	})
	for i := range hits {
		p := c.Eval(hits[i].T)
		if !p.IsFinite() {
			// Differences of the control points overflowed.
			p = c.Transform(Scale(0.25, 0.25)).Eval(hits[i].T).Mul(4)
		}
		hits[i].P = p
	}
	return hits, overlap
}

// hullsApart reports whether a line along two of the control points of
// one curve provably separates the two sets, with a gap of more than tol.
// False means only that no such line was found.
func hullsApart(p, q *[4]Point, tol float64) bool {
	m := 0.0
	for i := range p {
		m = max(m, math.Abs(p[i].X), math.Abs(p[i].Y), math.Abs(q[i].X), math.Abs(q[i].Y))
	}
	if !(m < 0x1p500 && m > 0x1p-400) {
		return false
	}
	for _, s := range [2]*[4]Point{p, q} {
		for i := range 3 {
			for j := i + 1; j < 4; j++ {
				dx, dy := s[j].X-s[i].X, s[j].Y-s[i].Y
				side := func(a Point) float64 { return dx*a.Y - dy*a.X }
				p0, p1 := side(p[0]), side(p[0])
				q0, q1 := side(q[0]), side(q[0])
				for k := 1; k < 4; k++ {
					a, b := side(p[k]), side(q[k])
					p0, p1 = min(p0, a), max(p1, a)
					q0, q1 = min(q0, b), max(q1, b)
				}
				// dx and dy may be rounded: any direction will do. side
				// has two products and a difference, each within a factor
				// 1 ± 2^-53, so it is off by less than 2^-51 times this.
				// Far above the smallest float64, underflow adds nothing.
				e := (math.Abs(dx) + math.Abs(dy)) * (m*0x1p-50 + tol)
				if e > 0x1p-1000 && (q0-p1 > e || p0-q1 > e) {
					return true
				}
			}
		}
	}
	return false
}

// intCubic is a cubic curve a[0] + a[1]·t + a[2]·t² + a[3]·t³ with
// whole-number coefficients.
type intCubic struct{ a [4]intVec }

type intVec struct{ x, y *big.Int }

func (v intVec) zero() bool { return v.x.Sign() == 0 && v.y.Sign() == 0 }

// cross returns v×w.
func (v intVec) cross(w intVec) *big.Int { return det2(v.x, w.y, v.y, w.x) }

// det2 returns a·b − c·d.
func det2(a, b, c, d *big.Int) *big.Int {
	r := new(big.Int).Mul(a, b)
	return r.Sub(r, new(big.Int).Mul(c, d))
}

func (v intVec) dot(w intVec) *big.Int {
	r := new(big.Int).Mul(v.x, w.x)
	return r.Add(r, new(big.Int).Mul(v.y, w.y))
}

// gridBits is the size in bits of the largest whole number that
// exactCubics makes. It bounds the time of IntersectCubic.
const gridBits = 256

// exactCubics converts two curves to whole numbers: all coordinates times
// one power of two. That is exact unless some are more than 2^200 times
// smaller than the largest; those are rounded towards zero.
func exactCubics(p, q *[4]Point) (c, d *intCubic) {
	var mant, exp [16]int64
	low, high := int64(1<<20), int64(-1<<20)
	for i := range 16 {
		pt := p[i/2%4]
		if i >= 8 {
			pt = q[i/2%4]
		}
		v := pt.X
		if i%2 == 1 {
			v = pt.Y
		}
		if v == 0 {
			continue
		}
		f, e := math.Frexp(v)
		m := int64(math.Ldexp(f, 53))
		e -= 53
		for m&1 == 0 {
			m >>= 1
			e++
		}
		mant[i], exp[i] = m, int64(e)
		low = min(low, exp[i])
		high = max(high, exp[i]+int64(bits.Len64(uint64(max(m, -m)))))
	}
	low = max(low, high-gridBits)
	at := func(i int) *big.Int {
		v := big.NewInt(mant[i])
		if mant[i] == 0 {
			return v
		}
		if s := low - exp[i]; s > 0 {
			return v.Quo(v, new(big.Int).Lsh(big.NewInt(1), uint(s)))
		}
		return v.Lsh(v, uint(exp[i]-low))
	}
	three := big.NewInt(3)
	// power returns the coefficients for the control values at i, i+2,
	// i+4 and i+6.
	power := func(i int) (a [4]*big.Int) {
		p0, p1, p2, p3 := at(i), at(i+2), at(i+4), at(i+6)
		d1 := new(big.Int).Sub(p1, p0)
		d2 := new(big.Int).Sub(p2, p1)
		a[0] = p0
		a[1] = new(big.Int).Mul(three, d1)
		a[2] = new(big.Int).Sub(d2, d1)
		a[2].Mul(a[2], three)
		a[3] = new(big.Int).Sub(p3, p0)
		a[3].Sub(a[3], d2.Mul(d2, three))
		return a
	}
	build := func(i int) *intCubic {
		x, y := power(i), power(i+1)
		b := new(intCubic)
		for j := range b.a {
			b.a[j] = intVec{x[j], y[j]}
		}
		return b
	}
	return build(0), build(8)
}

// dir returns the last coefficient of b that is not zero, b's direction
// if it is straight, and false if b is a single point.
func (b *intCubic) dir() (intVec, bool) {
	for i := 3; i > 0; i-- {
		if !b.a[i].zero() {
			return b.a[i], true
		}
	}
	return intVec{}, false
}

// straight reports whether b lies on a line.
func (b *intCubic) straight() bool {
	v, _ := b.dir()
	for i := 1; i < 4 && v.x != nil; i++ {
		if b.a[i].cross(v).Sign() != 0 {
			return false
		}
	}
	return true
}

// along returns (b(t) − o)×v, or (b(t) − o)·v, as a polynomial in t.
func (b *intCubic) along(o, v intVec, f func(a, v intVec) *big.Int) intPoly {
	p := make(intPoly, 4)
	for i, a := range b.a {
		if i == 0 {
			a = intVec{new(big.Int).Sub(a.x, o.x), new(big.Int).Sub(a.y, o.y)}
		}
		p[i] = f(a, v)
	}
	return p.trim()
}

// meetCubics does the work of IntersectCubic, without P and in any order.
func meetCubics(c, d *intCubic) (hits []CurveHit, overlap bool) {
	swap := false
	_, okc := c.dir()
	_, okd := d.dir()
	switch {
	case !okc:
		return meetPoint(d, c.a[0], true), false
	case !okd:
		return meetPoint(c, d.a[0], false), false
	case !d.straight():
	case !c.straight():
		c, d, swap = d, c, true
	default:
		return meetStraight(c, d)
	}
	hits, overlap = meetCurved(c, newImplicit(d))
	if swap {
		for i := range hits {
			hits[i].T, hits[i].U = hits[i].U, hits[i].T
		}
	}
	return hits, overlap
}

// meetPoint returns where b passes the point o. The other curve is all at
// o; onU says that b's parameter is U.
func meetPoint(b *intCubic, o intVec, onU bool) []CurveHit {
	x := b.along(o, intVec{big.NewInt(1), new(big.Int)}, intVec.dot)
	y := b.along(o, intVec{new(big.Int), big.NewInt(1)}, intVec.dot)
	g := x.gcd(y)
	if len(g) == 0 {
		return []CurveHit{{}} // both curves are this point
	}
	var hits []CurveHit
	for _, r := range g.squarefree().roots() {
		h := CurveHit{T: r.float()}
		if onU {
			h.T, h.U = 0, h.T
		}
		hits = append(hits, h)
	}
	return hits
}

// implicit is a curve d that is not straight, seen from the points of the
// plane. Write d(u) = d₀ + d₁u + d₂u² + d₃u³ and E for a point minus d₀.
// If d₃ ≠ 0, take
//
//	δ = d₂×d₃   σ = d₁×d₃   τ = d₁×d₂   π = σ² − τδ
//	a = E×d₃    b = E×d₂    e = E×d₁
//	m = δa + π  n = δb − σa
//	F = a³ − 2τa² + 3σab − δb² + πe.
//
// A point is on the curve, for some u, real or complex, if and only if
// F = 0, and where m ≠ 0 it is there at u = −n/m only.
//
// Proof for δ ≠ 0: a and b fix E. The curve has a = σu + δu² and
// b = τu − δu³, so n = −um on it. Multiplying out, with δe = σb − τa,
//
//	δ²F = am² − n(δn − σm).
//
// If m ≠ 0, set u = −n/m. Then δ²F/m² = a − u(σ + δu), so F = 0 says
// that a is right for this u, and then n = −um says that b is. If m = 0,
// F = 0 says n = 0. That is one point, the double point: a = −π/δ is
// σu + δu² for the roots of δ²u² + σδu + π, for which n = −um = 0, too.
// Its roots are real where the curve crosses itself, equal at a cusp, and
// complex when the point is no part of the real curve.
//
// Proof for δ = 0: now σ ≠ 0, or d would be straight, and d₂ = λd₃ for
// some λ. So b = λa, τ = λσ, m = σ² and n = −σa. The curve has a = σu,
// which is u = −n/m, and e = −τu² − σu³, which is F = 0.
//
// If d₃ = 0 (a raised quadratic), τ ≠ 0. The curve has a = E×d₂ = τu and
// e = −τu², so n = −a, m = τ and F = a² + τe.
type implicit struct {
	d              *intCubic
	de, si, ta, pi *big.Int
}

func newImplicit(d *intCubic) *implicit {
	d1, d2, d3 := d.a[1], d.a[2], d.a[3]
	q := &implicit{d: d, de: d2.cross(d3), si: d1.cross(d3), ta: d1.cross(d2)}
	q.pi = det2(q.si, q.si, q.ta, q.de)
	return q
}

// on returns F, n and m along the curve c, as polynomials in t.
func (q *implicit) on(c *intCubic) (f, n, m intPoly) {
	d := &q.d.a
	neg := func(x *big.Int) *big.Int { return new(big.Int).Neg(x) }
	e := c.along(d[0], d[1], intVec.cross)
	if d[3].zero() {
		a := c.along(d[0], d[2], intVec.cross)
		return a.mul(a).addMul(q.ta, e), a.scale(big.NewInt(-1)), intPoly{q.ta}
	}
	a, b := c.along(d[0], d[3], intVec.cross), c.along(d[0], d[2], intVec.cross)
	m = intPoly{q.pi}.trim().addMul(q.de, a)
	n = b.scale(q.de).addMul(neg(q.si), a)
	// F = a·(a² − 2τa + 3σb) − δb² + πe
	f = a.mul(a).addMul(neg(new(big.Int).Lsh(q.ta, 1)), a)
	f = f.addMul(new(big.Int).Mul(big.NewInt(3), q.si), b).mul(a)
	return f.addMul(neg(q.de), b.mul(b)).addMul(q.pi, e), n, m
}

// double returns the polynomial whose roots are d's parameters at its
// double point.
func (q *implicit) double() intPoly {
	return intPoly{q.pi, new(big.Int).Mul(q.si, q.de), new(big.Int).Mul(q.de, q.de)}
}

// meetCurved returns where c meets the curve d behind q. c may be
// straight.
func meetCurved(c *intCubic, q *implicit) (hits []CurveHit, overlap bool) {
	f, n, m := q.on(c)
	if len(f) == 0 {
		return meetSame(q, n, m)
	}
	f = f.squarefree()
	if q.de.Sign() != 0 {
		// Where c passes the double point, it meets d at each of the
		// double point's parameters.
		if g := n.gcd(m); g.deg() > 0 {
			us := q.double().squarefree().roots()
			for _, t := range g.squarefree().roots() {
				for _, u := range us {
					hits = append(hits, CurveHit{T: t.float(), U: u.float()})
				}
			}
			f = f.quo(f.gcd(g))
		}
	}
	// At all other roots of f, m ≠ 0 and u = −n/m.
	for _, t := range f.roots() {
		if u, ok := unitQuotient(t, n, m); ok {
			hits = append(hits, CurveHit{T: t.float(), U: u})
		}
	}
	return hits, false
}

// unitQuotient returns u = −n/m at t if that is in [0, 1]. m must not be
// zero at t.
func unitQuotient(t *polyRoot, n, m intPoly) (u float64, ok bool) {
	sm := t.sign(m)
	switch s := -t.sign(n) * sm; {
	case s < 0:
		return 0, false
	case s == 0:
		return 0, true
	}
	// 1 − u = (m + n)/m.
	switch s := t.sign(m.addMul(big.NewInt(1), n)) * sm; {
	case s < 0:
		return 0, false
	case s == 0:
		return 1, true
	}
	return t.quotient(n.scale(big.NewInt(-1)), m), true
}

// meetSame returns the hits of a curve c that lies on the same cubic as d
// all along: F is zero on it. Then d(u(t)) = c(t) with u(t) = −n/m, which
// is αt + β: u(t) is finite for every t because c(t) is, so it is a
// polynomial, and d is at least quadratic and c at most cubic, so its
// degree is 1.
func meetSame(q *implicit, n, m intPoly) (hits []CurveHit, overlap bool) {
	// n = −(αt + β)·m. From the two leading terms, with k = deg m:
	// α = −n[k+1]/m[k], β = −(n[k] + α·m[k−1])/m[k].
	k := m.deg()
	lead := new(big.Rat).SetInt(m[k])
	al := new(big.Rat).SetInt(n[k+1])
	al.Neg(al.Quo(al, lead))
	be := new(big.Rat).SetInt(n[k])
	if k > 0 {
		be.Add(be, new(big.Rat).Mul(al, new(big.Rat).SetInt(m[k-1])))
	}
	be.Neg(be.Quo(be, lead))

	// The part of 0 ≤ t ≤ 1 with 0 ≤ αt + β ≤ 1.
	zero, one := new(big.Rat), big.NewRat(1, 1)
	t0 := new(big.Rat).Quo(new(big.Rat).Neg(be), al)
	t1 := new(big.Rat).Quo(new(big.Rat).Sub(one, be), al)
	if al.Sign() < 0 {
		t0, t1 = t1, t0
	}
	if t0.Sign() < 0 {
		t0 = zero
	}
	if t1.Cmp(one) > 0 {
		t1 = one
	}
	add := func(t *big.Rat) {
		u := new(big.Rat).Mul(al, t)
		tf, _ := t.Float64()
		uf, _ := u.Add(u, be).Float64()
		hits = append(hits, CurveHit{T: tf, U: uf})
	}
	switch t0.Cmp(t1) {
	case -1:
		add(t0)
		add(t1)
		return hits, true
	case 0:
		add(t0)
	}
	if q.de.Sign() == 0 {
		return hits, false
	}
	// No shared piece, but one part can still cross the other at the
	// double point: c passes it at t and d at the other parameter there,
	// u = s − αt − β, where s = −σ/δ is the sum of the two.
	g := n.gcd(m).squarefree()
	den := new(big.Int).Mul(q.de, new(big.Int).Mul(al.Denom(), be.Denom()))
	num := func(r *big.Rat) *big.Int { // r·den
		x := new(big.Int).Mul(r.Num(), den)
		return x.Quo(x, r.Denom())
	}
	s := new(big.Rat).SetFrac(new(big.Int).Neg(q.si), q.de)
	s.Sub(s, be)
	un := intPoly{num(s), num(new(big.Rat).Neg(al))}
	// For a cusp both parameters are the same, and that pair is on the
	// line u = αt + β.
	cusp := un.addMul(big.NewInt(-1), intPoly{num(be), num(al)})
	neg := un.scale(big.NewInt(-1))
	for _, t := range g.roots() {
		if t.sign(cusp) == 0 {
			continue
		}
		if u, ok := unitQuotient(t, neg, intPoly{den}); ok {
			hits = append(hits, CurveHit{T: t.float(), U: u})
		}
	}
	return hits, false
}

// meetStraight returns where two straight curves meet, neither of them a
// single point.
func meetStraight(c, d *intCubic) (hits []CurveHit, overlap bool) {
	vc, _ := c.dir()
	vd, _ := d.dir()
	c0, d0 := c.a[0], d.a[0]
	pairs := func(ts, us []*polyRoot) {
		for _, t := range ts {
			for _, u := range us {
				hits = append(hits, CurveHit{T: t.float(), U: u.float()})
			}
		}
	}
	if vc.cross(vd).Sign() != 0 {
		// The lines cross in one point. Each curve is there when it is on
		// the other's line.
		pairs(c.along(d0, vd, intVec.cross).squarefree().roots(), d.along(c0, vc, intVec.cross).squarefree().roots())
		return hits, false
	}
	if len(c.along(d0, vd, intVec.cross)) != 0 {
		return nil, false // parallel lines
	}
	// One line: compare the curves' positions f and g along it.
	f, g := c.along(d0, vd, intVec.dot), d.along(d0, vd, intVec.dot)
	lo, hi := f.extremes()
	glo, ghi := g.extremes()
	if glo.cmp(lo) > 0 {
		lo = glo
	}
	if ghi.cmp(hi) < 0 {
		hi = ghi
	}
	s := lo.cmp(hi)
	if s <= 0 {
		pairs(f.where(lo), g.where(lo))
	}
	if s < 0 {
		pairs(f.where(hi), g.where(hi))
	}
	return hits, s < 0
}

// surd is the number p + s·√q, with q ≥ 0.
type surd struct {
	p, s *big.Rat
	q    *big.Int
}

func ratSurd(p *big.Rat) surd { return surd{p, new(big.Rat), new(big.Int)} }

// sign returns the sign of p + s·√q.
func (v surd) sign() int {
	a, b := v.p.Sign(), v.s.Sign()*v.q.Sign()
	switch {
	case a == b || b == 0:
		return a
	case a == 0:
		return b
	}
	// Opposite signs: the larger square wins.
	l, r := new(big.Rat).Mul(v.p, v.p), new(big.Rat).Mul(v.s, v.s)
	return a * l.Cmp(r.Mul(r, new(big.Rat).SetInt(v.q)))
}

// cmp compares two surds, also with different roots.
func (v surd) cmp(w surd) int {
	// x = v − w.p, compared with y = w.s·√w.q.
	x := surd{new(big.Rat).Sub(v.p, w.p), v.s, v.q}
	a, b := x.sign(), w.s.Sign()*w.q.Sign()
	if a != b || a == 0 {
		return cmp.Compare(a, b)
	}
	// Equal signs: compare the squares.
	q := new(big.Rat).SetInt(v.q)
	p := new(big.Rat).Mul(x.p, x.p)
	p.Add(p, q.Mul(q, new(big.Rat).Mul(x.s, x.s)))
	y := new(big.Rat).SetInt(w.q)
	p.Sub(p, y.Mul(y, new(big.Rat).Mul(w.s, w.s)))
	s := new(big.Rat).Mul(x.p, x.s)
	return a * surd{p, s.Add(s, s), v.q}.sign()
}

// extremes returns the smallest and largest value of f, of degree 1 to
// 3, on [0, 1].
func (f intPoly) extremes() (lo, hi surd) {
	at := func(t surd) surd {
		v := ratSurd(new(big.Rat))
		v.q = t.q
		q := new(big.Rat).SetInt(t.q)
		for i := len(f) - 1; i >= 0; i-- {
			// v·t + f[i]
			p := new(big.Rat).Mul(v.s, t.s)
			p.Add(p.Mul(p, q), new(big.Rat).Mul(v.p, t.p))
			s := new(big.Rat).Mul(v.p, t.s)
			v.s = s.Add(s, new(big.Rat).Mul(v.s, t.p))
			v.p = p.Add(p, new(big.Rat).SetInt(f[i]))
		}
		return v
	}
	zero, one := ratSurd(new(big.Rat)), ratSurd(big.NewRat(1, 1))
	ts := []surd{zero, one}
	d := f.deriv()
	switch d.deg() {
	case 1:
		ts = append(ts, ratSurd(new(big.Rat).SetFrac(new(big.Int).Neg(d[0]), d[1])))
	case 2:
		// (−d₁ ± √q)/2d₂ with q = d₁² − 4d₀d₂.
		two := new(big.Int).Lsh(d[2], 1)
		q := det2(d[1], d[1], two, new(big.Int).Lsh(d[0], 1))
		if q.Sign() > 0 {
			p := new(big.Rat).SetFrac(new(big.Int).Neg(d[1]), two)
			s := new(big.Rat).SetFrac(big.NewInt(1), two)
			ts = append(ts, surd{p, s, q}, surd{p, new(big.Rat).Neg(s), q})
		}
	}
	lo, hi = at(zero), at(zero)
	for _, t := range ts {
		if t.cmp(zero) < 0 || t.cmp(one) > 0 {
			continue
		}
		v := at(t)
		if v.cmp(lo) < 0 {
			lo = v
		}
		if v.cmp(hi) > 0 {
			hi = v
		}
	}
	return lo, hi
}

// where returns the roots of f = v in [0, 1].
func (f intPoly) where(v surd) []*polyRoot {
	// g = v.p's denominator times f − v.p.
	g := f.scale(v.p.Denom()).addMul(big.NewInt(-1), intPoly{v.p.Num()}.trim())
	side := v.s.Sign() * v.q.Sign()
	if side == 0 {
		return g.squarefree().roots()
	}
	// (f − p)² = s²q, on the side where f − p has the sign of s.
	k := new(big.Int).Mul(v.p.Denom(), v.s.Num())
	k.Mul(k, k).Mul(k, v.q)
	h := new(big.Int).Mul(v.s.Denom(), v.s.Denom())
	h2 := g.mul(g).scale(h).addMul(big.NewInt(-1), intPoly{k})
	var out []*polyRoot
	for _, r := range h2.squarefree().roots() {
		if r.sign(g) == side {
			out = append(out, r)
		}
	}
	return out
}

// nearOverlap looks for a piece that c and d share within tol, for
// rounded parts of one curve. It returns the parameters at its ends.
//
// Two cubics trace the same curve only if the parameter of one is a linear
// function of the other's, u = αt + β, and a shared piece runs from an end
// of c or d to another. So it pairs the ends that lie on the other curve,
// takes the line through each pair, improves α and β by least squares and
// checks the result.
func nearOverlap(c, d CubicBez, tol float64) (ends [2]CurveHit, ok bool) {
	// Scale by a power of two, so that squares neither overflow nor
	// underflow.
	m := 0.0
	for _, p := range [8]Point{c.P0, c.P1, c.P2, c.P3, d.P0, d.P1, d.P2, d.P3} {
		m = max(m, math.Abs(p.X), math.Abs(p.Y))
	}
	_, k := math.Frexp(m)
	sc := func(p Point) Point { return Point{math.Ldexp(p.X, -k), math.Ldexp(p.Y, -k)} }
	c = CubicBez{sc(c.P0), sc(c.P1), sc(c.P2), sc(c.P3)}
	d = CubicBez{sc(d.P0), sc(d.P1), sc(d.P2), sc(d.P3)}
	tol = math.Ldexp(tol, -k)

	var on [][2]float64 // parameters t, u of ends that lie on the other curve
	for _, e := range [2]float64{0, 1} {
		for _, u := range passes(d, c.Eval(e), tol) {
			on = append(on, [2]float64{e, u})
		}
		for _, t := range passes(c, d.Eval(e), tol) {
			on = append(on, [2]float64{t, e})
		}
	}
	for i, a := range on {
		for _, b := range on[:i] {
			if a[0] == b[0] || a[1] == b[1] {
				continue
			}
			al := (a[1] - b[1]) / (a[0] - b[0])
			if ends, ok = fitOverlap(c, d, tol, al, a[1]-al*a[0]); ok {
				return ends, true
			}
		}
	}
	return ends, false
}

// passes returns a parameter near each place where b passes p within tol.
// When there are too many to tell apart it returns some.
func passes(b CubicBez, p Point, tol float64) (ts []float64) {
	type piece struct {
		b      CubicBez
		t0, t1 float64
	}
	stack := []piece{{b, 0, 1}}
	last := -1.0 // where the piece before ended, if it was near p
	for steps := 0; len(stack) > 0 && steps < 1<<10; steps++ {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		box := BoundsOf(s.b.P0, s.b.P1, s.b.P2, s.b.P3)
		if !(cubicLowerBound(s.b, box, p) <= tol) {
			continue
		}
		if tm := s.t0 + (s.t1-s.t0)/2; s.t1-s.t0 > 0x1p-40 && !(max(box.Dx(), box.Dy()) <= tol) {
			l, r := s.b.Split(0.5)
			stack = append(stack, piece{r, tm, s.t1}, piece{l, s.t0, tm})
			continue
		}
		if s.t0 != last {
			ts = append(ts, s.t0)
		}
		last = s.t1
	}
	return ts
}

// fitOverlap improves u = αt + β so that d(u) follows c(t) as closely as
// possible, and reports whether the piece that both cover is long enough
// and within tol.
func fitOverlap(c, d CubicBez, tol, al, be float64) (ends [2]CurveHit, ok bool) {
	// span returns the part of c that d covers, with the parameters on d.
	span := func() (t0, t1, u0, u1 float64) {
		at := func(t float64) (float64, float64) {
			u := al*t + be
			if v := clamp01(u); v != u {
				return (v - be) / al, v
			}
			return t, u
		}
		t0, u0 = at(0)
		t1, u1 = at(1)
		return clamp01(t0), clamp01(t1), u0, u1
	}
	dd := d.Deriv()
	for range 6 {
		t0, t1, _, _ := span()
		if !(t1 > t0) {
			return ends, false
		}
		// Gauss–Newton in x = (t − tm)/h, from −1 to 1: the residuals are
		// d(u) − c(t) and their derivatives d'(u)·(x, 1).
		tm, h := t0+(t1-t0)/2, (t1-t0)/2
		var sxx, sx, s1, rx, r float64
		for k := range 9 {
			x := float64(k-4) / 4
			t := tm + x*h
			u := al*t + be
			g, e := dd.Eval(u), d.Eval(u).Sub(c.Eval(t))
			w, v := g.Dot(g), g.Dot(e)
			sxx, sx, s1 = sxx+w*x*x, sx+w*x, s1+w
			rx, r = rx+v*x, r+v
		}
		det := sxx*s1 - sx*sx
		dx, d1 := (rx*s1-r*sx)/det, (r*sxx-rx*sx)/det
		if !finite(dx) || !finite(d1) {
			break
		}
		al -= dx / h
		be -= d1 - dx*tm/h
	}
	t0, t1, u0, u1 := span()
	// An end of c and an end of d often belong together.
	snap := func(b CubicBez, t float64) float64 {
		if r := math.Round(t); math.Abs(t-r) < 1.0/16 && b.Eval(t).Dist(b.Eval(r)) <= tol {
			return r
		}
		return t
	}
	for _, e := range [2][4]float64{{snap(c, t0), snap(c, t1), snap(d, u0), snap(d, u1)}, {t0, t1, u0, u1}} {
		if e[0] == e[1] || e[2] == e[3] || !finite(e[0]+e[1]+e[2]+e[3]) {
			continue
		}
		// Two cubics are never further apart than their control points.
		p, q := c.Sub(e[0], e[1]), d.Sub(e[2], e[3])
		if max(p.P0.Dist(q.P0), p.P1.Dist(q.P1), p.P2.Dist(q.P2), p.P3.Dist(q.P3)) <= tol &&
			max(p.P0.Dist(p.Eval(0.5)), p.P0.Dist(p.P3)) > 4*tol {
			return [2]CurveHit{{T: e[0], U: e[2]}, {T: e[1], U: e[3]}}, true
		}
	}
	return ends, false
}
