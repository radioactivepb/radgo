package codec

import (
	"math/rand/v2"
	"testing"
)

func TestAddDC(t *testing.T) {
	const stride = 40
	for _, n := range []int{4, 8, 16, 32} {
		for dc := int32(-300); dc <= 300; dc++ {
			var got, want [stride * 32]uint16
			for i := range got {
				got[i] = uint16(rand.N(256))
				want[i] = got[i]
				if i%stride < n && i/stride < n {
					want[i] = uint16(max(0, min(255, int32(got[i])+dc)))
				}
			}
			AddDC(got[:], stride, n, dc)
			if got != want {
				t.Fatalf("size %d, %+d: wrong samples", n, dc)
			}
		}
	}
}
