package geom

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/big"

	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// meetSearch finds the solutions of c(t) = d(u) with t and u between edge
// and 1 − edge by a method that shares nothing with IntersectCubic: it cuts the square into
// boxes, drops a box when a bound shows that the curves do not meet in it,
// and accepts a root when Krawczyk's interval test proves that a box holds
// exactly one. Rounding is covered by adding slack to every bound. ok is
// false when some box could not be decided (a touch, a cusp on the other
// curve, a root on the edge of the square) or there are too many boxes.
func meetSearch(c, d CubicBez, edge float64, maxBoxes int) (roots []meetRoot, ok bool) {
	m := 0.0
	for _, p := range []Point{c.P0, c.P1, c.P2, c.P3, d.P0, d.P1, d.P2, d.P3} {
		m = max(m, math.Abs(p.X), math.Abs(p.Y))
	}
	slack := m * 0x1p-47
	dc, dd := c.Deriv(), d.Deriv()
	ddc, ddd := dc.Deriv(), dd.Deriv()
	c3, d3 := ddc.B.Sub(ddc.A), ddd.B.Sub(ddd.A)
	abs := func(p Point) Point { return Pt(math.Abs(p.X), math.Abs(p.Y)) }
	type box struct{ t, u, h float64 }
	stack := []box{{0.5, 0.5, 0.5 - edge}}
	for n := 0; len(stack) > 0; n++ {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n > maxBoxes || b.h < 0x1p-44 {
			return nil, false
		}
		f := c.Eval(b.t).Sub(d.Eval(b.u))
		ct, du := dc.Eval(b.t), dd.Eval(b.u)
		ctt, duu := ddc.A.Lerp(ddc.B, b.t), ddd.A.Lerp(ddd.B, b.u)
		h := b.h
		rest := ctt.Len()*h*h/2 + c3.Len()*h*h*h/6 + duu.Len()*h*h/2 + d3.Len()*h*h*h/6
		apart := false
		for _, v := range []Point{ct, du, {-ct.Y, ct.X}, {-du.Y, du.X}, {1, 0}, {0, 1}} {
			if math.Abs(v.Dot(f)) > (math.Abs(v.Dot(ct))+math.Abs(v.Dot(du)))*h*(1+1e-9)+v.Len()*(rest*(1+1e-9)+slack) {
				apart = true
				break
			}
		}
		if apart {
			continue
		}
		// Krawczyk's test on the box of twice the size: J = (ct, −du).
		if det := -ct.Cross(du); det != 0 {
			H := 2 * h
			yt, yu := Pt(-du.Y/det, du.X/det), Pt(-ct.Y/det, ct.X/det)
			dev := abs(ctt).Mul(H * H).Add(abs(c3).Mul(H * H * H / 2)).
				Add(abs(duu).Mul(H * H)).Add(abs(d3).Mul(H * H * H / 2)).Add(Pt(slack, slack))
			rt := math.Abs(yt.Dot(f)) + abs(yt).Dot(dev)
			ru := math.Abs(yu.Dot(f)) + abs(yu).Dot(dev)
			if max(rt, ru) < H*(1-1e-6) {
				known := slices.ContainsFunc(roots, func(r meetRoot) bool {
					return math.Abs(r.t-b.t) <= H && math.Abs(r.u-b.u) <= H
				})
				if known {
					continue
				}
				r := meetRoot{t: b.t, u: b.u}
				for range 6 {
					f := c.Eval(r.t).Sub(d.Eval(r.u))
					ct, du := dc.Eval(r.t), dd.Eval(r.u)
					det := -ct.Cross(du)
					r.t -= (-du.Y*f.X + du.X*f.Y) / det
					r.u -= (-ct.Y*f.X + ct.X*f.Y) / det
				}
				r.err = 4 * slack * (abs(yt).X + abs(yt).Y + abs(yu).X + abs(yu).Y)
				roots = append(roots, r)
				continue
			}
		}
		for i := range 4 {
			stack = append(stack, box{b.t + h/2*float64(i&1*2-1), b.u + h/2*float64(i&2-1), h / 2})
		}
	}
	in := roots[:0]
	for _, r := range roots {
		off := max(math.Abs(r.t-0.5), math.Abs(r.u-0.5)) - (0.5 - edge)
		if math.Abs(off) <= r.err+1e-12 {
			return nil, false // on the edge, as far as this can tell
		}
		if off < 0 {
			in = append(in, r)
		}
	}
	return in, true
}

type meetRoot struct{ t, u, err float64 }

// checkMeet compares IntersectCubic with meetSearch, one to one. It
// returns false if meetSearch could not decide.
func checkMeet(t *testing.T, c, d CubicBez, maxBoxes int) (n int, ok bool) {
	t.Helper()
	return checkMeetInside(t, c, d, 0, maxBoxes)
}

// checkMeetInside is checkMeet for the hits with both parameters between
// edge and 1 − edge.
func checkMeetInside(t *testing.T, c, d CubicBez, edge float64, maxBoxes int) (n int, ok bool) {
	t.Helper()
	hits, overlap := c.IntersectCubic(d, 0)
	checkHits(t, c, d, hits, overlap)
	roots, ok := meetSearch(c, d, edge, maxBoxes)
	if !ok || overlap {
		return 0, false
	}
	hits = slices.DeleteFunc(hits, func(h CurveHit) bool {
		return min(h.T, h.U) < edge || max(h.T, h.U) > 1-edge
	})
	checkSolutions(t, c, d, hits)
	if len(hits) != len(roots) {
		t.Fatalf("%d hits, want %d\nc=%#v\nd=%#v\ngot  %v\nwant %v", len(hits), len(roots), c, d, hits, roots)
	}
	used := make([]bool, len(roots))
	for _, h := range hits {
		i := slices.IndexFunc(roots, func(r meetRoot) bool {
			return math.Abs(r.t-h.T)+math.Abs(r.u-h.U) <= r.err+1e-15
		})
		if i < 0 || used[i] {
			t.Fatalf("hit %v is not one of the solutions, or twice\nc=%#v\nd=%#v\ngot  %v\nwant %v", h, c, d, hits, roots)
		}
		used[i] = true
	}
	return len(hits), true
}

