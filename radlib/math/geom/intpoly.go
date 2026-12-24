package geom

import (
	"math"
	"math/big"
	"math/bits"
)

// Polynomials with whole-number coefficients and their exact real roots
// in [0, 1], for [CubicBez.IntersectCubic]. Nothing here rounds until a
// root is turned into a float64.

// intPoly holds the coefficients of a polynomial, constant term first.
// The last one is not zero; the zero polynomial is empty. The numbers in
// it are never changed after it is built, so polynomials can share them.
type intPoly []*big.Int

func (p intPoly) trim() intPoly {
	for len(p) > 0 && p[len(p)-1].Sign() == 0 {
		p = p[:len(p)-1]
	}
	return p
}

// deg returns the degree, -1 for the zero polynomial.
func (p intPoly) deg() int { return len(p) - 1 }

// addMul returns p + k·q.
func (p intPoly) addMul(k *big.Int, q intPoly) intPoly {
	r := make(intPoly, max(len(p), len(q)))
	for i := range r {
		r[i] = new(big.Int)
		if i < len(q) {
			r[i].Mul(k, q[i])
		}
		if i < len(p) {
			r[i].Add(r[i], p[i])
		}
	}
	return r.trim()
}

func (p intPoly) scale(k *big.Int) intPoly { return intPoly(nil).addMul(k, p) }

func (p intPoly) mul(q intPoly) intPoly {
	if len(p) == 0 || len(q) == 0 {
		return nil
	}
	r := make(intPoly, len(p)+len(q)-1)
	for i := range r {
		r[i] = new(big.Int)
	}
	var t big.Int
	for i, a := range p {
		for j, b := range q {
			r[i+j].Add(r[i+j], t.Mul(a, b))
		}
	}
	return r
}

func (p intPoly) deriv() intPoly {
	if len(p) < 2 {
		return nil
	}
	r := make(intPoly, len(p)-1)
	for i := range r {
		r[i] = new(big.Int).Mul(p[i+1], big.NewInt(int64(i+1)))
	}
	return r
}

// primitive returns p divided by the greatest common divisor of its
// coefficients.
func (p intPoly) primitive() intPoly {
	if len(p) == 0 {
		return p
	}
	// Powers of two are cheap to find and common: take them out first.
	z := uint(math.MaxInt)
	for _, a := range p {
		if a.Sign() != 0 {
			z = min(z, a.TrailingZeroBits())
		}
	}
	r := make(intPoly, len(p))
	g := new(big.Int)
	for i, a := range p {
		r[i] = new(big.Int).Rsh(a, z)
		if g.BitLen() != 1 {
			g.GCD(nil, nil, g, new(big.Int).Abs(r[i]))
		}
	}
	if g.BitLen() == 1 {
		return r
	}
	for _, a := range r {
		a.Quo(a, g)
	}
	return r
}

// quoRem returns q and r with s·p = q·b + r for some positive whole
// number s, and deg r < deg b. b must not be zero.
func (p intPoly) quoRem(b intPoly) (q, r intPoly) {
	lead := b[len(b)-1]
	abs := new(big.Int).Abs(lead)
	r = p
	if len(p) >= len(b) {
		q = make(intPoly, len(p)-len(b)+1)
		for i := range q {
			q[i] = new(big.Int)
		}
	}
	for len(r) >= len(b) {
		k := len(r) - len(b)
		f := new(big.Int).Set(r[len(r)-1])
		if lead.Sign() < 0 {
			f.Neg(f)
		}
		// r = |lead|·r − f·x^k·b, whose leading term cancels.
		n := make(intPoly, len(r)-1)
		for i := range n {
			n[i] = new(big.Int).Mul(abs, r[i])
			if i >= k {
				n[i].Sub(n[i], new(big.Int).Mul(f, b[i-k]))
			}
		}
		for _, a := range q {
			a.Mul(a, abs)
		}
		q[k].Add(q[k], f)
		r = n.trim()
	}
	return q.trim(), r
}

// gcd returns the primitive greatest common divisor of p and q (up to
// its sign). It has degree 0 when they have no common root, real or
// complex, and is zero when both are.
func (p intPoly) gcd(q intPoly) intPoly {
	if coprimeMod(p, q) {
		return intPoly{big.NewInt(1)}
	}
	p, q = p.primitive(), q.primitive()
	for len(q) > 0 {
		_, r := p.quoRem(q)
		p, q = q, r.primitive()
	}
	return p
}

