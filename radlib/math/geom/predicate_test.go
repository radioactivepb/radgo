package geom

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

// geomRat returns x as an exact rational.
func geomRat(x float64) *big.Rat { return new(big.Rat).SetFloat64(x) }

// geomOrientRat is the exact sign of Orient2D, computed with big.Rat
// (independent of the big.Float code in predicate.go).
func geomOrientRat(a, b, c Point) int {
	acx := new(big.Rat).Sub(geomRat(a.X), geomRat(c.X))
	acy := new(big.Rat).Sub(geomRat(a.Y), geomRat(c.Y))
	bcx := new(big.Rat).Sub(geomRat(b.X), geomRat(c.X))
	bcy := new(big.Rat).Sub(geomRat(b.Y), geomRat(c.Y))
	l := new(big.Rat).Mul(acx, bcy)
	return l.Sub(l, new(big.Rat).Mul(acy, bcx)).Sign()
}

func geomInCircleRat(a, b, c, d Point) int {
	sub := func(x, y float64) *big.Rat { return new(big.Rat).Sub(geomRat(x), geomRat(y)) }
	adx, ady := sub(a.X, d.X), sub(a.Y, d.Y)
	bdx, bdy := sub(b.X, d.X), sub(b.Y, d.Y)
	cdx, cdy := sub(c.X, d.X), sub(c.Y, d.Y)
	mul := func(x, y *big.Rat) *big.Rat { return new(big.Rat).Mul(x, y) }
	lift := func(x, y *big.Rat) *big.Rat { s := mul(x, x); return s.Add(s, mul(y, y)) }
	cross := func(x1, y1, x2, y2 *big.Rat) *big.Rat { s := mul(x1, y2); return s.Sub(s, mul(y1, x2)) }
	det := mul(lift(adx, ady), cross(bdx, bdy, cdx, cdy))
	det.Add(det, mul(lift(bdx, bdy), cross(cdx, cdy, adx, ady)))
	det.Add(det, mul(lift(cdx, cdy), cross(adx, ady, bdx, bdy)))
	return det.Sign()
}

// geomN scales a random test's iteration count down under -short.
func geomN(n int) int {
	if testing.Short() {
		return n / 10
	}
	return n
}

func geomSign(x float64) int {
	switch {
	case x > 0:
		return 1
	case x < 0:
		return -1
	}
	return 0
}

// geomHardPoints returns triples that are collinear or nearly so, at
// scales from subnormal to near overflow.
func geomHardTriples(r *rand.Rand, n int) [][3]Point {
	var out [][3]Point
	scales := []float64{1, 1e-300, 1e300, 0x1p-1070, 1e-5, 1e10, 1e154}
	for range n {
		s := scales[r.IntN(len(scales))]
		a := Point{(r.Float64() - 0.5) * s, (r.Float64() - 0.5) * s}
		b := Point{(r.Float64() - 0.5) * s, (r.Float64() - 0.5) * s}
		t := r.Float64()*3 - 1
		c := a.Lerp(b, t) // rounded: nearly collinear
		switch r.IntN(4) {
		case 0:
			c.X = math.Nextafter(c.X, math.Inf(1))
		case 1:
			// Exactly collinear on an axis-parallel line.
			c = Point{a.X, b.Y}
			b.X = a.X
		case 2:
			// Points on y = x, exactly collinear.
			a.Y, b.Y, c.Y = a.X, b.X, c.X
		}
		out = append(out, [3]Point{a, b, c})
	}
	return out
}

func TestOrient2DExact(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, tr := range geomHardTriples(r, geomN(20000)) {
		a, b, c := tr[0], tr[1], tr[2]
		got, want := geomSign(Orient2D(a, b, c)), geomOrientRat(a, b, c)
		if got != want {
			t.Fatalf("Orient2D(%v, %v, %v) sign %d, exact %d", a, b, c, got, want)
		}
		// Permutations flip or keep the sign.
		if geomSign(Orient2D(b, a, c)) != -want || geomSign(Orient2D(b, c, a)) != want {
			t.Fatalf("permutation sign wrong for %v %v %v", a, b, c)
		}
	}
}

