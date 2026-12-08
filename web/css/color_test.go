package css

import (
	"compress/gzip"
	"encoding/json"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var numberRE = regexp.MustCompile(`-?[0-9.]+(e[-+]?[0-9]+)?`)

// sameColorText compares serializations, allowing numbers to differ in
// the last digits: Chrome converts OKLab with Björn Ottosson's original
// sRGB matrices, while CSS Color 4 (and this package) goes through XYZ
// with slightly different coefficients.
func sameColorText(a, b string) bool {
	if a == b {
		return true
	}
	if numberRE.ReplaceAllString(a, "#") != numberRE.ReplaceAllString(b, "#") {
		return false
	}
	na, nb := numberRE.FindAllString(a, -1), numberRE.FindAllString(b, -1)
	for i := range na {
		x, _ := strconv.ParseFloat(na[i], 64)
		y, _ := strconv.ParseFloat(nb[i], 64)
		if math.Abs(x-y) > 5e-4+1e-3*math.Abs(y) {
			return false
		}
	}
	return true
}

// testdata/chrome-colors.json.gz holds [input, specified, computed,
// currentcolor] rows recorded from Chrome 158: the inputs of
// css-parsing-tests' color files plus color-mix(), relative colors,
// light-dark(), system colors and syntax edge cases. Specified and
// computed are the element.style and getComputedStyle serializations
// (null when Chrome rejects the input).
func TestColorsAgainstChrome(t *testing.T) {
	f, err := os.Open("testdata/chrome-colors.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var rows [][4]*string
	if err := json.NewDecoder(zr).Decode(&rows); err != nil {
		t.Fatal(err)
	}
	fails := 0
	for _, r := range rows {
		in := *r[0]
		if in == "-webkit-link" {
			continue // a Chrome extension
		}
		cv, err := ParseColorString(in)
		if r[1] == nil {
			if err == nil {
				fails++
				if fails < 40 {
					t.Errorf("%q: accepted as %q, Chrome rejects it", in, cv.String())
				}
			}
			continue
		}
		if err != nil {
			fails++
			if fails < 40 {
				t.Errorf("%q: rejected, Chrome gives %q", in, *r[1])
			}
			continue
		}
		cur, _ := ParseColorString(*r[3])
		ctx := &ColorContext{CurrentColor: cur.Resolve(nil)}
		if got := cv.String(); got != *r[1] {
			fails++
			if fails < 40 {
				t.Errorf("%q: specified %q, Chrome %q", in, got, *r[1])
			}
		}
		if got := cv.Resolve(ctx).String(); !sameColorText(got, *r[2]) && !knownColorDiff(in) {
			fails++
			if fails < 40 {
				t.Errorf("%q: computed %q, Chrome %q", in, got, *r[2])
			}
		}
	}
	if fails > 0 {
		t.Logf("%d of %d rows differ", fails, len(rows))
	}
}

// knownColorDiff reports inputs whose computed value differs from
// Chrome on purpose: Chrome encodes rec2020 with the BT.2020 camera
// curve, where CSS Color 4 now specifies gamma 2.4 (BT.1886); Chrome's
// a98-rgb matrices are rounded (it maps sRGB red to a98 green -0.0064,
// where the primaries are shared); and its OKLab matrices leave a
// little chroma on grays.
func knownColorDiff(in string) bool {
	return strings.Contains(in, "rec2020") || strings.Contains(in, "a98-rgb") ||
		strings.Contains(in, "oklch(0.5 0 none)") ||
		strings.Contains(in, "oklch(0.5 0.1 350), oklch(0.6 0.2 10)")
}

func TestColorConversionRoundTrips(t *testing.T) {
	samples := []Color{
		NewColor(SRGB, 0.2, 0.5, 0.9, 1), NewColor(DisplayP3, 0.9, 0.1, 0.3, 1),
		NewColor(Lab, 50, 40, -60, 1), NewColor(OKLCH, 0.7, 0.15, 120, 1),
		NewColor(HSL, 200, 60, 40, 1), NewColor(HWB, 30, 20, 10, 1),
		NewColor(ProPhotoRGB, 0.3, 0.6, 0.2, 1), NewColor(XYZD50, 0.3, 0.4, 0.2, 1),
	}
	for _, c := range samples {
		for s := ColorSpace(0); s < numColorSpaces; s++ {
			back := c.Convert(s).Convert(c.Space)
			for i := range c.C {
				if d := math.Abs(back.C[i] - c.C[i]); d > 1e-6*math.Max(1, math.Abs(c.C[i])) {
					t.Errorf("%v via %v: component %d %v, want %v", c, s, i, back.C[i], c.C[i])
				}
			}
		}
	}
	// sRGB red has the same primary in a98-rgb, so green and blue are 0.
	r := NewColor(SRGB, 1, 0, 0, 1).Convert(A98RGB)
	if math.Abs(r.C[1]) > 1e-6 || math.Abs(r.C[2]) > 1e-6 {
		t.Errorf("red in a98-rgb = %v", r)
	}
	// White is achromatic: a powerless (missing) hue in polar spaces.
	if w := NewColor(SRGB, 1, 1, 1, 1).Convert(OKLCH); !w.Missing(2) || math.Abs(w.C[0]-1) > 1e-6 {
		t.Errorf("white in oklch = %v", w)
	}
}

func TestGamutMapping(t *testing.T) {
	for _, c := range []Color{
		NewColor(OKLCH, 0.7, 0.4, 150, 1), NewColor(DisplayP3, 1, 0, 0, 1),
		NewColor(Lab, 60, 120, 80, 0.5), NewColor(Rec2020, 0, 1, 0, 1),
		NewColor(OKLCH, 0.98, 0.3, 100, 1), NewColor(OKLCH, 0.05, 0.3, 300, 1),
	} {
		m := c.ToGamut(SRGB)
		if m.Space != SRGB || !m.InGamut(SRGB) {
			t.Errorf("%v mapped to %v, not in sRGB", c, m)
		}
		if m.Alpha != c.Alpha {
			t.Errorf("%v: alpha changed to %v", c, m.Alpha)
		}
		// The CSS algorithm keeps lightness and hue close (it reduces
		// chroma, then clips within a just-noticeable difference).
		a, b := c.Convert(OKLCH), m.Convert(OKLCH)
		if math.Abs(a.C[0]-b.C[0]) > 0.03 {
			t.Errorf("%v: lightness %v -> %v", c, a.C[0], b.C[0])
		}
	}
	in := NewColor(SRGB, 0.2, 0.4, 0.6, 1)
	if m := in.ToGamut(SRGB); m.C != in.C {
		t.Errorf("in-gamut color changed: %v", m)
	}
	if m := NewColor(OKLCH, 1.2, 0.2, 30, 1).ToGamut(SRGB); math.Abs(m.C[0]-1) > 1e-6 || math.Abs(m.C[2]-1) > 1e-6 {
		t.Errorf("lightness above 1 maps to %v, want white", m)
	}
	r, g, b, a := NewColor(DisplayP3, 0, 1, 0, 1).RGBA()
	if a != 0xffff || r > 0xffff || g < 0xf000 || b > 0xffff {
		t.Errorf("RGBA of p3 green = %x %x %x %x", r, g, b, a)
	}
}

func TestColorResolveContext(t *testing.T) {
	cv, _ := ParseColorString("color-mix(in srgb, currentcolor 25%, light-dark(white, black))")
	ctx := &ColorContext{CurrentColor: RGB8(0, 0, 255, 255), Dark: true}
	if got := cv.Resolve(ctx).String(); got != "color(srgb 0 0 0.25)" {
		t.Errorf("dark resolve = %s", got)
	}
	ctx.Dark = false
	if got := cv.Resolve(ctx).String(); got != "color(srgb 0.75 0.75 1)" {
		t.Errorf("light resolve = %s", got)
	}
	if _, ok := cv.Absolute(); ok {
		t.Error("currentcolor mix reported as absolute")
	}
	sys, _ := ParseColorString("Canvas")
	if got := sys.Resolve(&ColorContext{Dark: true}).String(); got != "rgb(18, 18, 18)" {
		t.Errorf("dark canvas = %s", got)
	}
	own := &ColorContext{System: func(n string) (Color, bool) { return RGB8(1, 2, 3, 255), n == "canvas" }}
	if got := sys.Resolve(own).String(); got != "rgb(1, 2, 3)" {
		t.Errorf("custom canvas = %s", got)
	}
}

func FuzzParseColor(f *testing.F) {
	for _, s := range []string{"red", "#abc", "rgb(1 2 3 / 50%)", "color-mix(in lch longer hue, red, blue 30%)",
		"oklch(from red l c calc(h + 90))", "light-dark(red, blue)", "color(display-p3 1 0 0)", "hsl(none 50% 50%)"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		cv, err := ParseColorString(s)
		if err != nil {
			return
		}
		spec := cv.String()
		c := cv.Resolve(nil)
		_ = c.String()
		c.RGBA()
		// The specified serialization parses back to the same value.
		again, err := ParseColorString(spec)
		if err != nil {
			t.Fatalf("%q serialized as %q, which does not parse", s, spec)
		}
		if again.String() != spec {
			t.Fatalf("%q: %q reserializes as %q", s, spec, again.String())
		}
	})
}
