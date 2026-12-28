package mdct

import (
	"math"
	"math/cmplx"
	"math/rand/v2"
	"testing"
)

// TestMDCT compares the transform with its definition.
func TestMDCT(t *testing.T) {
	s := rand.New(rand.NewPCG(1, 1))
	for n := 64; n <= 8192; n *= 2 {
		x := make([]float32, n/2)
		for i := range x {
			x[i] = s.Float32() - .5
		}
		y := make([]float32, n/2)
		New(n).Inverse(y, x)
		for i := 0; i < n/2; i += 1 + n/256 {
			want := 0.0
			for k, v := range x {
				want += float64(v) * math.Cos(2*math.Pi/float64(n)*(float64(i+n/4)+.5+float64(n)/4)*(float64(k)+.5))
			}
			if d := math.Abs(want - float64(y[i])); d > 1e-5 {
				t.Fatalf("size %d, value %d: %v, want %v", n, i, y[i], want)
			}
		}
	}
}

// TestFFT compares the transform with its definition.
func TestFFT(t *testing.T) {
	s := rand.New(rand.NewPCG(2, 1))
	for n := 4; n <= 256; n *= 2 {
		f := NewFFT(n)
		x, z := make([]Cpx, n), make([]Cpx, n)
		for i := range x {
			x[i] = Cpx{s.Float32() - .5, s.Float32() - .5}
			z[f.Order[i]] = x[i]
		}
		f.Run(z)
		for k := range z {
			var re, im float64
			for i, v := range x {
				w := cmplx.Exp(complex(0, -2*math.Pi*float64(i*k)/float64(n))) * complex(float64(v.Re), float64(v.Im))
				re, im = re+real(w), im+imag(w)
			}
			if d := math.Hypot(re-float64(z[k].Re), im-float64(z[k].Im)); d > 1e-5 {
				t.Fatalf("size %d, value %d: %v, want %v, %v", n, k, z[k], re, im)
			}
		}
	}
}
