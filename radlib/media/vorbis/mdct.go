package vorbis

import (
	"math"
	"math/bits"
)

// mdct is the inverse transform of one block size n: from n/2 values x to
//
//	y[i] = sum over k of x[k] cos(2 pi/n (i + 1/2 + n/4) (k + 1/2)).
//
// The first half of y is odd around its middle and the second half even,
// so it gives only the n/2 values from n/4 on.
type mdct struct {
	half  int // n/2
	turn  []cpx
	roots []cpx // for each stage of the FFT from size 8 on, one after the other
	order []uint16
	z     []cpx
}

type cpx struct{ re, im float32 }

func (a cpx) mul(b cpx) cpx {
	return cpx{a.re*b.re - a.im*b.im, a.re*b.im + a.im*b.re}
}

// root returns exp(-2 pi i x).
func root(x float64) cpx {
	s, c := math.Sincos(-2 * math.Pi * x)
	return cpx{float32(c), float32(s)}
}

func newMDCT(n int) *mdct {
	m := &mdct{half: n / 2}
	q := n / 4
	m.turn = make([]cpx, q)
	m.order = make([]uint16, q)
	m.z = make([]cpx, q)
	for i := range m.turn {
		m.turn[i] = root((float64(i) + .125) / float64(n))
		m.order[i] = uint16(bits.Reverse16(uint16(i)) >> (16 - (bits.Len(uint(q)) - 1)))
	}
	for size := 8; size <= q; size *= 2 {
		for i := range size / 2 {
			m.roots = append(m.roots, root(float64(i)/float64(size)))
		}
	}
	return m
}

// inverse sets y, n/2 values, from as many in x. x and y may be the same.
//
// With u the DCT-IV of x, y is -u backwards. The DCT-IV takes an FFT of n/4
// points: pairs of values from both ends of x, turned before and after.
func (m *mdct) inverse(y, x []float32) {
	h := m.half
	x, y = x[:h], y[:h]
	z := m.z
	for i, t := range m.turn {
		z[m.order[i]] = cpx{x[2*i], x[h-1-2*i]}.mul(t)
	}
	fft(z, m.roots)
	for i, t := range m.turn {
		v := z[i].mul(t)
		y[h-1-2*i] = -v.re
		y[2*i] = v.im
	}
}

// fft transforms z in place. Its values must be in the order of their
// reversed bits, and there must be at least 4.
func fft(z, roots []cpx) {
	for i := 0; i+4 <= len(z); i += 4 {
		q := z[i : i+4 : i+4]
		a, b := cpx{q[0].re + q[1].re, q[0].im + q[1].im}, cpx{q[0].re - q[1].re, q[0].im - q[1].im}
		c, d := cpx{q[2].re + q[3].re, q[2].im + q[3].im}, cpx{q[2].re - q[3].re, q[2].im - q[3].im}
		q[0], q[2] = cpx{a.re + c.re, a.im + c.im}, cpx{a.re - c.re, a.im - c.im}
		q[1], q[3] = cpx{b.re + d.im, b.im - d.re}, cpx{b.re - d.im, b.im + d.re}
	}
	for h := 4; h < len(z); h *= 2 {
		butterflies(z, roots[:h])
		roots = roots[h:]
	}
}

// butterfliesGo is one stage of fft: it joins pairs of transforms of
// len(w) points, which is a power of two from 4 on, into transforms of
// twice as many. amd64 and arm64 do it with SIMD instructions that every
// such processor has (fft_amd64.s, fft_arm64.s), since most of the time of
// the inverse transform goes here.
func butterfliesGo(z, w []cpx) {
	h := len(w)
	for i := 0; i+2*h <= len(z); i += 2 * h {
		lo, hi := z[i:i+h], z[i+h:i+2*h]
		lo, hi = lo[:len(w)], hi[:len(w)]
		for j, t := range w {
			a, b := lo[j], hi[j].mul(t)
			lo[j] = cpx{a.re + b.re, a.im + b.im}
			hi[j] = cpx{a.re - b.re, a.im - b.im}
		}
	}
}

// slope is the rising half of the window of a block of n values
// (section 4.3.1). The falling half is the same backwards.
func slope(n int) []float32 {
	w := make([]float32, n/2)
	for i := range w {
		s := math.Sin((float64(i) + .5) / float64(n) * math.Pi)
		w[i] = float32(math.Sin(math.Pi / 2 * s * s))
	}
	return w
}