// checkHits checks what the documentation promises of every result.
func checkHits(t *testing.T, c, d CubicBez, hits []CurveHit, overlap bool) {
	t.Helper()
	if len(hits) > 9 && !overlap || len(hits) > 12 {
		t.Fatalf("%d hits, overlap %v", len(hits), overlap)
	}
	if overlap && len(hits) < 2 {
		t.Fatalf("overlap with hits %v", hits)
	}
	m := 0.0
	for _, p := range []Point{c.P0, c.P1, c.P2, c.P3, d.P0, d.P1, d.P2, d.P3} {
		m = max(m, math.Abs(p.X), math.Abs(p.Y))
	}
	for i, h := range hits {
		if i > 0 && (h.T < hits[i-1].T || h.T == hits[i-1].T && h.U < hits[i-1].U) {
			t.Fatalf("not sorted: %v", hits)
		}
		if !(h.T >= 0 && h.T <= 1 && h.U >= 0 && h.U <= 1) {
			t.Fatalf("parameter out of range: %+v", h)
		}
		if m > 0x1p1000 {
			continue // Eval can overflow
		}
		if h.P != c.Eval(h.T) {
			t.Fatalf("P %v is not c at %v", h.P, h.T)
		}
		// |c'| is at most 6√2·m, and Eval is off by a few units.
		if g := h.P.Dist(d.Eval(h.U)); g > m*0x1p-48 {
			t.Fatalf("hit %+v: the curves are %v apart there\nc=%#v\nd=%#v", h, g, c, d)
		}
	}
}

// checkSolutions proves with Newton steps in 600-bit arithmetic that each
// hit is a solution within 2^-53 in both parameters, and that no two hits
// are the same one. It does not work where the curves touch or have a
// cusp.
func checkSolutions(t *testing.T, c, d CubicBez, hits []CurveHit) {
	t.Helper()
	const prec = 600
	num := func(v float64) *big.Float { return new(big.Float).SetPrec(prec).SetFloat64(v) }
	op := func(f func(z, x, y *big.Float) *big.Float, x, y *big.Float) *big.Float {
		return f(new(big.Float).SetPrec(prec), x, y)
	}
	add, sub, mul, quo := (*big.Float).Add, (*big.Float).Sub, (*big.Float).Mul, (*big.Float).Quo
	// eval returns the value and derivative at t of the cubic with
	// control values p.
	eval := func(p [4]float64, t *big.Float) (v, dv *big.Float) {
		b := [4]*big.Float{num(p[0]), num(p[1]), num(p[2]), num(p[3])}
		for r := 3; r > 0; r-- {
			if r == 1 {
				dv = op(mul, num(3), op(sub, b[1], b[0]))
			}
			for i := range r {
				b[i] = op(add, b[i], op(mul, t, op(sub, b[i+1], b[i])))
			}
		}
		return b[0], dv
	}
	xs := func(b CubicBez) [4]float64 { return [4]float64{b.P0.X, b.P1.X, b.P2.X, b.P3.X} }
	ys := func(b CubicBez) [4]float64 { return [4]float64{b.P0.Y, b.P1.Y, b.P2.Y, b.P3.Y} }
	var ts, us []*big.Float
	for _, h := range hits {
		tt, u := num(h.T), num(h.U)
		var step float64
		for range 12 {
			cx, cdx := eval(xs(c), tt)
			cy, cdy := eval(ys(c), tt)
			dx, ddx := eval(xs(d), u)
			dy, ddy := eval(ys(d), u)
			fx, fy := op(sub, cx, dx), op(sub, cy, dy)
			det := op(sub, op(mul, cdy, ddx), op(mul, cdx, ddy))
			if det.Sign() == 0 {
				t.Fatalf("no crossing at %v", h)
			}
			dt := op(quo, op(sub, op(mul, fy, ddx), op(mul, fx, ddy)), det)
			du := op(quo, op(sub, op(mul, cdx, fy), op(mul, cdy, fx)), det)
			tt, u = op(sub, tt, dt), op(sub, u, du)
			a, _ := dt.Float64()
			b, _ := du.Float64()
			step = max(math.Abs(a), math.Abs(b))
		}
		et, _ := op(sub, tt, num(h.T)).Float64()
		eu, _ := op(sub, u, num(h.U)).Float64()
		if step > 1e-120 || math.Abs(et) > 0x1p-53 || math.Abs(eu) > 0x1p-53 {
			t.Fatalf("hit %v is off by %v, %v (last step %v)\nc=%#v\nd=%#v", h, et, eu, step, c, d)
		}
		for _, v := range []*big.Float{tt, u} {
			if v.Cmp(num(-1e-100)) < 0 || op(sub, v, num(1)).Cmp(num(1e-100)) > 0 {
				t.Fatalf("hit %v is outside the curves\nc=%#v\nd=%#v", h, c, d)
			}
		}
		for i := range ts {
			a, _ := op(sub, tt, ts[i]).Float64()
			b, _ := op(sub, u, us[i]).Float64()
			if math.Abs(a)+math.Abs(b) < 1e-100 {
				t.Fatalf("hit %v is there twice\nc=%#v\nd=%#v", h, c, d)
			}
		}
		ts, us = append(ts, tt), append(us, u)
	}
}

func randomCubic(rng *rand.Rand) CubicBez {
	p := func() Point { return Pt(rng.Float64(), rng.Float64()) }
	return CubicBez{p(), p(), p(), p()}
}

// movedCubic returns c with each control point moved by up to e/2.
func movedCubic(rng *rand.Rand, c CubicBez, e float64) CubicBez {
	p := func(p Point) Point { return p.Add(Pt(e*(rng.Float64()-0.5), e*(rng.Float64()-0.5))) }
	return CubicBez{p(c.P0), p(c.P1), p(c.P2), p(c.P3)}
}

// lineCubic returns the segment from a to b, at an even speed up to
// rounding.
func lineCubic(a, b Point) CubicBez {
	return CubicBez{a, a.Lerp(b, 1.0/3), a.Lerp(b, 2.0/3), b}
}

// loopCubic returns (s², s³ − e·s) for s from −1 to 1: a loop of width e,
// and a cusp when e is 0.
func loopCubic(e float64) CubicBez {
	return CubicBez{Pt(1, e-1), Pt(-1.0/3, 1+e/3), Pt(-1.0/3, -1-e/3), Pt(1, 1-e)}
}

func TestIntersectCubicRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(51, 52))
	n := 2000 * geomStress
	if testing.Short() {
		n = 300
	}
	decided, total := 0, 0
	for i := range n {
		c, d := randomCubic(rng), randomCubic(rng)
		if i%2 == 1 {
			// Long control polygons make more crossings.
			c.P1, c.P2 = c.P1.Mul(4).Sub(Pt(1.5, 1.5)), c.P2.Mul(4).Sub(Pt(1.5, 1.5))
			d.P1, d.P2 = d.P1.Mul(4).Sub(Pt(1.5, 1.5)), d.P2.Mul(4).Sub(Pt(1.5, 1.5))
		}
		if k, ok := checkMeet(t, c, d, 1e6); ok {
			decided++
			total += k
		}
		sameHits(t, c, d)
	}
	t.Logf("%d of %d pairs decided, %d hits", decided, n, total)
	if decided < n*99/100 || total < n*9/10 {
		t.Errorf("only %d of %d pairs decided, %d hits", decided, n, total)
	}
}

// sameHits checks that swapping or reversing the curves changes nothing.
func sameHits(t *testing.T, c, d CubicBez) {
	t.Helper()
	hits, overlap := c.IntersectCubic(d, 0)
	near := func(a, b float64) bool { return math.Abs(a-b) <= 0x1p-52 }
	check := func(name string, got []CurveHit, ov bool, f func(CurveHit) (t, u float64)) {
		t.Helper()
		bad := len(got) != len(hits) || ov != overlap
		for _, g := range got {
			gt, gu := f(g)
			bad = bad || !slices.ContainsFunc(hits, func(h CurveHit) bool { return near(h.T, gt) && near(h.U, gu) })
		}
		if bad {
			t.Fatalf("%s: %v %v, want %v %v\nc=%#v\nd=%#v", name, got, ov, hits, overlap, c, d)
		}
	}
	got, ov := d.IntersectCubic(c, 0)
	check("swapped", got, ov, func(h CurveHit) (float64, float64) { return h.U, h.T })
	got, ov = c.Reverse().IntersectCubic(d, 0)
	check("reversed", got, ov, func(h CurveHit) (float64, float64) { return 1 - h.T, h.U })
}

// Nearly equal curves, in the same and in opposite directions, against
// the search. This is where the clipping version failed.
func TestIntersectCubicNearlyEqual(t *testing.T) {
	rng := rand.New(rand.NewPCG(25, 6))
	n := 300 * geomStress
	if testing.Short() {
		n = 40
	}
	decided, total := 0, 0
	for i := range n {
		c := randomCubic(rng)
		if i%3 == 1 {
			c = loopCubic(math.Pow(10, -1-3*rng.Float64()))
		}
		d := movedCubic(rng, c, math.Pow(10, -1-6*rng.Float64()))
		if i%2 == 1 {
			d = d.Reverse()
		}
		if k, ok := checkMeet(t, c, d, 1e6); ok {
			decided++
			total += k
		}
		sameHits(t, c, d)
	}
	t.Logf("%d of %d pairs decided, %d hits", decided, n, total)
	if decided < n*3/4 || total < n {
		t.Errorf("only %d of %d pairs decided, %d hits", decided, n, total)
	}
}

// Curves with common ends that differ in one control point: they agree to
// the third order at one end or both. The search cannot decide hits at the
// ends, so it leaves out the parameters near them.
func TestIntersectCubicCommonEnds(t *testing.T) {
	rng := rand.New(rand.NewPCG(87, 7))
	n := 600 * geomStress
	decided, total := 0, 0
	for i := range n {
		p := func() Point { return Pt(float64(rng.IntN(9)-4), float64(rng.IntN(9)-4)) }
		c := CubicBez{p(), p(), p(), p()}
		d := c
		q := [4]*Point{&d.P0, &d.P1, &d.P2, &d.P3}[i%4]
		*q = p()
		if i%3 == 0 {
			*q = q.Lerp([4]Point{c.P0, c.P1, c.P2, c.P3}[i%4], 1-0x1p-20)
		}
		if i%2 == 1 {
			d = d.Reverse()
		}
		if c.isPoint() || d.isPoint() {
			continue
		}
		hits, overlap := c.IntersectCubic(d, 0)
		for _, e := range [4][2]float64{{0, 0}, {0, 1}, {1, 0}, {1, 1}} {
			if c.Eval(e[0]) == d.Eval(e[1]) && !overlap && !slices.ContainsFunc(hits, func(h CurveHit) bool { return h.T == e[0] && h.U == e[1] }) {
				t.Fatalf("no hit at the common end %v: %v\nc=%#v\nd=%#v", e, hits, c, d)
			}
		}
		if k, ok := checkMeetInside(t, c, d, 0x1.1p-5, 1e5); ok {
			decided++
			total += k
		}
		sameHits(t, c, d)
	}
	t.Logf("%d of %d pairs decided, %d hits inside", decided, n, total)
	if decided < n/2 {
		t.Errorf("only %d of %d pairs decided", decided, n)
	}
}

// Pairs where the clipping version, removed in 0.3, was wrong.
func TestIntersectCubicOldFailures(t *testing.T) {
	near := func(h CurveHit, tt, u float64) bool { return math.Abs(h.T-tt) < 1e-6 && math.Abs(h.U-u) < 1e-6 }

	// Two hits for one, around near-cusps (it gave 4 and 2 hits).
	for i, tc := range []struct {
		c, d CubicBez
		want [2]float64
	}{
		{CubicBez{Pt(1, -0.9999946247311361), Pt(-0.3333333333333333, 1.000001791756288),
			Pt(-0.3333333333333333, -1.000001791756288), Pt(1, 0.9999946247311361)},
			CubicBez{Pt(1.0000002216708668, 0.9999940312764848), Pt(-0.33333266144572127, -1.0000013169105253),
				Pt(-0.33333376521853525, 1.0000016828171483), Pt(1.0000003959537225, -0.9999952823576679)},
			[2]float64{0.4985320278057174, 0.4985464224328506}},
		{CubicBez{Pt(1, -0.9999749628718089), Pt(-0.3333333333333333, 1.0000083457093971),
			Pt(-0.3333333333333333, -1.0000083457093971), Pt(1, 0.9999749628718089)},
			CubicBez{Pt(0.9999998101390877, -0.9999752306162499), Pt(-0.333333353352441, 1.0000082607949197),
				Pt(-0.33333312290252426, -1.0000085465029154), Pt(1.0000001756851393, 0.999974935485197)},
			[2]float64{0.49696236381661774, 0.5030347136702447}},
	} {
		if hits, _ := tc.c.IntersectCubic(tc.d, 0); len(hits) != 1 || !near(hits[0], tc.want[0], tc.want[1]) {
			t.Errorf("near-cusp %d: %v, want one hit at %v", i, hits, tc.want)
		}
		if n, ok := checkMeet(t, tc.c, tc.d, 1e7); ok && n != 1 {
			t.Errorf("near-cusp %d: the search finds %d", i, n)
		}
	}

	// A crossing missed on nearly equal curves with a narrow loop (it gave
	// 3 hits of 5).
	c := CubicBez{Pt(1, -0.9638483771677913), Pt(-0.3333333333333333, 1.0120505409440697),
		Pt(-0.3333333333333333, -1.0120505409440697), Pt(1, 0.9638483771677913)}
	d := CubicBez{Pt(0.9999999513648976, 0.9638484215245645), Pt(-0.3333334006312689, -1.0120505610015698),
		Pt(-0.33333339662972367, 1.012050506060401), Pt(1.0000000138499365, -0.9638483598629405)}
	hits, _ := c.IntersectCubic(d, 0)
	if len(hits) != 5 {
		t.Errorf("narrow loop: %v, want 5 hits", hits)
	}
	checkSolutions(t, c, d, hits)
}

