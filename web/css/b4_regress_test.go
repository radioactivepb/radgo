package css

import (
	"math"
	"testing"
)

func resolveColor(t *testing.T, s string) Color {
	t.Helper()
	cv, err := ParseColorString(s)
	if err != nil {
		t.Fatalf("ParseColorString(%q): %v", s, err)
	}
	return cv.Resolve(&ColorContext{})
}

// A math function that produces NaN in a color component is censored to
// 0 (CSS Values 4, 10.12), but component() returns the NaN as is, and a
// NaN component means "none" (missing). color-mix() then takes the other
// color's value for it.
func TestB4ColorCalcNaNIsNotNone(t *testing.T) {
	for _, c := range [][2]string{
		{"oklch(calc(NaN) 0.1 0)", "oklch(0 0.1 0)"},
		{"color-mix(in oklch, oklch(calc(NaN) 0.1 0), white)", "color-mix(in oklch, oklch(0 0.1 0), white)"},
		{"color-mix(in hsl, hsl(calc(NaN) 50% 50%), hsl(120 50% 50%))", "color-mix(in hsl, hsl(0 50% 50%), hsl(120 50% 50%))"},
		{"lab(50 calc(NaN) 10)", "lab(50 0 10)"},
	} {
		got, want := resolveColor(t, c[0]), resolveColor(t, c[1])
		if got.String() != want.String() {
			t.Errorf("%s = %s, want %s (as %s)", c[0], got, want, c[1])
		}
	}
}

// Gamut mapping a color whose components overflow when converted (huge
// chroma, calc(infinity)) gives NaN sRGB components: SRGB documents
// components in [0, 1].
func TestB4ColorGamutMapNaN(t *testing.T) {
	for _, s := range []string{
		"oklch(0.5 1e300 0)",
		"color(display-p3 calc(infinity) 0 0)",
		"color(display-p3 1e300 0 0)",
	} {
		r, g, b, _ := resolveColor(t, s).SRGB()
		for _, v := range []float64{r, g, b} {
			if math.IsNaN(v) || v < 0 || v > 1 {
				t.Errorf("%s: SRGB() = %v %v %v, want components in [0, 1]", s, r, g, b)
				break
			}
		}
	}
}
