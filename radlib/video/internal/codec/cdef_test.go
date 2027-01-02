package codec

import (
	"math/rand/v2"
	"testing"
)

func TestCdefDirection(t *testing.T) {
	if !hasVectors {
		t.Skip("no vector code")
	}
	r := rand.New(rand.NewPCG(1, 2))
	for n := range 2000 {
		sh := uint(n % 3 * 2)
		stride := 8 + r.IntN(4)
		pix := make([]uint16, 7*stride+8)
		for i := range pix {
			pix[i] = uint16(r.IntN(256 << sh))
			if n&8 != 0 { // the largest sums
				pix[i] = uint16(r.IntN(2) * (256<<sh - 1))
			}
		}
		var got, want [8]int32
		cdefCosts(&got[0], &pix[0], 2*stride, int(sh))
		cdefCostsGo(&want, pix, stride, sh)
		if got != want {
			t.Fatalf("%d bits: %v, not %v", 8+sh, got, want)
		}
	}
}