// quo returns p / b, primitive, for a b that divides p.
func (p intPoly) quo(b intPoly) intPoly {
	if b.deg() <= 0 {
		return p
	}
	q, _ := p.quoRem(b)
	return q.primitive()
}

// squarefree returns a polynomial with the roots of p, each once.
func (p intPoly) squarefree() intPoly { return p.quo(p.gcd(p.deriv())) }

// polyPrime is a prime.
const polyPrime = 1<<61 - 1

// coprimeMod reports whether p and q provably have no common factor, by
// Euclid's algorithm modulo polyPrime. A common factor over the whole
// numbers stays one modulo the prime, of the same degree unless the
// prime divides its leading coefficient, and then it divides p's too. So
// true is certain; false is not.
func coprimeMod(p, q intPoly) bool {
	if len(p) == 0 || len(q) == 0 {
		return false
	}
	reduce := func(p intPoly) []uint64 {
		m, t := big.NewInt(polyPrime), new(big.Int)
		r := make([]uint64, len(p))
		for i, a := range p {
			r[i] = t.Mod(a, m).Uint64()
		}
		return r
	}
	mul := func(a, b uint64) uint64 {
		hi, lo := bits.Mul64(a, b)
		_, r := bits.Div64(hi, lo, polyPrime)
		return r
	}
	a, b := reduce(p), reduce(q)
	if a[len(a)-1] == 0 {
		return false
	}
	for {
		for len(b) > 0 && b[len(b)-1] == 0 {
			b = b[:len(b)-1]
		}
		switch len(b) {
		case 0:
			return len(a) == 1
		case 1:
			return true
		}
		// a = a mod b, up to a factor: no inverses needed.
		lead := b[len(b)-1]
		for len(a) >= len(b) {
			f, k := a[len(a)-1], len(a)-len(b)
			for i := range a[:len(a)-1] {
				a[i] = mul(a[i], lead)
				if i >= k {
					a[i] = (a[i] + polyPrime - mul(f, b[i-k])) % polyPrime
				}
			}
			a = a[:len(a)-1]
			for len(a) > 0 && a[len(a)-1] == 0 {
				a = a[:len(a)-1]
			}
		}
		a, b = b, a
	}
}

// at returns 2^(e·deg p) · p(k/2^e).
func (p intPoly) at(k *big.Int, e uint) *big.Int {
	v := new(big.Int)
	var t big.Int
	for i := len(p) - 1; i >= 0; i-- {
		v.Mul(v, k)
		v.Add(v, t.Lsh(p[i], e*uint(len(p)-1-i)))
	}
	return v
}

// bernstein returns the Bernstein coefficients of p, as a polynomial of
// degree n ≥ deg p, on the interval from k/2^e to (k+1)/2^e, all times
// one positive number that depends only on n and e.
func (p intPoly) bernstein(n int, k *big.Int, e uint) []*big.Int {
	// a are the coefficients of 2^(e·n) · p((k+x)/2^e): scale, then
	// shift by k.
	a := make([]*big.Int, n+1)
	for i := range a {
		a[i] = new(big.Int)
		if i < len(p) {
			a[i].Lsh(p[i], e*uint(n-i))
		}
	}
	var t big.Int
	if k.Sign() != 0 {
		for i := range n {
			for j := n - 1; j >= i; j-- {
				a[j].Add(a[j], t.Mul(k, a[j+1]))
			}
		}
	}
	// The i-th coefficient is the sum over j of a_j·C(i,j)/C(n,j). l is
	// a common multiple of the C(n, j).
	l := new(big.Int).MulRange(1, int64(n))
	b := make([]*big.Int, n+1)
	for i := range b {
		b[i] = new(big.Int)
	}
	for j := range a {
		a[j].Mul(a[j], t.Quo(l, t.Binomial(int64(n), int64(j))))
		for i := j; i <= n; i++ {
			b[i].Add(b[i], new(big.Int).Mul(a[j], big.NewInt(binomial(i, j))))
		}
	}
	return b
}

