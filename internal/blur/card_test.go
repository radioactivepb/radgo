package blur

import (
	"math"
	"testing"
)

// variance is that of a kernel about its middle.
func variance(k []float32) (v float64) {
	for i, w := range k {
		x := float64(i - len(k)/2)
		v += x * x * float64(w)
	}
	return v
}

// A card's kernel is as wide as what gfx does, and short enough to pay for
// at every pixel.
func TestKernel(t *testing.T) {
	longest := 0
	for sigma := 0.001; sigma < 600; sigma *= 1.003 {
		for _, mask := range []bool{false, true} {
			f, k := Kernel(sigma, mask)
			if f != 1 && f != 2 && f != 4 && f != 8 || len(k)%2 != 1 {
				t.Fatalf("sigma %v: scale %d, %d weights", sigma, f, len(k))
			}
			sum := 0.0
			for i, w := range k {
				sum += float64(w)
				if w < 0 || math.Abs(float64(w-k[len(k)-1-i])) > 1e-9 {
					t.Fatalf("sigma %v: weight %d is %v", sigma, i, w)
				}
			}
			if math.Abs(sum-1) > 1e-5 {
				t.Fatalf("sigma %v: the weights add up to %v", sigma, sum)
			}
			longest = max(longest, len(k))
			// The CPU's blur of full size, or of blocks for pixels.
			g, p, _ := Shrunk(sigma)
			if mask {
				p, _ = New(sigma)
				g = 1
			}
			want := variance(p.Weights())
			if g > 1 {
				want = float64(g*g)*want + blockVar(g)
			}
			got := variance(k)
			if f > 1 {
				got = float64(f*f)*got + blockVar(f)
			}
			if math.Abs(got-want) > 1e-5*want+1e-9 {
				t.Fatalf("sigma %v, mask %v: variance %v, gfx has %v", sigma, mask, got, want)
			}
		}
	}
	if longest > 199 {
		t.Errorf("%d weights", longest)
	}
	for _, sigma := range []float64{0, -1, 1e-200, math.NaN()} {
		if _, k := Kernel(sigma, false); k != nil {
			t.Errorf("weights for sigma %v", sigma)
		}
		if _, _, ok := Shrunk(sigma); ok {
			t.Errorf("a plan for sigma %v", sigma)
		}
	}
}
