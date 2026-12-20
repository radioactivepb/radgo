package geom

import (
	"math"
	"slices"
)

// poly evaluates the polynomial with ascending coefficients c at t.
func poly(c []float64, t float64) float64 {
	var v float64
	for i := len(c) - 1; i >= 0; i-- {
		v = v*t + c[i]
	}
	return v
}

// rootsIn01 returns the roots in [0, 1] of the polynomial with ascending
// coefficients c (degree at most 3), sorted. Roots are isolated between
// the zeros of the derivative, where the polynomial is monotone, and
// found by bisection, so every sign change is found. With touch set, an
// interior extremum whose value is zero up to rounding is reported too
// (a double root, such as a tangential touch). An identically zero
// polynomial has no reported roots.
func rootsIn01(c []float64, touch bool) []float64 {
	for len(c) > 0 && c[len(c)-1] == 0 {
		c = c[:len(c)-1]
	}
	if len(c) <= 1 {
		return nil
	}
	var scale float64
	for _, v := range c {
		scale += math.Abs(v)
	}
	if !finite(scale) {
		return nil
	}
	// Breakpoints: 0, the derivative's roots in (0, 1), 1.
	bp := []float64{0}
	var crit []float64
	if len(c) > 2 {
		d := make([]float64, len(c)-1)
		for i := 1; i < len(c); i++ {
			d[i-1] = float64(i) * c[i]
		}
		for _, r := range rootsIn01(d, false) {
			if r > 0 && r < 1 {
				crit = append(crit, r)
			}
		}
		// The derivative's roots may miss double roots of the
		// derivative itself; that only merges two monotone pieces of
		// the same direction, which is harmless.
		bp = append(bp, crit...)
	}
	bp = append(bp, 1)
	var out []float64
	add := func(t float64) {
		if len(out) == 0 || t-out[len(out)-1] > 1e-12 {
			out = append(out, t)
		}
	}
	for i := 0; i+1 < len(bp); i++ {
		a, b := bp[i], bp[i+1]
		fa, fb := poly(c, a), poly(c, b)
		if fa == 0 {
			add(a)
			continue
		}
		if fb == 0 || (fa < 0) == (fb < 0) {
			continue
		}
		for range 200 {
			m := a + (b-a)/2
			if m <= a || m >= b {
				break
			}
			fm := poly(c, m)
			if fm == 0 {
				a, b = m, m
				break
			}
			if (fm < 0) == (fa < 0) {
				a, fa = m, fm
			} else {
				b = m
			}
		}
		add(a + (b-a)/2)
	}
	if poly(c, 1) == 0 {
		add(1)
	}
	if touch {
		eps := 64 * epsilon * scale
		for _, t := range crit {
			if math.Abs(poly(c, t)) <= eps {
				out = append(out, t)
			}
		}
		slices.Sort(out)
		out = dedupe(out)
	}
	return out
}

func dedupe(s []float64) []float64 {
	o := s[:0]
	for _, v := range s {
		if len(o) == 0 || v-o[len(o)-1] > 1e-9 {
			o = append(o, v)
		}
	}
	return o
}
