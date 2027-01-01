package dsp

import (
	"math"
	"testing"
)

// kernels are dot and the other ways this processor can take, filled in by
// the test files of each architecture.
var kernels = map[string]func(a, b []float32) float32{"dot": dot, "go": dotGo}

// Every kernel gives the sum, at every length and alignment, and reads no
// further.
func TestDot(t *testing.T) {
	x, y := noise(1, 600, 1), noise(2, 600, 1)
	for name, f := range kernels {
		for n := 0; n <= 560; n += 4 {
			for off := range 5 {
				a, b := x[off:off+n:off+n], y[4-off:4-off+n:4-off+n]
				want, size := 0.0, 0.0
				for i := range a {
					want += float64(a[i]) * float64(b[i])
					size += math.Abs(float64(a[i]) * float64(b[i]))
				}
				if got := float64(f(a, b)); math.Abs(got-want) > 1e-6*size {
					t.Fatalf("%s, %d from %d: %v, want %v", name, n, off, got, want)
				}
			}
		}
	}
}

func BenchmarkDot(b *testing.B) {
	x, y := noise(1, 212, 1), noise(2, 212, 1)
	for name, f := range kernels {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				f(x, y)
			}
		})
	}
}
