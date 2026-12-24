package geom

import (
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"
)

// linear returns the polynomial with the root n/2^e.
func linear(n int64, e uint) intPoly {
	return intPoly{big.NewInt(-n), new(big.Int).Lsh(big.NewInt(1), e)}
}

// Products of known factors: each root in [0, 1] comes out once, in
// order, however often it is there and however close to the next.
func TestIntPolyRoots(t *testing.T) {
	rng := rand.New(rand.NewPCG(87, 3))
	for i := range 3000 {
		// Multiples of 2^-e: far apart, next to each other, or at 0 and 1.
		e := uint(rng.IntN(53))
		one := int64(1) << e
		want := map[int64]bool{}
		p := intPoly{big.NewInt(rng.Int64N(100) - 50)}.trim()
		if len(p) == 0 {
			p = intPoly{big.NewInt(1)}
		}
		k := rng.Int64N(one + 1)
		for range rng.IntN(5) {
			switch rng.IntN(5) {
			case 0:
				k = 0
			case 1:
				k = one
			case 2:
				k = rng.Int64N(one + 1)
			default:
				k += rng.Int64N(3) - 1
			}
			for range 1 + rng.IntN(2) {
				p = p.mul(linear(k, e))
			}
			want[k] = true
		}
		if rng.IntN(2) == 0 {
			// Two complex roots very near the last one.
			q := linear(k, e).mul(linear(k, e))
			q[0] = new(big.Int).Add(q[0], big.NewInt(1))
			p = p.mul(q)
		}
		last := -1.0
		n := 0
		for k := range want {
			if k >= 0 && k <= one {
				n++
			}
		}
		roots := p.squarefree().roots()
		for _, r := range roots {
			v := r.float()
			k := int64(math.Ldexp(v, int(e)))
			if v < last || !want[k] || math.Ldexp(float64(k), -int(e)) != v {
				t.Fatalf("case %d: root %v, want multiples of 2^-%d in %v", i, v, e, want)
			}
			last = v
			delete(want, k)
			if s := r.sign(linear(k, e)); s != 0 {
				t.Fatalf("case %d: sign %d at the root", i, s)
			}
			if a, b := r.sign(linear(4*k-1, e+2)), r.sign(linear(4*k+1, e+2)); a != 1 || b != -1 {
				t.Fatalf("case %d: signs %d and %d beside the root", i, a, b)
			}
		}
		if len(roots) != n {
			t.Fatalf("case %d: %d roots, want %d", i, len(roots), n)
		}
	}
}

// Roots 2^-600 apart and next to 0, 1/2 and 1, where the guesses in roots
// have to work.
func TestIntPolyCloseRoots(t *testing.T) {
	rng := rand.New(rand.NewPCG(87, 6))
	for i := range 500 {
		e := uint(60 + rng.IntN(540))
		one := new(big.Int).Lsh(big.NewInt(1), e)
		p := intPoly{big.NewInt(1)}
		var want []*big.Int
		for range 1 + rng.IntN(3) {
			// A group of up to 3 roots around at.
			at := new(big.Int)
			for range e/64 + 1 {
				at.Or(at.Lsh(at, 64), new(big.Int).SetUint64(rng.Uint64()))
			}
			at.Rem(at, one)
			switch rng.IntN(5) {
			case 0:
				at.SetInt64(0)
			case 1:
				at.Set(one)
			case 2:
				at.Rsh(one, 1)
			case 3:
				at.Rsh(at, uint(rng.IntN(int(e))))
			}
			for range 1 + rng.IntN(3) {
				k := new(big.Int).Add(at, big.NewInt(rng.Int64N(9)-4))
				if slices.ContainsFunc(want, func(w *big.Int) bool { return w.Cmp(k) == 0 }) {
					continue
				}
				want = append(want, k)
				p = p.mul(intPoly{new(big.Int).Neg(k), one})
			}
		}
		slices.SortFunc(want, (*big.Int).Cmp)
		want = slices.DeleteFunc(want, func(k *big.Int) bool { return k.Sign() < 0 || k.Cmp(one) > 0 })
		roots := p.roots()
		if len(roots) != len(want) {
			t.Fatalf("case %d: %d roots, want %d", i, len(roots), len(want))
		}
		for j, r := range roots {
			if r.sign(intPoly{new(big.Int).Neg(want[j]), one}) != 0 {
				t.Fatalf("case %d: root %d is not %v/2^%d", i, j, want[j], e)
			}
			if f := dyadic(want[j], e); math.Abs(r.float()-f) > 0x1p-53 {
				t.Fatalf("case %d: root %d is %v, want %v", i, j, r.float(), f)
			}
		}
	}
}