// bumped returns c + g·v, where g is the polynomial of degree 3 with the
// roots r and leading coefficient k: a curve near c that meets it at t = u
// = each root in [0, 1]. With small whole numbers and halves of halves it
// is exact.
func bumped(c CubicBez, r [3]float64, k float64, v Point) CubicBez {
	// The Bernstein coefficients of g are its polar form at 0 and 1.
	polar := func(a, b, c float64) float64 {
		s := 0.0
		for _, p := range [6][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
			s += (a - r[p[0]]) * (b - r[p[1]]) * (c - r[p[2]])
		}
		return k * s
	}
	return CubicBez{c.P0.Add(v.Mul(polar(0, 0, 0))), c.P1.Add(v.Mul(polar(0, 0, 1))),
		c.P2.Add(v.Mul(polar(0, 1, 1))), c.P3.Add(v.Mul(polar(1, 1, 1)))}
}

// Crossings at known parameters, down to 2^-20 apart: the clipping
// version looked for them in steps of 1/256. Also a cusp with crossings
// right beside it, and a double root, a touch.
func TestIntersectCubicKnownRoots(t *testing.T) {
	arch := CubicBez{Pt(0, 0), Pt(8, 16), Pt(24, 16), Pt(32, 0)}
	// (3s², 6s³ or so) with its cusp at t = 1/2: P1 and P2 mirrored.
	cusp := CubicBez{Pt(0, 0), Pt(16, 16), Pt(0, 16), Pt(16, 0)}
	for _, tc := range []struct {
		name string
		c    CubicBez
		r    [3]float64
		want []float64
	}{
		{"1/1024 apart", arch, [3]float64{0.5, 0.5 + 1.0/1024, 2}, []float64{0.5, 0.5 + 1.0/1024}},
		{"2^-20 apart", arch, [3]float64{0.25, 0.25 + 0x1p-20, 2}, []float64{0.25, 0.25 + 0x1p-20}},
		{"three within 2^-12", arch, [3]float64{0.375, 0.375 + 0x1p-13, 0.375 + 0x1p-12}, []float64{0.375, 0.375 + 0x1p-13, 0.375 + 0x1p-12}},
		{"beside a cusp", cusp, [3]float64{0.5 + 0x1p-10, 0.5 - 0x1p-12, 3}, []float64{0.5 - 0x1p-12, 0.5 + 0x1p-10}},
		{"at a cusp", cusp, [3]float64{0.5, 0.5 + 0x1p-12, 3}, []float64{0.5, 0.5 + 0x1p-12}},
		{"touch", arch, [3]float64{0.25, 0.25, 2}, []float64{0.25}},
		{"touch at a cusp", cusp, [3]float64{0.5, 0.5, 2}, []float64{0.5}},
		{"triple", arch, [3]float64{0.25, 0.25, 0.25}, []float64{0.25}},
		{"ends and middle", arch, [3]float64{0, 0.5, 1}, []float64{0, 0.5, 1}},
	} {
		ks := []float64{0x1p-2, 0x1p-7, -0x1p-7}
		if tc.r[2] >= 2 && tc.name != "2^-20 apart" {
			// Closer together, still without rounding.
			ks = append(ks, 0x1p-14, 0x1p-20, -0x1p-20)
		}
		for _, k := range ks {
			d := bumped(tc.c, tc.r, k, Pt(1, 2))
			for _, r := range tc.r {
				if tc.c.Eval(r) != d.Eval(r) && r <= 1 {
					t.Fatalf("%s: the curves do not meet at %v", tc.name, r)
				}
			}
			hits, overlap := tc.c.IntersectCubic(d, 0)
			checkHits(t, tc.c, d, hits, overlap)
			var got []float64
			for _, h := range hits {
				if h.T == h.U {
					got = append(got, h.T)
				} else if math.Abs(h.T-h.U) < 1e-3 && !overlap && tc.c == arch {
					t.Errorf("%s, k %v: extra hit %v", tc.name, k, h)
				}
			}
			if overlap || !slices.Equal(got, tc.want) {
				t.Errorf("%s, k %v: hits with T = U at %v, want %v (all: %v)", tc.name, k, got, tc.want, hits)
			}
			sameHits(t, tc.c, d)
		}
	}
}

