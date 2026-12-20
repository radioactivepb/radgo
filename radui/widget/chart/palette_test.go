package chart

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// linear converts an sRGB channel to linear light.
func linear(c uint8) float64 {
	v := float64(c) / 255
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

// oklab returns the OKLab coordinates of linear RGB r, g, b
// (Björn Ottosson, 2020).
func oklab(r, g, b float64) [3]float64 {
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	return [3]float64{
		0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
		1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
		0.0259040371*l + 0.7827717662*m - 0.8086757660*s,
	}
}

// deutan simulates deuteranopia on linear RGB (Viénot, Brettel and
// Mollon, 1999, the matrix as used by Machado et al. 2009 at full
// severity).
func deutan(r, g, b float64) (float64, float64, float64) {
	return 0.367322*r + 0.860646*g - 0.227968*b,
		0.280085*r + 0.672501*g + 0.047413*b,
		-0.011820*r + 0.042940*g + 0.968881*b
}

func clamp01(v float64) float64 { return max(0, min(1, v)) }

func deltaE(a, b [3]float64) float64 {
	return math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
}

func labOf(c gfx.Color, cvd bool) [3]float64 {
	r, g, b := linear(c.R), linear(c.G), linear(c.B)
	if cvd {
		r, g, b = deutan(r, g, b)
		r, g, b = clamp01(r), clamp01(g), clamp01(b)
	}
	return oklab(r, g, b)
}

// contrast is the WCAG 2 contrast ratio of a and b.
func contrast(a, b gfx.Color) float64 {
	lum := func(c gfx.Color) float64 { return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B) }
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// TestPaletteSeparation checks the default palettes: every colour has
// a 3:1 contrast with the window and field backgrounds (WCAG 2.1
// 1.4.11, non-text contrast), and neighbouring slots differ by an
// OKLab distance of at least 0.15 with normal vision and 0.10 under
// simulated deuteranopia. Measured on Dec 20, 2026: least contrast
// 3.77 (light) and 4.41 (dark); least adjacent distance 0.180, deutan
// 0.127 (light) and 0.224, deutan 0.131 (dark). Run with -v to see the
// numbers after a change.
func TestPaletteSeparation(t *testing.T) {
	for _, c := range []struct {
		name string
		p    Palette
		bg   widget.Palette
	}{{"light", LightPalette, widget.LightPalette}, {"dark", DarkPalette, widget.DarkPalette}} {
		minC, minD, minCVD := math.Inf(1), math.Inf(1), math.Inf(1)
		for i, col := range c.p {
			for _, bg := range []gfx.Color{c.bg.Window, c.bg.Field, c.bg.Surface} {
				r := contrast(col, bg)
				minC = min(minC, r)
				if r < 3 {
					t.Errorf("%s slot %d %v: contrast %.2f with %v, want 3", c.name, i, col, r, bg)
				}
			}
			next := c.p[(i+1)%len(c.p)]
			d := deltaE(labOf(col, false), labOf(next, false))
			dc := deltaE(labOf(col, true), labOf(next, true))
			minD, minCVD = min(minD, d), min(minCVD, dc)
			if d < 0.15 {
				t.Errorf("%s slots %d and %d: OKLab distance %.3f, want 0.15", c.name, i, (i+1)%8, d)
			}
			if dc < 0.10 {
				t.Errorf("%s slots %d and %d: deutan distance %.3f, want 0.10", c.name, i, (i+1)%8, dc)
			}
		}
		t.Logf("%s: least contrast %.2f, least adjacent distance %.3f, deutan %.3f", c.name, minC, minD, minCVD)
	}
	if LightPalette[0] != widget.LightPalette.Accent || DarkPalette[0] != widget.DarkPalette.Accent {
		t.Error("slot 0 is not the built-in accent")
	}
}
