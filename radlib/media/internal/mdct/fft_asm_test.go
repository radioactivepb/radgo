//go:build amd64 || arm64

package mdct

import (
	"math"
	"math/rand/v2"
	"runtime"
	"testing"
)

// TestButterflies holds the SIMD stage of the FFT against the Go code: to
// the last bit on amd64, and on arm64, where the compiler joins
// multiplications and additions, up to rounding.
func TestButterflies(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 1))
	random := func(n int) []Cpx {
		x := make([]Cpx, n)
		for i := range x {
			x[i] = Cpx{rng.Float32()*2 - 1, rng.Float32()*2 - 1}
		}
		return x
	}
	same := func(a, b float32) bool {
		if runtime.GOARCH == "amd64" {
			return math.Float32bits(a) == math.Float32bits(b)
		}
		return math.Abs(float64(a-b)) <= 1e-6
	}
	for n := 8; n <= 2048; n *= 2 {
		for h := 4; h < n; h *= 2 {
			got, w := random(n+1), random(h) // one past the end stays
			want := append([]Cpx(nil), got...)
			butterflies(got[:n], w)
			butterfliesGo(want[:n], w)
			for i := range want {
				if !same(got[i].Re, want[i].Re) || !same(got[i].Im, want[i].Im) {
					t.Fatalf("%d points, %d roots: value %d is %v, not %v", n, h, i, got[i], want[i])
				}
			}
		}
	}
}