// Degenerate curves and special positions, with exact answers.
func TestIntersectCubicCases(t *testing.T) {
	type tu [2]float64
	reversed := func(ps []Point) []Point {
		r := slices.Clone(ps)
		slices.Reverse(r)
		return r
	}
	curve := func(ps []Point) CubicBez { return CubicBez{ps[0], ps[1], ps[2], ps[3]} }

	// y = 0.5 + 100(x−0.2)(x−0.5)(x−0.8), and the same mirrored in y = x.
	wave := []Point{{0, -7.5}, {1.0 / 3, 14.5}, {2.0 / 3, -13.5}, {1, 8.5}}
	turned := []Point{{-7.5, 0}, {14.5, 1.0 / 3}, {-13.5, 2.0 / 3}, {8.5, 1}}
	loop := []Point{{0, 0}, {3, 3}, {-1, 3}, {2, 0}} // double point (1, 9/7)
	l1, l2 := (1-math.Sqrt(3.0/7))/2, (1+math.Sqrt(3.0/7))/2
	loopA, loopB := curve(loop).Split(0.5)
	cusp := []Point{{0, 0}, {1, 1}, {0, 1}, {1, 0}} // at t = 1/2, (1/2, 3/4)
	cuspA, cuspB := curve(cusp).Split(0.5)
	arch := []Point{{0, 0}, {8, 16}, {24, 16}, {32, 0}}
	archA, archB := curve(arch).Split(0.5)
	parabola := []Point{{-3, 3}, {-1, -1}, {1, -1}, {3, 3}} // y = x²/3
	line := func(x0, y0, x1, y1 float64) []Point {          // speed even, no rounding
		return []Point{{x0, y0}, {(2*x0 + x1) / 3, (2*y0 + y1) / 3}, {(x0 + 2*x1) / 3, (y0 + 2*y1) / 3}, {x1, y1}}
	}
	list := func(b CubicBez) []Point { return []Point{b.P0, b.P1, b.P2, b.P3} }
	out := []Point{{0, 0}, {2, 0}, {2, 0}, {1, 0}} // to x = 1.657 and back to 1
	top := 2 - math.Sqrt2                          // where it turns
	dot := func(x, y float64) []Point { return []Point{{x, y}, {x, y}, {x, y}, {x, y}} }

	for _, tc := range []struct {
		name    string
		c, d    []Point
		want    []tu
		overlap bool
	}{
		{"touching parabola and line", parabola, line(-3, 0, 3, 0), []tu{{0.5, 0.5}}, false},
		{"line a hair too low", parabola, line(-3, -0x1p-200, 3, -0x1p-200), nil, false},
		{"end on a curve", parabola, line(0, 0, 3, -3), []tu{{0.5, 0}}, false},
		{"end short of a curve", parabola, []Point{{0, -0x1p-60}, {1, -1}, {2, -2}, {3, -3}}, nil, false},
		{"common end", arch, []Point{{32, 0}, {40, 5}, {50, 5}, {60, 0}}, []tu{{1, 0}}, false},
		{"common tangent at a common end", arch, []Point{{0, 0}, {16, 32}, {0, 40}, {-8, 8}}, []tu{{0, 0}}, false},
		{"two halves", list(archA), list(archB), []tu{{1, 0}}, false},

		{"a loop's double point on a line", loop, line(1, -3, 1, 3), []tu{{l1, 5.0 / 7}, {0.5, 0.875}, {l2, 5.0 / 7}}, false},
		{"halves of a loop", list(loopA), list(loopB), []tu{{2 * l1, 2*l2 - 1}, {1, 0}}, false},
		{"a line from just off a double point", loop, []Point{{1, 9.0 / 7}, {1, 5}, {1, 5}, {1, 5}}, []tu{{0.5, 1 - math.Cbrt(2.75/(5-9.0/7))}}, false},
		{"line ends on a double point", []Point{{0, 0}, {3, 2}, {-3, 2}, {0, 0}}, []Point{{0, 0}, {1, -1}, {2, -1}, {3, -3}}, []tu{{0, 0}, {1, 0}}, false},
		{"two loops with one double point", []Point{{0, 0}, {3, 2}, {-3, 2}, {0, 0}}, []Point{{0, 0}, {2, -3}, {-1, -3}, {0, 0}},
			[]tu{{0, 0}, {0, 1}, {1, 0}, {1, 1}}, false},
		{"cusp on a line", cusp, line(0, 0.75, 3, 0.75), []tu{{0.5, 1.0 / 6}}, false},
		{"halves of a cusp", list(cuspA), list(cuspB), []tu{{1, 0}}, false},
		{"two cusps in one point", cusp, []Point{{1, 1.5}, {0, 0.5}, {1, 0.5}, {0, 1.5}}, []tu{{0.5, 0.5}}, false},

		{"same curve", arch, arch, []tu{{0, 0}, {1, 1}}, true},
		{"same loop", loop, loop, []tu{{0, 0}, {1, 1}}, true},
		{"reversed", cusp, reversed(cusp), []tu{{0, 1}, {1, 0}}, true},
		{"part", loop, list(curve(loop).Sub(0.25, 0.5)), []tu{{0.25, 0}, {0.5, 1}}, true},
		{"parts that overlap", list(curve(arch).Sub(0, 0.75)), reversed(list(curve(arch).Sub(0.25, 1))), []tu{{1.0 / 3, 1}, {1, 1.0 / 3}}, true},
		{"raised quadratic and its part", parabola, list(curve(parabola).Sub(0.5, 1)), []tu{{0.5, 0}, {1, 1}}, true},
		{"closed curve reversed", []Point{{0, 0}, {3, 2}, {-3, 2}, {0, 0}}, []Point{{0, 0}, {-3, 2}, {3, 2}, {0, 0}}, []tu{{0, 1}, {1, 0}}, true},

		{"crossing lines", line(0, 0, 3, 3), line(0, 3, 3, 0), []tu{{0.5, 0.5}}, false},
		{"parallel lines", line(0, 0, 3, 3), line(0, 3, 3, 6), nil, false},
		{"lines that miss", line(0, 0, 3, 3), line(3, 0, 6, -3), nil, false},
		{"line end on a line", line(0, 0, 6, 0), line(3, 0, 3, 3), []tu{{0.5, 0}}, false},
		{"collinear, apart", line(0, 0, 3, 0), line(6, 0, 9, 0), nil, false},
		{"collinear, end to end", line(0, 0, 3, 0), line(6, 0, 3, 0), []tu{{1, 1}}, false},
		{"collinear, overlapping", line(0, 0, 6, 0), line(12, 0, 3, 0), []tu{{0.5, 1}, {1, 2.0 / 3}}, true},
		{"diagonal, inside", line(0, 0, 9, 9), line(6, 6, 3, 3), []tu{{1.0 / 3, 1}, {2.0 / 3, 0}}, true},
		{"out and back over the end of a line", out, line(1.25, 0, 5, 0), []tu{{0.28649178694740735, 0}, {top, (4*math.Sqrt2 - 4 - 1.25) / 3.75}, {0.9079295369841882, 0}}, true},
		{"out and back twice", out, out, []tu{{0, 0}, {top, top}}, true},
		{"out and back, crossed", out, line(1.5, -3, 1.5, 3), []tu{{0.3976350356535164, 0.5}, {0.7826880207549873, 0.5}}, false},
		{"turn at the end of a line", []Point{{0, 0}, {4, 0}, {4, 0}, {0, 0}}, line(3, 0, 6, 0), []tu{{0.5, 0}}, false},
		{"two turns in one point", []Point{{0, 0}, {4, 0}, {4, 0}, {0, 0}}, []Point{{6, 0}, {2, 0}, {2, 0}, {6, 0}}, []tu{{0.5, 0.5}}, false},

		{"point on a curve", arch, dot(16, 12), []tu{{0.5, 0}}, false},
		{"point off a curve", arch, dot(16, 12.5), nil, false},
		{"point on a double point", []Point{{0, 0}, {3, 2}, {-3, 2}, {0, 0}}, dot(0, 0), []tu{{0, 0}, {1, 0}}, false},
		{"all zero", dot(0, 0), dot(0, 0), []tu{{0, 0}}, false},
		{"equal points", dot(1, 2), dot(1, 2), []tu{{0, 0}}, false},
		{"different points", dot(1, 2), dot(1, 3), nil, false},
	} {
		c, d := curve(tc.c), curve(tc.d)
		hits, overlap := c.IntersectCubic(d, 0)
		ok := overlap == tc.overlap && len(hits) == len(tc.want)
		for i := 0; ok && i < len(hits); i++ {
			ok = math.Abs(hits[i].T-tc.want[i][0]) <= 1e-15 && math.Abs(hits[i].U-tc.want[i][1]) <= 1e-15
		}
		if !ok {
			t.Errorf("%s: %v, overlap %v; want %v, %v", tc.name, hits, overlap, tc.want, tc.overlap)
		}
		checkHits(t, c, d, hits, overlap)
		if !c.isPoint() && !d.isPoint() {
			sameHits(t, c, d)
		}
	}

	c, d := curve(wave), curve(turned)
	if n, ok := checkMeet(t, c, d, 1e6); n != 9 || !ok {
		t.Errorf("nine crossings: %d (decided %v)", n, ok)
	}
	for _, s := range []float64{0x1p1015, 0x1p-1000} {
		// Scaling by a power of two changes nothing, as far as it is
		// exact.
		m := Scale(s, s)
		big, _ := c.Transform(m).IntersectCubic(d.Transform(m), 0)
		hits, _ := c.IntersectCubic(d, 0)
		for i := range big {
			if len(big) != 9 || big[i].T != hits[i].T || big[i].U != hits[i].U || big[i].P.Mul(1/s).Dist(hits[i].P) > 1e-14 {
				t.Errorf("scaled by %v: %v, want %v", s, big[i], hits[i])
			}
		}
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if hits, overlap := c.IntersectCubic(CubicBez{Pt(v, 0), Pt(1, 1), Pt(2, 2), Pt(3, 3)}, 1); hits != nil || overlap {
			t.Errorf("%v: %v, %v", v, hits, overlap)
		}
	}
	// The largest coordinates: differences of control points overflow.
	v := math.MaxFloat64
	c = CubicBez{Pt(-v, -v), Pt(v, -v), Pt(-v, v), Pt(v, v)}
	d = CubicBez{Pt(-v, v), Pt(v, v), Pt(-v, -v), Pt(v, -v)}
	hits, _ := c.IntersectCubic(d, 0)
	if len(hits) != 1 || hits[0].T != 0.5 || hits[0].P != Pt(0, 0) {
		t.Errorf("largest coordinates: %v", hits)
	}
}

