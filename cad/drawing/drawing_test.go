package drawing

import (
	"math"
	"testing"
)

func TestACIPalette(t *testing.T) {
	// Spot values from the AutoCAD palette.
	for _, tc := range []struct {
		i int
		c Color
	}{{1, Color{255, 0, 0}}, {10, Color{255, 0, 0}}, {11, Color{255, 127, 127}}, {12, Color{165, 0, 0}}, {13, Color{165, 82, 82}}, {20, Color{255, 63, 0}}, {21, Color{255, 159, 127}}, {30, Color{255, 127, 0}}, {250, Color{51, 51, 51}}, {255, Color{255, 255, 255}}} {
		if got := ACIColor(tc.i); got != tc.c {
			t.Errorf("ACIColor(%d) = %v, want %v", tc.i, got, tc.c)
		}
	}
	for i := 1; i < 256; i++ {
		if i == 7 || (i >= 10 && i%10 == 0) || i == 255 {
			continue // 7 is special; 10,20,... duplicate base hues; 255 is white
		}
		c := ACIColor(i)
		if c.R < 16 && c.G < 16 && c.B < 16 || c.R > 240 && c.G > 240 && c.B > 240 {
			continue
		}
		if got := NearestACI(c); ACIColor(got) != c {
			t.Errorf("NearestACI(ACIColor(%d)) = %d (%v)", i, got, ACIColor(got))
		}
	}
}

func TestNearestLineweight(t *testing.T) {
	for _, tc := range []struct {
		mm   float64
		want int
	}{{0, 5}, {0.25, 25}, {0.52, 53}, {5, 211}, {1e17, 211}, {1e300, 211}, {math.Inf(1), 211}} {
		if got := NearestLineweight(tc.mm); got != tc.want {
			t.Errorf("NearestLineweight(%g) = %d, want %d", tc.mm, got, tc.want)
		}
	}
}
