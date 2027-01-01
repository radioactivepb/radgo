package dsp

import (
	"math"
	"math/bits"
)

// fft is a fast Fourier transform of one size, a power of two: the
// iterative radix 2 method with decimation in time.
type fft struct {
	n        int
	swap     []int32   // pairs of places that change over, for the bit order
	cos, sin []float64 // for each stage of length m, m/2 factors at m/2-1
}

func newFFT(n int) *fft {
	f := &fft{n: n, cos: make([]float64, n-1), sin: make([]float64, n-1)}
	shift := 64 - bits.TrailingZeros(uint(n))
	for i := range n {
		if j := int(bits.Reverse64(uint64(i)) >> shift); j > i {
			f.swap = append(f.swap, int32(i), int32(j))
		}
	}
	for half := 1; half < n; half *= 2 {
		for k := range half {
			s, c := math.Sincos(-math.Pi * float64(k) / float64(half))
			f.cos[half-1+k], f.sin[half-1+k] = c, s
		}
	}
	return f
}

// transform replaces re + i im, both of length n, with its discrete
// Fourier transform.
func (f *fft) transform(re, im []float64) {
	n := f.n
	re, im = re[:n], im[:n]
	for i := 0; i < len(f.swap); i += 2 {
		a, b := f.swap[i], f.swap[i+1]
		re[a], re[b] = re[b], re[a]
		im[a], im[b] = im[b], im[a]
	}
	// The first two stages as one, without multiplications: their
	// factors are 1 and -i.
	for at := 0; at+3 < n; at += 4 {
		r, m := re[at:at+4:at+4], im[at:at+4:at+4]
		ar, br, cr, dr := r[0]+r[1], r[0]-r[1], r[2]+r[3], r[2]-r[3]
		ai, bi, ci, di := m[0]+m[1], m[0]-m[1], m[2]+m[3], m[2]-m[3]
		r[0], r[1], r[2], r[3] = ar+cr, br+di, ar-cr, br-di
		m[0], m[1], m[2], m[3] = ai+ci, bi-dr, ai-ci, bi+dr
	}
	if n == 2 {
		re[0], re[1] = re[0]+re[1], re[0]-re[1]
		im[0], im[1] = im[0]+im[1], im[0]-im[1]
	}
	for half := 4; half < n; half *= 2 {
		cos := f.cos[half-1:][:half]
		sin := f.sin[half-1:][:half]
		for at := 0; at < n; at += 2 * half {
			ar, ai := re[at:][:half], im[at:][:half]
			br, bi := re[at+half:][:half], im[at+half:][:half]
			for k, c := range cos {
				s := sin[k]
				tr := br[k]*c - bi[k]*s
				ti := br[k]*s + bi[k]*c
				br[k], bi[k] = ar[k]-tr, ai[k]-ti
				ar[k], ai[k] = ar[k]+tr, ai[k]+ti
			}
		}
	}
}