// Rounded parts of one curve count as overlapping within tol.
func TestIntersectCubicRoundedParts(t *testing.T) {
	rng := rand.New(rand.NewPCG(87, 1))
	exact, pairs := 0, 0
	for i := range 1000 * geomStress {
		c := randomCubic(rng)
		switch i % 5 {
		case 1:
			c = loopCubic(math.Pow(10, -4*rng.Float64()))
		case 2:
			c = loopCubic(0) // with a cusp
		case 3:
			c = QuadBez{c.P0, c.P1, c.P2}.Cubic()
		case 4:
			c = lineCubic(c.P0, c.P1)
		}
		// Two parts [a0, a1] and [b0, b1] of c that share [lo, hi].
		v := [4]float64{rng.Float64(), rng.Float64(), rng.Float64(), rng.Float64()}
		if i%7 == 0 {
			v[0], v[1] = 0, 1
		}
		if i%11 == 0 {
			v[2] = 0.5 // the cusp
		}
		a0, a1, b0, b1 := min(v[0], v[1]), max(v[0], v[1]), min(v[2], v[3]), max(v[2], v[3])
		lo, hi := max(a0, b0), min(a1, b1)
		if hi-lo < 0.02 {
			continue
		}
		pairs++
		p, q := c.Sub(a0, a1), c.Sub(b0, b1)
		back := i%2 == 1
		if back {
			q = q.Reverse()
		}
		if _, ov := p.IntersectCubic(q, 0); ov {
			exact++
		}
		const tol = 1e-12
		hits, overlap := p.IntersectCubic(q, tol)
		if !overlap || len(hits) != 2 {
			t.Fatalf("case %d, [%v, %v] and [%v, %v]: %v, overlap %v\nc=%#v", i, a0, a1, b0, b1, hits, overlap, c)
		}
		for k, s := range [2]float64{lo, hi} {
			if h := hits[k]; h.P.Dist(c.Eval(s)) > 1e-11 || q.Eval(h.U).Dist(h.P) > tol*1.01 || (h.T != 0 && h.T != 1 && h.U != 0 && h.U != 1) {
				t.Fatalf("case %d, [%v, %v] and [%v, %v]: end %v, want c at %v\nc=%#v", i, a0, a1, b0, b1, h, s, c)
			}
		}
	}
	t.Logf("%d of %d pairs overlap exactly", exact, pairs)

	// tol changes nothing for curves that only cross or touch, and does
	// not join curves that are further apart.
	for range 200 * geomStress {
		c, d := randomCubic(rng), randomCubic(rng)
		a, _ := c.IntersectCubic(d, 0)
		b, overlap := c.IntersectCubic(d, 1e-9)
		if overlap || !slices.Equal(a, b) {
			t.Fatalf("tol changes %v to %v, %v", a, b, overlap)
		}
		d = c.Transform(Translate(0, 1e-6))
		if _, overlap := c.IntersectCubic(d, 0.9e-6); overlap {
			t.Fatalf("overlap within 0.9e-6 of a curve moved by 1e-6: %v", c)
		}
		if _, overlap := c.IntersectCubic(d, 2e-6); !overlap {
			t.Fatalf("no overlap within 2e-6 of a curve moved by 1e-6: %v", c)
		}
	}
}

