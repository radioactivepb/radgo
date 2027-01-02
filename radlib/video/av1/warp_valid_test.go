package av1

import (
	"math/rand/v2"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/av1hdr"
)

// TestWarpValid compares what the hardware decoders are told about warps with
// what this package does.
func TestWarpValid(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	var n [2]int
	for range 200000 {
		var a [6]int
		var b [6]int32
		width := 1 << (6 + r.IntN(11))
		for i := range a {
			a[i] = r.IntN(2*width) - width
			if i == 2 || i == 5 {
				a[i] += 1 << 16
			}
			b[i] = int32(a[i])
		}
		if a[2] == 0 {
			continue
		}
		want, _, _, _, _ := setupShear(&a)
		if got := av1hdr.WarpValid(&b); got != want {
			t.Fatalf("%v: %v, not %v", a, got, want)
		}
		if want {
			n[1]++
		} else {
			n[0]++
		}
	}
	if min(n[0], n[1]) < 1000 {
		t.Errorf("%d that can't be warped and %d that can", n[0], n[1])
	}
}