// binomial returns i over j, for small i.
func binomial(i, j int) int64 {
	r := int64(1)
	for k := range j {
		r = r * int64(i-k) / int64(k+1)
	}
	return r
}

// variations returns how often the sign changes along b, zeros left out,
// and the sign of the first number that is not zero. By Descartes' rule
// a polynomial with the Bernstein coefficients b has that many roots
// inside its interval (without the ends) or fewer by an even number.
func variations(b []*big.Int) (n, first int) {
	last := 0
	for _, a := range b {
		s := a.Sign()
		if s == 0 {
			continue
		}
		if first == 0 {
			first = s
		} else if s != last {
			n++
		}
		last = s
	}
	return n, first
}

// polyRoot is one real root of p, a squarefree polynomial. It is k/2^e
// when exact is set. If not, it is the only root of p between k/2^e and
// (k+1)/2^e, ends not included, and below has p's sign between k/2^e and
// the root.
type polyRoot struct {
	p     intPoly
	k     *big.Int
	e     uint
	exact bool
	below int
	step  uint // bits that refine tries to gain next
}

// roots returns the roots of p in [0, 1] in rising order. p must be
// squarefree. It halves the interval until Descartes' rule leaves no
// doubt about each part, which happens for every squarefree polynomial
// (Vincent's theorem).
//
// Roots that are very close together, or close to an end, would take one
// halving for each bit. So when a half keeps all the sign changes, it
// guesses where the roots are and tries two much smaller intervals side by
// side there. Cutting an interval into parts never adds sign changes, and
// a root at a cut takes one away. So if the two have them all, the rest
// has no roots.
func (p intPoly) roots() []*polyRoot {
	n := p.deg()
	if n < 1 {
		return nil
	}
	var out []*polyRoot
	exact := func(k *big.Int, e uint) {
		out = append(out, &polyRoot{p: p, k: k, e: e, exact: true})
	}
	type part struct {
		b    []*big.Int // nil: only the known root at k/2^e
		k    *big.Int
		e    uint
		zoom uint // bits to try to gain at once
	}
	b := p.bernstein(n, new(big.Int), 0)
	if b[0].Sign() == 0 {
		exact(new(big.Int), 0)
	}
	end := b[n].Sign() == 0
	stack := []part{{b: b, k: new(big.Int)}}
	// push puts two parts that meet at mid/2^e on the stack if they have
	// all v sign changes, or if must is set.
	push := func(left, right []*big.Int, mid *big.Int, e, zoom uint, v int, must bool) bool {
		l, _ := variations(left)
		r, _ := variations(right)
		root := left[n].Sign() == 0
		if all := l+r == v || root && l+r+1 == v; !all && !must {
			return false
		}
		if l != v && r != v {
			zoom = 0 // the roots are not all close together
		}
		if r > 0 {
			stack = append(stack, part{b: right, k: mid, e: e, zoom: zoom})
		}
		if root {
			stack = append(stack, part{k: mid, e: e})
		}
		if l > 0 {
			stack = append(stack, part{b: left, k: new(big.Int).Sub(mid, big.NewInt(1)), e: e, zoom: zoom})
		}
		return true
	}
next:
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if s.b == nil {
			exact(s.k, s.e)
			continue
		}
		v, first := variations(s.b)
		if v == 0 {
			continue
		}
		if v == 1 {
			out = append(out, &polyRoot{p: p, k: s.k, e: s.e, below: first, step: 1})
			continue
		}
		if z := s.zoom; z > 1 {
			for _, mid := range guess(s.b, v, z) {
				mid.Add(mid, new(big.Int).Lsh(s.k, z))
				left := p.bernstein(n, new(big.Int).Sub(mid, big.NewInt(1)), s.e+z)
				right := p.bernstein(n, mid, s.e+z)
				if push(left, right, mid, s.e+z, 2*z, v, false) {
					continue next
				}
			}
		}
		left, right := halve(s.b)
		mid := new(big.Int).Lsh(s.k, 1)
		push(left, right, mid.Add(mid, big.NewInt(1)), s.e+1, max(4, s.zoom/2), v, true)
	}
	if end {
		exact(big.NewInt(1), 0)
	}
	return out
}