// Near misses are not hits at any overlapTol, and Nearest finds them. A
// crossing is never lost where a curve is split.
func TestIntersectCubicNearMiss(t *testing.T) {
	rng := rand.New(rand.NewPCG(87, 8))
	at := func(hits []CurveHit, p Point) bool {
		return slices.ContainsFunc(hits, func(h CurveHit) bool { return h.P.Dist(p) < 1e-8 })
	}
	missed, crossings := 0, 0
	for range 500 * geomStress {
		c, d := randomCubic(rng), randomCubic(rng)
		// A line that begins at a computed point of c.
		p := c.Eval(rng.Float64())
		l := lineCubic(p, randomCubic(rng).P0)
		exact, _ := c.IntersectCubic(l, 0)
		hits, overlap := c.IntersectCubic(l, 1e-9)
		if overlap || !slices.Equal(hits, exact) {
			t.Fatalf("overlapTol changes %v to %v, %v\nc=%#v\nd=%#v", exact, hits, overlap, c, l)
		}
		if !at(hits, p) {
			missed++
		}
		if _, dist := c.Nearest(l.P0, 1e-12); dist > 1e-9 {
			t.Fatalf("Nearest: %v is %v from c=%#v", l.P0, dist, c)
		}

		hits, _ = c.IntersectCubic(d, 0)
		for _, h := range hits {
			if math.Abs(c.Tangent(h.T).Cross(d.Tangent(h.U))) < 1e-3 || min(h.T, h.U) < 1e-3 || max(h.T, h.U) > 1-1e-3 {
				continue
			}
			crossings++
			a, b := c.Split(h.T)
			ha, _ := a.IntersectCubic(d, 0)
			hb, _ := b.IntersectCubic(d, 0)
			if !at(ha, h.P) && !at(hb, h.P) {
				t.Fatalf("crossing %v lost by splitting c\nc=%#v\nd=%#v", h, c, d)
			}
		}
	}
	t.Logf("%d of %d computed ends are no hits, %d crossings", missed, 500*geomStress, crossings)
	if missed == 0 || crossings < 100 {
		t.Errorf("%d ends missed, %d crossings: the test shows nothing", missed, crossings)
	}
}

// The quick test for a line between the hulls must not drop a pair that
// touches, whatever its own rounding does, or an overlap within tol.
func TestIntersectCubicHullsTouch(t *testing.T) {
	rng := rand.New(rand.NewPCG(87, 9))
	for i := range 5000 {
		// c is exactly straight, on the line o + k·v; d begins on it and is
		// otherwise on its left. The products in side do not fit a float64.
		v := Pt(float64(1+rng.IntN(1<<24)), float64(1+rng.IntN(1<<24)))
		o := Pt(float64(rng.Int64N(1<<50)), float64(rng.Int64N(1<<50)))
		on := func(k int) Point { return Pt(o.X+float64(k)*v.X, o.Y+float64(k)*v.Y) }
		c := CubicBez{on(0), on(100), on(200), on(300)}
		k := rng.IntN(301)
		left := func() Point { return on(rng.IntN(300)).Add(Pt(-v.Y, v.X).Mul(float64(1 + rng.IntN(3)))) }
		d := CubicBez{on(k), left(), left(), left()}
		if hits, _ := c.IntersectCubic(d, 0); !slices.ContainsFunc(hits, func(h CurveHit) bool { return h.U == 0 }) {
			t.Fatalf("case %d: no hit at the start of d: %v\nc=%#v\nd=%#v", i, hits, c, d)
		}
	}
	// Straight parallel curves have a gap between the hulls.
	c := lineCubic(Pt(0, 0), Pt(3, 1))
	d := c.Transform(Translate(0, 1e-6))
	if hits, overlap := c.IntersectCubic(d, 2e-6); !overlap || len(hits) != 2 {
		t.Errorf("lines 1e-6 apart, overlapTol 2e-6: %v, %v", hits, overlap)
	}
	if hits, overlap := c.IntersectCubic(d, 0.9e-6); overlap || hits != nil {
		t.Errorf("lines 1e-6 apart, overlapTol 0.9e-6: %v, %v", hits, overlap)
	}
	// A shared piece must be longer than 4·overlapTol.
	for tol, want := range map[float64]bool{0.7: true, 0.9: false} {
		if _, overlap := c.IntersectCubic(d, tol); overlap != want {
			t.Errorf("length %v, overlapTol %v: overlap %v", c.P0.Dist(c.P3), tol, overlap)
		}
	}
}

// Comparisons of p + s·√q against 400-bit floats, and of equal numbers
// written in two ways.
func TestSurdCompare(t *testing.T) {
	rng := rand.New(rand.NewPCG(87, 10))
	rat := func() *big.Rat { return big.NewRat(rng.Int64N(41)-20, 1+rng.Int64N(6)) }
	float := func(v surd) *big.Float {
		f := func() *big.Float { return new(big.Float).SetPrec(400) }
		r := f().Sqrt(f().SetInt(v.q))
		return r.Add(r.Mul(r, f().SetRat(v.s)), f().SetRat(v.p))
	}
	for range 20000 {
		v := surd{rat(), rat(), big.NewInt(rng.Int64N(30))}
		w := surd{rat(), rat(), big.NewInt(rng.Int64N(30))}
		if rng.IntN(2) == 0 {
			// Close to v: p moved to make up for the other root.
			f, _ := float(surd{v.p, v.s, v.q}).Float64()
			g, _ := float(surd{new(big.Rat), w.s, w.q}).Float64()
			w.p = big.NewRat(int64(math.Round((f-g)*64)), 64)
		}
		want := 0
		if d := new(big.Float).Sub(float(v), float(w)); d.MantExp(nil) > -300 {
			want = d.Sign()
		}
		if got := v.cmp(w); got != want {
			t.Fatalf("%v cmp %v = %d, want %d", v, w, got, want)
		}
		// s·√q = (s/3)·√(9q)
		same := surd{v.p, new(big.Rat).Mul(v.s, big.NewRat(1, 3)), new(big.Int).Mul(v.q, big.NewInt(9))}
		if v.cmp(same) != 0 || same.cmp(v) != 0 {
			t.Fatalf("%v and %v are not equal", v, same)
		}
	}
}

