// Package mdct has the transforms that media/vorbis, media/aac and media/ac3
// share: the inverse MDCT and, under it, a complex FFT of a power of two.
package mdct

import (
	"math"
	"math/bits"
)

// MDCT is the inverse transform of one block size n: from n/2 values x to
//
//	y[i] = sum over k of x[k] cos(2 pi/n (i + 1/2 + n/4) (k + 1/2)).
//
// The first half of y is odd around its middle and the second half even,
// so it gives only the n/2 values from n/4 on.
type MDCT struct {
	half int // n/2
	turn []Cpx
	fft  *FFT
	z    []Cpx
}

// Cpx is a complex number. The compiler does better with it than with
// complex64, whose product looks for NaNs.
type Cpx struct{ Re, Im float32 }

// Mul returns a times b.
func (a Cpx) Mul(b Cpx) Cpx {
	return Cpx{a.Re*b.Re - a.Im*b.Im, a.Re*b.Im + a.Im*b.Re}
}

// Root returns exp(-2 pi i x).
func Root(x float64) Cpx {
	s, c := math.Sincos(-2 * math.Pi * x)
	return Cpx{float32(c), float32(s)}
}

// New returns the transform of blocks of n values, a power of two from 16 on.
func New(n int) *MDCT {
	q := n / 4
	m := &MDCT{half: n / 2, turn: make([]Cpx, q), fft: NewFFT(q), z: make([]Cpx, q)}
	for i := range m.turn {
		m.turn[i] = Root((float64(i) + .125) / float64(n))
	}
	return m
}

// Inverse sets y, n/2 values, from as many in x. x and y may be the same.
//
// With u the DCT-IV of x, y is -u backwards. The DCT-IV takes an FFT of n/4
// points: pairs of values from both ends of x, turned before and after.
func (m *MDCT) Inverse(y, x []float32) {
	h := m.half
	x, y = x[:h], y[:h]
	z, order := m.z, m.fft.Order
	for i, t := range m.turn {
		z[order[i]] = Cpx{x[2*i], x[h-1-2*i]}.Mul(t)
	}
	m.fft.Run(z)
	for i, t := range m.turn {
		v := z[i].Mul(t)
		y[h-1-2*i] = -v.Re
		y[2*i] = v.Im
	}
}

// FFT is the transform y[k] = sum of x[n] exp(-2 pi i k n/size). It keeps no
// state, so several goroutines can use one.
type FFT struct {
	Order []uint16 // where Run wants each value: the index with its bits reversed
	roots []Cpx    // for each stage from size 8 on, one after the other
}

// NewFFT returns the transform of size values, a power of two from 4 to 32768.
func NewFFT(size int) *FFT {
	f := &FFT{Order: make([]uint16, size)}
	for i := range f.Order {
		f.Order[i] = bits.Reverse16(uint16(i)) >> (16 - (bits.Len(uint(size)) - 1))
	}
	for n := 8; n <= size; n *= 2 {
		for i := range n / 2 {
			f.roots = append(f.roots, Root(float64(i)/float64(n)))
		}
	}
	return f
}

// Run transforms z in place. Value n of the input has to be at Order[n].
func (f *FFT) Run(z []Cpx) {
	z = z[:len(f.Order)]
	roots := f.roots
	for i := 0; i+4 <= len(z); i += 4 {
		q := z[i : i+4 : i+4]
		a, b := Cpx{q[0].Re + q[1].Re, q[0].Im + q[1].Im}, Cpx{q[0].Re - q[1].Re, q[0].Im - q[1].Im}
		c, d := Cpx{q[2].Re + q[3].Re, q[2].Im + q[3].Im}, Cpx{q[2].Re - q[3].Re, q[2].Im - q[3].Im}
		q[0], q[2] = Cpx{a.Re + c.Re, a.Im + c.Im}, Cpx{a.Re - c.Re, a.Im - c.Im}
		q[1], q[3] = Cpx{b.Re + d.Im, b.Im - d.Re}, Cpx{b.Re - d.Im, b.Im + d.Re}
	}
	for h := 4; h < len(z); h *= 2 {
		butterflies(z, roots[:h])
		roots = roots[h:]
	}
}

// butterfliesGo is one stage of FFT.Run: it joins pairs of transforms of
// len(w) points, which is a power of two from 4 on, into transforms of
// twice as many. amd64 and arm64 do it with SIMD instructions that every
// such processor has (fft_amd64.s, fft_arm64.s), since most of the time of
// the inverse transform goes here.
func butterfliesGo(z, w []Cpx) {
	h := len(w)
	for i := 0; i+2*h <= len(z); i += 2 * h {
		lo, hi := z[i:i+h], z[i+h:i+2*h]
		lo, hi = lo[:len(w)], hi[:len(w)]
		for j, t := range w {
			a, b := lo[j], hi[j].Mul(t)
			lo[j] = Cpx{a.Re + b.Re, a.Im + b.Im}
			hi[j] = Cpx{a.Re - b.Re, a.Im - b.Im}
		}
	}
}
