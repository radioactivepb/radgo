package colorspace

import (
	"math"
	"testing"
)

// Regression test for #270: a huge finite hue overflowed to Inf when
// converted from turn/rad, and lch/oklch then returned NaN with a nil error.
func TestParseHugeHueFinite(t *testing.T) {
	for _, s := range []string{
		"hsl(1e308turn 50% 50%)", "hsl(1e308rad 50% 50%)", "hwb(1e308turn 10% 10%)",
		"lch(50 50 1e308turn)", "oklch(0.5 0.1 1e308rad)", "lch(50 50 1e308grad)",
		"hsl(1e300 50% 50%)", "hsl(1e300deg, 50%, 50%)",
	} {
		c, err := Parse(s)
		if err != nil {
			continue
		}
		for _, v := range []float64{c.R, c.G, c.B, c.Alpha} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Errorf("Parse(%q) = %+v, want finite channels", s, c)
				break
			}
		}
	}
}

// Regression test for #271: c|0x20 mapped control bytes 0x10-0x19 onto
// '0'-'9', so "#\x11\x11\x11" parsed as black.
func TestParseHexRejectsControlBytes(t *testing.T) {
	for _, s := range []string{"#\x11\x11\x11", "#\x10\x10\x10\x10\x10\x10", "#12\x1a", "#\x19\x19\x19\x19"} {
		if c, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) = %v, want an error", s, c)
		}
	}
	for _, s := range []string{"#09aF", "#A0b1C2", "#fFfFfFfF"} {
		if _, err := Parse(s); err != nil {
			t.Errorf("Parse(%q): %v", s, err)
		}
	}
}