// guess returns the points j/2^z, inside the interval, next to which the
// polynomial with the Bernstein coefficients b could have v roots close
// together: a Newton step for a root of order v from each end.
func guess(b []*big.Int, v int, z uint) []*big.Int {
	n := len(b) - 1
	one := big.NewInt(1)
	parts := new(big.Int).Lsh(one, z)
	var js []*big.Int
	for i, c := range [2][2]*big.Int{{b[0], b[1]}, {b[n], b[n-1]}} {
		// The step is v·c₀ / (n·(c₀ − c₁)) of the interval.
		den := new(big.Int).Sub(c[0], c[1])
		if den.Sign() == 0 {
			continue
		}
		den.Mul(den, big.NewInt(int64(n)))
		j := new(big.Int).Mul(c[0], big.NewInt(int64(v)))
		j.Div(j.Lsh(j, z+1), den) // in halves, to round to the nearest
		j.Rsh(j.Add(j, one), 1)
		if i == 1 {
			j.Sub(parts, j)
		}
		if j.Sign() < 0 || j.Cmp(parts) > 0 {
			continue
		}
		if j.Sign() == 0 {
			j.Add(j, one)
		} else if j.Cmp(parts) == 0 {
			j.Sub(j, one)
		}
		if len(js) == 0 || js[0].Cmp(j) != 0 {
			js = append(js, j)
		}
	}
	return js
}

// halve returns the Bernstein coefficients on the two halves of b's
// interval (de Casteljau's algorithm), all times one power of two.
func halve(b []*big.Int) (left, right []*big.Int) {
	n := len(b) - 1
	left, right = make([]*big.Int, n+1), make([]*big.Int, n+1)
	row := make([]*big.Int, n+1)
	for i, a := range b {
		row[i] = new(big.Int).Set(a)
	}
	zeros := uint(math.MaxInt)
	for r := range n + 1 {
		// row holds 2^r times the points of round r.
		left[r] = new(big.Int).Lsh(row[0], uint(n-r))
		right[n-r] = new(big.Int).Lsh(row[n-r], uint(n-r))
		for _, a := range [2]*big.Int{left[r], right[n-r]} {
			if a.Sign() != 0 {
				zeros = min(zeros, a.TrailingZeroBits())
			}
		}
		for i := range n - r {
			row[i].Add(row[i], row[i+1])
		}
	}
	for i := range left {
		left[i].Rsh(left[i], zeros)
		right[i].Rsh(right[i], zeros)
	}
	return left, right
}

// refine narrows r down to an interval of at most 2^-bits. It guesses
// where the root is from a straight line between the values at the ends,
// checks the guess by signs, and tries to gain twice as many bits after
// each good guess (Abbott's quadratic interval refinement). The signs
// alone decide, so a bad guess costs time only; a halving always works.
func (r *polyRoot) refine(bits uint) {
	one := big.NewInt(1)
	for !r.exact && r.e < bits {
		s := max(1, min(r.step, bits-r.e))
		e := r.e + s
		lo := new(big.Int).Lsh(r.k, s)
		if s == 1 {
			mid := lo.Add(lo, one)
			switch r.p.at(mid, e).Sign() {
			case 0:
				r.exact = true
			case r.below:
			default:
				mid.Sub(mid, one)
			}
			r.k, r.e, r.step = mid, e, 2
			continue
		}
		n := new(big.Int).Lsh(one, s) // parts of the interval
		fl := r.p.at(r.k, r.e)
		fh := r.p.at(new(big.Int).Add(r.k, one), r.e)
		fl.Abs(fl)
		fh.Abs(fh)
		j := new(big.Int).Add(fl, fh)
		if j.Sign() != 0 {
			j.Quo(fl.Lsh(fl, s), j) // the part the root should be in
		}
		if j.Cmp(n) == 0 {
			j.Sub(j, one)
		}
		// side returns p's sign at the i-th point, as below or not.
		side := func(i *big.Int) int {
			if i.Sign() == 0 {
				return r.below
			}
			if i.Cmp(n) == 0 {
				return -r.below
			}
			return r.p.at(new(big.Int).Add(lo, i), e).Sign()
		}
		found := false
		at := side(j)
		// Try the part right of j, or left of it, by j's side.
		other := new(big.Int).Set(j)
		if at == r.below {
			other.Add(other, one)
			found = side(other) == -r.below
		} else if at != 0 {
			other.Sub(other, one)
			found = side(other) == r.below
			j = other
		}
		switch {
		case at == 0:
			r.exact = true
			r.k, r.e = lo.Add(lo, j), e
		case found:
			r.k, r.e, r.step = lo.Add(lo, j), e, 2*s
		default:
			r.step = s / 2
		}
	}
}

