package gfx

import (
	"math"
	"testing"
)

func TestBlurKernel(t *testing.T) {
	longest := 0
	for sigma := 0.001; sigma < 600; sigma *= 1.003 {
		scale, k := BlurKernel(sigma)
		if scale != 1 && scale != 2 && scale != 4 && scale != 8 || len(k)%2 != 1 {
			t.Fatalf("sigma %v: scale %d, %d weights", sigma, scale, len(k))
		}
		sum := 0.0
		for i, w := range k {
			sum += float64(w)
			if math.Abs(float64(w-k[len(k)-1-i])) > 1e-9 {
				t.Fatalf("sigma %v: not symmetric", sigma)
			}
		}
		if math.Abs(sum-1) > 1e-5 {
			t.Fatalf("sigma %v: the weights add up to %v", sigma, sum)
		}
		longest = max(longest, len(k))
	}
	// A backend pays for each of them.
	if longest > 191 {
		t.Errorf("%d weights", longest)
	}
	if _, k := BlurKernel(0); k != nil {
		t.Error("weights without a blur")
	}
	if _, k := BlurKernel(math.NaN()); k != nil {
		t.Error("weights for NaN")
	}
}

func TestSteps(t *testing.T) {
	f := Filter{Blur(0), Invert(1), Blur(4), DropShadow(Pt(2.5, -3.4), 6, Transparent), Sepia(math.NaN())}
	steps, reach := f.Steps()
	if len(steps) != 3 || steps[0].Matrix == nil || steps[1].Sigma != 4 || !steps[2].Shadow || steps[2].Sigma != 3 {
		t.Fatalf("%+v", steps)
	}
	if s := steps[2]; s.Offset.X != 3 || s.Offset.Y != -3 {
		t.Errorf("offset %v", s.Offset)
	}
	if want := steps[1].Pad + steps[2].Pad + 4; reach != want {
		t.Errorf("reach %d, want %d", reach, want)
	}
}