func TestOrient2DExtremes(t *testing.T) {
	big := math.MaxFloat64
	tiny := math.SmallestNonzeroFloat64
	cases := [][3]Point{
		{{-big, -big}, {big, big}, {0, 0}},
		{{-big, -big}, {big, big}, {0, tiny}},
		{{-big, -big}, {big, big}, {tiny, 0}},
		{{0, 0}, {tiny, tiny}, {2 * tiny, 2 * tiny}},
		{{0, 0}, {tiny, tiny}, {2 * tiny, 3 * tiny}},
		{{big, 0}, {-big, 0}, {0, tiny}},
		{{0.5, 0.5}, {12, 12}, {24, 24}},
		{{0.5 + 0x1p-52, 0.5}, {12, 12}, {24, 24}},
	}
	for _, c := range cases {
		got, want := geomSign(Orient2D(c[0], c[1], c[2])), geomOrientRat(c[0], c[1], c[2])
		if got != want {
			t.Errorf("Orient2D%v sign %d, exact %d", c, got, want)
		}
	}
	if v := Orient2D(Point{math.NaN(), 0}, Point{}, Point{1, 1}); !math.IsNaN(v) {
		t.Errorf("NaN input gave %v", v)
	}
	if o := Orient(Point{math.Inf(1), 0}, Point{}, Point{1, 1}); o != Collinear {
		t.Errorf("Inf input gave %v", o)
	}
}

func TestInCircleExact(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for i := range geomN(20000) {
		s := []float64{1, 1e-200, 1e100, 1e-3}[i%4]
		// Four points nearly on a circle.
		c := Point{(r.Float64() - 0.5) * s, (r.Float64() - 0.5) * s}
		rad := (r.Float64() + 0.1) * s
		var p [4]Point
		for k := range p {
			th := r.Float64() * 2 * math.Pi
			p[k] = Point{c.X + rad*math.Cos(th), c.Y + rad*math.Sin(th)}
		}
		if i%7 == 0 {
			// Exactly cocircular: the four corners of an axis-aligned box.
			p = [4]Point{{0, 0}, {s, 0}, {s, s}, {0, s}}
		}
		got, want := geomSign(InCircle(p[0], p[1], p[2], p[3])), geomInCircleRat(p[0], p[1], p[2], p[3])
		if got != want {
			t.Fatalf("InCircle%v sign %d, exact %d", p, got, want)
		}
	}
	// Orientation convention: d inside the CCW circle is positive.
	a, b, c := Point{1, 0}, Point{0, 1}, Point{-1, 0}
	if InCircle(a, b, c, Point{}) <= 0 || InCircle(a, b, c, Point{5, 5}) >= 0 || InCircle(a, b, c, Point{0, -1}) != 0 {
		t.Error("InCircle sign convention")
	}
	if InCircle(c, b, a, Point{}) >= 0 {
		t.Error("InCircle with clockwise triangle should flip sign")
	}
}

// TestInCircleExtremes mixes coordinates near 1e300 with ones near
// 1e-300 and subnormals, so the determinant's sign rests on bits about
// 2000 places below its largest terms: a big.Float precision much under
// the exact bound (2200 bits, say) gets these wrong.
func TestInCircleExtremes(t *testing.T) {
	up := math.Nextafter(1e300, 2e300)
	for _, p := range [][4]Point{
		{{-1e-300, -5e-324}, {1e-300, 1}, {-1e-300, 5e-324}, {up, -1}},
		{{-5e-324, 1}, {-1e300, 5e-324}, {-1e300, 3e-310}, {-1e-300, 1e-300}},
		{{-1e-300, -1e300}, {1, 1e-300}, {1e-300, -1e300}, {5e-324, -5e-324}},
		{{3e-310, 3e-310}, {up, 1}, {3e-310, 1e-300}, {up, 3e-310}},
		{{1, 1e-300}, {0, -5e-324}, {3e-310, -5e-324}, {-1e300, up}},
	} {
		got, want := geomSign(InCircle(p[0], p[1], p[2], p[3])), geomInCircleRat(p[0], p[1], p[2], p[3])
		if got != want || want == 0 {
			t.Errorf("InCircle%v sign %d, exact %d", p, got, want)
		}
	}
}

func TestOrientationString(t *testing.T) {
	if Clockwise.String() != "clockwise" || Collinear.String() != "collinear" || CounterClockwise.String() != "counter-clockwise" {
		t.Error("Orientation.String")
	}
}

func FuzzOrient2D(f *testing.F) {
	f.Add(0.0, 0.0, 1.0, 1.0, 2.0, 2.0)
	f.Add(0.5, 0.5, 12.0, 12.0, 24.0, 24.0)
	f.Add(1e300, -1e300, -1e300, 1e300, 5e-324, 0.0)
	f.Fuzz(func(t *testing.T, ax, ay, bx, by, cx, cy float64) {
		a, b, c := Point{ax, ay}, Point{bx, by}, Point{cx, cy}
		if !a.IsFinite() || !b.IsFinite() || !c.IsFinite() {
			if !math.IsNaN(Orient2D(a, b, c)) {
				t.Fatal("non-finite input must give NaN")
			}
			return
		}
		if got, want := geomSign(Orient2D(a, b, c)), geomOrientRat(a, b, c); got != want {
			t.Fatalf("sign %d, exact %d", got, want)
		}
	})
}