// Irrational roots: signs and quotients there, against 300-bit floats.
func TestIntPolyIrrational(t *testing.T) {
	// x² = 1/2
	r := intPoly{big.NewInt(-1), new(big.Int), big.NewInt(2)}.roots()
	if len(r) != 1 || r[0].float() != math.Sqrt(0.5) {
		t.Fatalf("roots of 2x² − 1: %v", r)
	}
	// 2x³ − x is zero there; so is its product with others.
	z := intPoly{new(big.Int), big.NewInt(-1), new(big.Int), big.NewInt(2)}
	if s := r[0].sign(z); s != 0 {
		t.Errorf("sign %d of 2x³ − x", s)
	}
	if s := r[0].sign(z.mul(intPoly{big.NewInt(7), big.NewInt(-3)})); s != 0 {
		t.Errorf("sign %d of a multiple", s)
	}
	// x − k/2^400 with k = floor and ceiling of 2^400·√½.
	k := new(big.Int).Sqrt(new(big.Int).Lsh(big.NewInt(1), 799))
	for i, want := range []int{1, -1} {
		p := intPoly{new(big.Int).Neg(new(big.Int).Add(k, big.NewInt(int64(i)))), new(big.Int).Lsh(big.NewInt(1), 400)}
		if s := r[0].sign(p); s != want {
			t.Errorf("sign %d of x minus a bound %d", s, i)
		}
	}
	// The last p times 3x² − 1, a factor that r's polynomial has, too, but
	// with its root elsewhere: p is nearly zero at r and not zero.
	three := intPoly{big.NewInt(-1), new(big.Int), big.NewInt(3)}
	r = r[0].p.mul(three).roots()
	if len(r) != 2 || r[1].float() != math.Sqrt(0.5) {
		t.Fatalf("roots of (2x² − 1)(3x² − 1): %v", r)
	}
	r = r[1:]
	if s := r[0].sign(three.mul(intPoly{new(big.Int).Neg(k), new(big.Int).Lsh(big.NewInt(1), 400)})); s != 1 {
		t.Errorf("sign %d of 3x² − 1 times x minus a bound", s)
	}
	// x³/(x + 1)
	q := r[0].quotient(intPoly{new(big.Int), new(big.Int), new(big.Int), big.NewInt(1)}, intPoly{big.NewInt(1), big.NewInt(1)})
	if want := math.Pow(0.5, 1.5) / (1 + math.Sqrt(0.5)); math.Abs(q-want) > 1e-16 {
		t.Errorf("quotient %v, want %v", q, want)
	}
}

func TestIntPolyGCD(t *testing.T) {
	rng := rand.New(rand.NewPCG(87, 4))
	random := func(deg int) intPoly {
		p := make(intPoly, deg+1)
		for i := range p {
			p[i] = big.NewInt(rng.Int64N(2000) - 1000)
		}
		p[deg] = big.NewInt(1 + rng.Int64N(100))
		return p
	}
	for range 1000 {
		g, a, b := random(rng.IntN(4)), random(rng.IntN(4)), random(rng.IntN(4))
		// A leading coefficient that polyPrime divides hides factors from
		// the test modulo polyPrime, which must then not say "coprime".
		if rng.IntN(4) == 0 {
			g[g.deg()] = big.NewInt(polyPrime)
		}
		p, q := a.mul(g), b.mul(g)
		h := p.gcd(q)
		if _, r := h.quoRem(g); h.deg() < g.deg() || len(r) != 0 {
			t.Fatalf("gcd(%v, %v) = %v, not a multiple of %v", p, q, h, g)
		}
		if _, r := p.quoRem(h); len(r) != 0 {
			t.Fatalf("%v does not divide %v", h, p)
		}
		if _, r := q.quoRem(h); len(r) != 0 {
			t.Fatalf("%v does not divide %v", h, q)
		}
		if coprimeMod(p, q) && h.deg() > 0 {
			t.Fatalf("%v and %v are not coprime", p, q)
		}
		if n := p.quo(h).mul(h); n.deg() != p.deg() {
			t.Fatalf("quotient of %v by %v", p, h)
		}
	}
	if g := intPoly(nil).gcd(nil); len(g) != 0 {
		t.Errorf("gcd(0, 0) = %v", g)
	}
	if !big.NewInt(polyPrime).ProbablyPrime(0) {
		t.Error("polyPrime is not prime")
	}
}
