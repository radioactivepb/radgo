//go:build amd64 || arm64

package mp3

import (
	"math"
	"math/rand/v2"
	"runtime"
	"testing"
)

// differs reports whether a kernel's sample is not the one the Go code
// computes: to the last bit on amd64, and on arm64, where the compiler
// joins multiplications and additions, up to the rounding of the largest
// term.
func differs(got, want float32) bool {
	if runtime.GOARCH == "amd64" {
		return math.Float32bits(got) != math.Float32bits(want)
	}
	return !(math.Abs(float64(got-want)) <= 2e-5)
}

func noise(rng *rand.Rand, x []float32) {
	for i := range x {
		x[i] = rng.Float32()*2 - 1
	}
}

func TestDCT32Slots(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 3))
	for range 100 {
		var x [granule]float32
		var got, want [32][33]float32
		noise(rng, x[:])
		for i := range got {
			noise(rng, got[i][:]) // what is not written stays
		}
		want = got
		dct32Slots(&x, &got)
		for i := range 18 {
			dct32((*[31*18 + 1]float32)(x[i:]), &want, 15+i)
		}
		for i := range want {
			for j := range want[i] {
				if differs(got[i][j], want[i][j]) {
					t.Fatalf("out[%d][%d] = %g, not %g", i, j, got[i][j], want[i][j])
				}
			}
		}
	}
}

func TestWindowSlots(t *testing.T) {
	rng := rand.New(rand.NewPCG(4, 4))
	for range 100 {
		var up, down [33]float32
		var w, v [16]float32
		var got, want [2 * (17*64 + 1)]float32
		noise(rng, up[:])
		noise(rng, down[:])
		noise(rng, w[:])
		noise(rng, v[:])
		noise(rng, got[:])
		want = got
		const second = 17*64 + 1
		windowSlots((*[17*64 + 1]float32)(got[:]), (*[17*64 + 1]float32)(got[second:]), &up, &down, &w, &v)
		windowRow((*[17*64 + 1]float32)(want[:]), (*[17*64 + 1]float32)(want[second:]), &up, &down, &w, &v)
		for i := range want {
			if differs(got[i], want[i]) {
				t.Fatalf("sample %d: %g, not %g", i, got[i], want[i])
			}
		}
	}
}