// sign returns the exact sign of g at r.
func (r *polyRoot) sign(g intPoly) int {
	if len(g) == 0 {
		return 0
	}
	checked := false
	for bits := max(r.e, 32); ; bits *= 2 {
		r.refine(bits)
		if r.exact {
			return g.at(r.k, r.e).Sign()
		}
		// When all Bernstein coefficients have one sign, so has g.
		b := g.bernstein(g.deg(), r.k, r.e)
		if v, first := variations(b); v == 0 && b[0].Sign() != 0 && b[g.deg()].Sign() != 0 {
			return first
		}
		if checked || bits < 128 {
			continue
		}
		// g is zero at r or nearly so. It is zero when the common divisor
		// with p has a root here: it has at most one, since p does, and
		// then its sign changes an odd number of times. If not, some
		// interval is small enough to tell.
		checked = true
		if h := g.gcd(r.p); h.deg() > 0 {
			if v, _ := variations(h.bernstein(h.deg(), r.k, r.e)); v%2 == 1 {
				return 0
			}
		}
	}
}

// float returns the root within 2^-53 (a root at 0 or 1 exactly).
func (r *polyRoot) float() float64 {
	r.refine(64)
	k, e := r.k, r.e
	if !r.exact {
		k, e = new(big.Int).Lsh(k, 1), e+1
		k.Add(k, big.NewInt(1))
	}
	return dyadic(k, e)
}

// dyadic returns the float64 nearest to k/2^e.
func dyadic(k *big.Int, e uint) float64 {
	f := new(big.Float).SetInt(k)
	v, _ := f.SetMantExp(f, -int(e)).Float64()
	return v
}

// quotient returns num/den at r within 2^-53. The quotient must be in
// [0, 1] and den not zero there.
func (r *polyRoot) quotient(num, den intPoly) float64 {
	const frac = 80
	n := max(num.deg(), den.deg())
	for bits := max(r.e, 64); ; bits *= 2 {
		r.refine(bits)
		var nb, db []*big.Int // coefficients that bound num and den
		if r.exact {
			// The first Bernstein coefficient is the value at k/2^e.
			nb, db = num.bernstein(n, r.k, r.e)[:1], den.bernstein(n, r.k, r.e)[:1]
		} else {
			nb, db = num.bernstein(n, r.k, r.e), den.bernstein(n, r.k, r.e)
		}
		if db[0].Sign() < 0 {
			for i := range nb {
				nb[i].Neg(nb[i])
				db[i].Neg(db[i])
			}
		}
		n0, n1 := bigRange(nb)
		d0, d1 := bigRange(db)
		if d0.Sign() <= 0 {
			continue
		}
		// Bounds of the quotient in units of 2^-frac.
		one := new(big.Int).Lsh(big.NewInt(1), frac)
		lo, hi := new(big.Int), new(big.Int).Set(one)
		if n0.Sign() > 0 {
			lo.Div(new(big.Int).Lsh(n0, frac), d1)
		}
		if n1.Sign() <= 0 {
			hi.SetInt64(0)
		} else if h := new(big.Int).Div(new(big.Int).Lsh(n1, frac), d0); h.Cmp(one) < 0 {
			hi = h.Add(h, big.NewInt(1))
		}
		if w := new(big.Int).Sub(hi, lo); w.BitLen() <= frac-60 {
			return min(1, dyadic(lo.Add(lo, hi), frac+1))
		}
	}
}

func bigRange(b []*big.Int) (lo, hi *big.Int) {
	lo, hi = b[0], b[0]
	for _, a := range b[1:] {
		if a.Cmp(lo) < 0 {
			lo = a
		}
		if a.Cmp(hi) > 0 {
			hi = a
		}
	}
	return lo, hi
}
