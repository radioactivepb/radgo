package dsp

import (
	"math"
	"math/bits"
)

// fft is a fast Fourier transform of one size, a power of two: the
// iterative radix 2 method with decimation in time.
type fft struct {
	n        int
	cos, sin []float64 // for each stage of length m, m/2 factors at m/2-1
}

func newFFT(n int) *fft {
	f := &fft{n: n, cos: make([]float64, n-1), sin: make([]float64, n-1)}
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
	shift := 64 - bits.TrailingZeros(uint(n))
	for i := range n {
		if j := int(bits.Reverse64(uint64(i)) >> shift); j > i {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for half := 1; half < n; half *= 2 {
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
