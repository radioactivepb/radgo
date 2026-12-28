//go:build amd64 || arm64

package opus

import (
	"math"
	"math/rand/v2"
	"runtime"
	"testing"
)

// TestButterflies holds the SIMD stages of the FFT against the Go code, for
// every radix and size that a stage can have: to the last bit on amd64, and
// on arm64, where the compiler joins multiplications and additions, up to
// rounding.
func TestButterflies(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 1))
	random := func(n int) []complex64 {
		x := make([]complex64, n)
		for i := range x {
			x[i] = complex(rng.Float32()*2-1, rng.Float32()*2-1)
		}
		return x
	}
	same := func(a, b float32) bool {
		if runtime.GOARCH == "amd64" {
			return math.Float32bits(a) == math.Float32bits(b)
		}
		return math.Abs(float64(a-b)) <= 5e-6
	}
	for radix := 2; radix <= 5; radix++ {
		for _, done := range []int{4, 8, 16, 20, 60, 80, 240} {
			for _, left := range []int{1, 2, 3, 6, 30} {
				n := radix * done * left
				x, turn := random(n), random((radix-1)*left)
				got := random(n + 1) // one past the end stays
				want := append([]complex64(nil), got...)
				butterflies(got, x, turn, radix, done, left)
				butterfliesGo(want, x, turn, radix, done, left)
				for i := range want {
					if !same(real(got[i]), real(want[i])) || !same(imag(got[i]), imag(want[i])) {
						t.Fatalf("radix %d, done %d, left %d: value %d is %v, not %v",
							radix, done, left, i, got[i], want[i])
					}
				}
			}
		}
	}
}
