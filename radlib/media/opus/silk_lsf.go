package opus

import (
	"math"
	"math/bits"
	"slices"
)

// lsfs turns the indices of both stages into LSFs in Q15 (RFC 6716, sections
// 4.2.7.5.2 to 4.2.7.5.4). wide is 1 for wideband and 0 for the others.
func lsfs(dst *[16]int32, wide, i1 int, i2 *[16]int8) {
	book := lsfBook[wide][i1]
	order := len(book)
	step := int32(11796)
	if wide == 1 {
		step = 9830
	}
	sel := lsfPredSel[wide][i1]
	res := int32(0)
	for k := order - 1; k >= 0; k-- {
		if k+1 < order {
			res = res * int32(lsfPred[sel[k]-'A'][k]) >> 8
		}
		v := int32(i2[k]) << 10
		switch {
		case v > 0:
			v -= 102
		case v < 0:
			v += 102
		}
		res += v * step >> 16

		before, after := int32(0), int32(256)
		if k > 0 {
			before = int32(book[k-1])
		}
		if k+1 < order {
			after = int32(book[k+1])
		}
		at := int32(book[k])
		w2 := uint32(1024/(at-before)+1024/(after-at)) << 16
		i := bits.Len32(w2)
		f := int32(w2>>(i-8)) & 127
		y := int32(46214)
		if i&1 != 0 {
			y = 32768
		}
		y >>= (32 - i) >> 1
		w := y + 213*f*y>>16
		dst[k] = min(max(at<<7+res<<14/w, 0), 32767)
	}
	stabilize(dst[:order], lsfMinGap[wide])
}

// stabilize moves LSFs apart until each has the least distance from the
// next, gap[i] between i-1 and i, and is in order (section 4.2.7.5.4).
func stabilize(lsf, gap []int32) {
	n := len(lsf)
	for range 20 {
		worst, at := int32(math.MaxInt32), 0
		last := int32(0)
		for i := range n + 1 {
			v := int32(32768)
			if i < n {
				v = lsf[i]
			}
			if d := v - last - gap[i]; d < worst {
				worst, at = d, i
			}
			last = v
		}
		if worst >= 0 {
			return
		}
		switch at {
		case 0:
			lsf[0] = gap[0]
		case n:
			lsf[n-1] = 32768 - gap[n]
		default:
			half := gap[at] >> 1
			lo, hi := half, 32768-half
			for _, g := range gap[:at] {
				lo += g
			}
			for _, g := range gap[at+1:] {
				hi -= g
			}
			mid := (lsf[at-1] + lsf[at] + 1) >> 1
			lsf[at-1] = max(lo, min(mid, hi)) - half
			lsf[at] = lsf[at-1] + gap[at]
		}
	}
	slices.Sort(lsf)
	last := int32(0)
	for i := range lsf {
		lsf[i] = max(lsf[i], min(last+gap[i], 32767))
		last = lsf[i]
	}
	last = 32768
	for i := n - 1; i >= 0; i-- {
		lsf[i] = min(lsf[i], last-gap[i+1])
		last = lsf[i]
	}
}

// lpc turns LSFs into the coefficients of the short-term filter in Q12
// (sections 4.2.7.5.6 to 4.2.7.5.8).
func lpc(dst *[16]int32, lsf []int32, wide int) {
	order := len(lsf)
	var c [16]int64 // cosines in Q17
	for k, v := range lsf {
		i, f := v>>8, int64(v&255)
		at, next := int64(cosTable[i]), int64(cosTable[i+1])
		c[lsfOrder[wide][k]] = (at*256 + (next-at)*f + 4) >> 3
	}
	half := order / 2
	var p, q [10]int64
	polynomial(&p, c[:], half)
	polynomial(&q, c[1:], half)
	var a [16]int64 // in Q17
	for k := range half {
		dq := q[k+1] - q[k]
		sp := p[k+1] + p[k]
		a[k] = -dq - sp
		a[order-k-1] = dq - sp
	}
	fits := false
	for range 10 {
		top, at := int64(0), 0
		for k, v := range a[:order] {
			if v = max(v, -v); v > top {
				top, at = v, k
			}
		}
		top = min((top+16)>>5, 163838)
		if fits = top <= 32767; fits {
			break
		}
		expand(a[:order], 65470-(top-32767)<<14/(top*int64(at+1)>>2))
	}
	if !fits {
		for k, v := range a[:order] {
			a[k] = min(max((v+16)>>5, -32768), 32767) << 5
		}
	}
	for i := range 16 {
		if stable(a[:order]) {
			break
		}
		expand(a[:order], 65536-2<<i)
	}
	for k, v := range a[:order] {
		dst[k] = int32((v + 16) >> 5)
	}
}

// polynomial multiplies out the pairs of roots with the cosines c[0], c[2]
// and so on. The result is symmetric, and p gets the first half of it.
func polynomial(p *[10]int64, c []int64, pairs int) {
	p[0], p[1] = 1<<16, -c[0]
	for k := 1; k < pairs; k++ {
		x := c[2*k]
		p[k+1] = 2*p[k-1] - (x*p[k]+32768)>>16
		for j := k; j > 1; j-- {
			p[j] += p[j-2] - (x*p[j-1]+32768)>>16
		}
		p[1] -= (x*p[0] + 32768) >> 16
	}
}

// expand widens the bandwidth of a filter by the factor sc in Q16.
func expand(a []int64, sc int64) {
	f := sc
	for k := range a {
		a[k] = a[k] * f >> 16
		f = (sc*f + 32768) >> 16
	}
}

// stable reports whether the filter with the coefficients a in Q17 has a
// limited gain (section 4.2.7.5.8, with the change of RFC 8251, section 6).
func stable(a []int64) bool {
	var row [16]int64 // in Q24
	sum := int64(0)
	for k, v := range a {
		v = (v + 16) >> 5
		sum += v
		row[k] = v << 12
	}
	if sum > 4096 {
		return false
	}
	gain := int64(1 << 30)
	for k := len(a) - 1; k >= 0; k-- {
		if row[k] > 16773022 || row[k] < -16773022 {
			return false
		}
		rc := -row[k] << 7
		div := int64(1<<30) - rc*rc>>32
		gain = gain * div >> 32 << 2
		if gain < 107374 {
			return false
		}
		b1 := bits.Len64(uint64(div))
		b2 := b1 - 16
		inv := (1<<29 - 1) / (div >> (b2 + 1))
		rest := int64(1<<29) - div<<(15-b2)*inv>>16
		mul := inv<<16 + rest*inv>>13
		for i, j := 0, k-1; i <= j; i, j = i+1, j-1 {
			x, y := row[i], row[j]
			var ok1, ok2 bool
			row[i], ok1 = shrink(x, y, rc, mul, b1)
			row[j], ok2 = shrink(y, x, rc, mul, b1)
			if !ok1 || !ok2 {
				return false
			}
		}
	}
	return true
}

func shrink(x, y, rc, mul int64, b1 int) (v int64, ok bool) {
	num := x - (y*rc+1<<30)>>31
	num = min(max(num, math.MinInt32), math.MaxInt32)
	v = (num*mul + 1<<(b1-1)) >> b1
	return v, v == int64(int32(v))
}