// Input made to be slow stays fast: coordinates of very different sizes,
// curves that differ in one of them, common double points and common
// tangents.
func TestIntersectCubicTime(t *testing.T) {
	rng := rand.New(rand.NewPCG(87, 2))
	var worst time.Duration
	var wc, wd CubicBez
	for i := range 400 * geomStress {
		span := []int{60, 130, 260, 1000}[i%4]
		f := func() float64 {
			if rng.IntN(4) == 0 {
				return float64(rng.IntN(5) - 2)
			}
			return math.Ldexp(rng.Float64()-0.5, -rng.IntN(span))
		}
		p := func() Point { return Pt(f(), f()) }
		c := CubicBez{p(), p(), p(), p()}
		d := CubicBez{p(), p(), p(), p()}
		switch i / 4 % 4 {
		case 1:
			d = c
			d.P1.X += f()
		case 2:
			c.P0, c.P3, d.P0, d.P3 = Point{}, Point{}, Point{}, Point{}
		case 3:
			d.P0, d.P1 = c.P0, c.P1
		}
		// The shortest of three runs: others may be interrupted.
		best := time.Hour
		tol := float64(i%2) * 1e-9
		for range 3 {
			start := time.Now()
			hits, overlap := c.IntersectCubic(d, tol)
			best = min(best, time.Since(start))
			if tol == 0 {
				checkHits(t, c, d, hits, overlap)
			}
		}
		if best > worst {
			worst, wc, wd = best, c, d
		}
	}
	t.Logf("slowest: %v for\nc=%#v\nd=%#v", worst, wc, wd)
	// Scaled: with the race detector a busy runner took 270 ms.
	if limit := testutil.Scale(200 * time.Millisecond); worst > limit {
		t.Errorf("%v for one pair, want under %v", worst, limit)
	}
}

// T and U come out of whole-number arithmetic, so they are the same on
// every platform.
func TestIntersectCubicHash(t *testing.T) {
	rng := rand.New(rand.NewPCG(87, 5))
	h := fnv.New64a()
	for range 500 {
		hits, _ := randomCubic(rng).IntersectCubic(randomCubic(rng), 0)
		for _, x := range hits {
			fmt.Fprintf(h, "%x,%x;", math.Float64bits(x.T), math.Float64bits(x.U))
		}
		h.Write([]byte{'|'})
	}
	if got := h.Sum64(); got != 0x3893577173d5005c {
		t.Errorf("hash %#x", got)
	}
}

func FuzzIntersectCubic(f *testing.F) {
	f.Add([]byte{0, 0, 3, 9, 6, 0, 9, 9, 0, 9, 3, 0, 6, 9, 9, 0})
	f.Add([]byte{0, 0, 1, 1, 2, 2, 3, 3, 0, 0, 1, 1, 2, 2, 3, 3})
	f.Add([]byte{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1})
	f.Add([]byte{0, 0, 3, 2, 13, 2, 0, 0, 0, 0, 2, 13, 15, 13, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		v := geomFuzzFloats(data)
		for len(v) < 16 {
			v = append(v, 0)
		}
		c := CubicBez{Pt(v[0], v[1]), Pt(v[2], v[3]), Pt(v[4], v[5]), Pt(v[6], v[7])}
		d := CubicBez{Pt(v[8], v[9]), Pt(v[10], v[11]), Pt(v[12], v[13]), Pt(v[14], v[15])}
		tol := 0.0
		if len(v) > 16 {
			tol = v[16]
		}
		if len(v) > 17 {
			// d is c with one coordinate changed.
			d = c
			d.P2.Y += v[17]
		}
		start := time.Now()
		hits, overlap := c.IntersectCubic(d, 0)
		if s := time.Since(start); s > time.Second {
			t.Fatalf("%v for\nc=%#v\nd=%#v", s, c, d)
		}
		for _, p := range v[:16] {
			if math.IsNaN(p) || math.IsInf(p, 0) {
				return
			}
		}
		checkHits(t, c, d, hits, overlap)
		if !c.isPoint() && !d.isPoint() && maxRatio(c, d) < 0x1p200 {
			sameHits(t, c, d)
		}
		if near, ov := c.IntersectCubic(d, tol); !ov || overlap {
			if ov != overlap || !slices.Equal(near, hits) {
				t.Fatalf("tol %v changes %v, %v to %v, %v", tol, hits, overlap, near, ov)
			}
		} else if g := near[0].P.Dist(d.Eval(near[0].U)); len(near) != 2 || g > tol*1.01 && g < 1e300 {
			t.Fatalf("overlap within %v: %v, %v apart", tol, near, g)
		}
		if r := maxRatio(c, d); !overlap && r < 1e15 {
			// The search needs numbers whose squares are finite.
			if b := c.Bounds().Union(d.Bounds()); max(b.Dx(), b.Dy()) < 1e60 && max(b.Dx(), b.Dy()) > 1e-60 {
				checkMeet(t, c, d, 1e4)
			}
		}
	})
}

// isPoint reports whether c is a single point.
func (c CubicBez) isPoint() bool { return c.P0 == c.P1 && c.P0 == c.P2 && c.P0 == c.P3 }

// maxRatio returns the largest coordinate divided by the smallest one
// that is not zero.
func maxRatio(c, d CubicBez) float64 {
	lo, hi := math.Inf(1), 0.0
	for _, p := range []Point{c.P0, c.P1, c.P2, c.P3, d.P0, d.P1, d.P2, d.P3} {
		for _, v := range [2]float64{math.Abs(p.X), math.Abs(p.Y)} {
			if v != 0 {
				lo, hi = min(lo, v), max(hi, v)
			}
		}
	}
	if hi == 0 {
		return 1
	}
	return math.Exp2(math.Log2(hi) - math.Log2(lo))
}

func BenchmarkIntersectCubic(b *testing.B) {
	rng := rand.New(rand.NewPCG(53, 54))
	run := func(name string, f func() (c, d CubicBez)) {
		pairs := make([][2]CubicBez, 128)
		for i := range pairs {
			pairs[i][0], pairs[i][1] = f()
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				p := &pairs[i%len(pairs)]
				p[0].IntersectCubic(p[1], 1e-12)
			}
		})
	}
	run("random", func() (c, d CubicBez) { return randomCubic(rng), randomCubic(rng) })
	run("apart", func() (c, d CubicBez) {
		c = randomCubic(rng)
		return c, randomCubic(rng).Transform(Rotate(0.5).Then(Translate(0.7, 1.4)))
	})
	run("nearly-equal", func() (c, d CubicBez) {
		c = randomCubic(rng)
		return c, movedCubic(rng, c, 1e-6)
	})
	run("two-parts", func() (c, d CubicBez) {
		c = randomCubic(rng)
		return c.Sub(0, 0.6), c.Sub(0.3, 1)
	})
	// The slowest pair that hill climbing over tens of thousands found.
	run("hostile", func() (c, d CubicBez) {
		const e = 7.349664831618186e-67
		c = CubicBez{Pt(2, 4.485879413829459e-71), Pt(-0.0234375, -2.5579945533237174e+75),
			Pt(-1.9430250906902438e-203, 8.971758827658918e-71), Pt(-0.00048828125, 1)}
		return c, CubicBez{Pt(-2.8423795085590352e+76, 1), Pt(-2, -2), Pt(e, -1), Pt(4*e, e)}
	})
}
