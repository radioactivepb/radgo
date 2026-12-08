package colorspace

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"math"
	"math/rand/v2"
	"os"
	"testing"
)

// TestParseAgainstBun compares Parse with Bun.color (lightningcss) over
// generated inputs (testdata/bun_colors.js). Colours outside sRGB are
// left out: Bun 1.4's lightningcss maps them with an older variant of
// the CSS gamut mapping; TestMapToGamut covers MapToGamut.
func TestParseAgainstBun(t *testing.T) {
	f, err := os.Open("testdata/bun.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var cases [][2]json.RawMessage
	if err := json.NewDecoder(zr).Decode(&cases); err != nil {
		t.Fatal(err)
	}
	bad, wide := 0, 0
	for _, c := range cases {
		var in string
		var want []int
		json.Unmarshal(c[0], &in)
		json.Unmarshal(c[1], &want)
		if want == nil {
			continue // Bun rejects some valid input (lab with a bare number for L)
		}
		got, err := Parse(in)
		if err != nil {
			t.Errorf("Parse(%q): %v", in, err)
			bad++
			continue
		}
		if !got.InGamut() {
			wide++
			continue
		}
		n := got.NRGBA()
		g := []int{int(n.R), int(n.G), int(n.B), int(n.A)}
		for i := range g {
			if d := g[i] - want[i]; d < -1 || d > 1 {
				if bad < 30 {
					t.Errorf("Parse(%q) = %v, Bun %v", in, g, want)
				}
				bad++
				break
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d differ", bad, len(cases))
	}
	t.Logf("%d cases, %d outside sRGB skipped", len(cases), wide)
}

func TestMapToGamut(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for i := 0; i < 5000; i++ {
		o := OKLCH{L: r.Float64(), C: r.Float64() * 0.4, H: r.Float64() * 360, Alpha: 1}
		c := o.RGB()
		m := c.MapToGamut()
		if !m.InGamut() {
			t.Fatalf("%+v mapped to %+v, out of gamut", o, m)
		}
		if c.InGamut() {
			if m != c {
				t.Fatalf("in-gamut %+v changed", c)
			}
			continue
		}
		// The result is within a just noticeable difference of the
		// origin with its chroma lowered: lightness and hue barely move.
		mo := m.OKLCH()
		ref := OKLCH{L: o.L, C: mo.C, H: o.H}.OKLab()
		ml := m.OKLab()
		if d := math.Sqrt((ml.L-ref.L)*(ml.L-ref.L) + (ml.A-ref.A)*(ml.A-ref.A) + (ml.B-ref.B)*(ml.B-ref.B)); d > 0.021 {
			t.Fatalf("%+v mapped to %+v, %v from the chroma-reduced origin", o, mo, d)
		}
		if mo.C > o.C+1e-6 {
			t.Fatalf("%+v: chroma grew to %v", o, mo.C)
		}
	}
	if w := (OKLCH{L: 1.2, C: 0.2, H: 40, Alpha: 0.5}).RGB().MapToGamut(); w != (RGB{1, 1, 1, 0.5}) {
		t.Errorf("too light: %+v", w)
	}
}

func TestParseErrors(t *testing.T) {
	for _, s := range []string{
		"", "#", "#12", "#12345", "#1234567", "#ggg", "rgb(1 2)", "rgb(1, 2 3)", "rgb(1 2 3 4)",
		"rgb(1, 2, 3 / 4)", "rgb(10%, 20, 30)", "hsl(120, 50, 50)", "hwb(1, 2%, 3%)",
		"rgb(none, 1, 2)", "rgb(1deg 2 3)", "hsl(10% 20% 30%)", "lab(1, 2, 3)", "rgb(1 2 3",
		"notacolour", "rgb(inf 2 3)", "rgb(0x10 2 3)", "rgb(1 2 3 / 4deg)", "rgb(/ 1 2 3)",
	} {
		if c, err := Parse(s); !errors.Is(err, ErrSyntax) {
			t.Errorf("Parse(%q) = %v, %v; want a syntax error", s, c, err)
		}
	}
	if _, err := Parse("currentColor"); !errors.Is(err, ErrCurrentColor) {
		t.Errorf("currentColor: %v", err)
	}
	for _, s := range []string{"RED", "Transparent", "RGB(1 2 3)", "  #abc  ", "lab(50 40 -20)", "hsl(120 50 50)"} {
		if _, err := Parse(s); err != nil {
			t.Errorf("Parse(%q): %v", s, err)
		}
	}
}

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func TestKnownValues(t *testing.T) {
	red := RGB{1, 0, 0, 1}
	// OKLab and CIE Lab of sRGB red, from CSS Color 4.
	if o := red.OKLab(); !near(o.L, 0.6279554, 1e-6) || !near(o.A, 0.2248631, 1e-6) || !near(o.B, 0.1258463, 1e-6) {
		t.Errorf("red OKLab = %+v", o)
	}
	if l := red.Lab(); !near(l.L, 54.2905, 1e-3) || !near(l.A, 80.8049, 1e-3) || !near(l.B, 69.891, 1e-3) {
		t.Errorf("red Lab = %+v", l)
	}
	white := RGB{1, 1, 1, 1}
	if o := white.OKLab(); !near(o.L, 1, 1e-6) || !near(o.A, 0, 1e-6) || !near(o.B, 0, 1e-6) {
		t.Errorf("white OKLab = %+v", o)
	}
	if l := white.Lab(); !near(l.L, 100, 1e-6) || !near(l.A, 0, 1e-4) || !near(l.B, 0, 1e-4) {
		t.Errorf("white Lab = %+v", l)
	}
	if h := (RGB{0, 0.5, 1, 1}).HSV(); !near(h.H, 210, 1e-9) || !near(h.S, 1, 1e-9) || !near(h.V, 1, 1e-9) {
		t.Errorf("HSV = %+v", h)
	}
	if c := Contrast(RGB{0, 0, 0, 1}, white); !near(c, 21, 1e-9) {
		t.Errorf("black/white contrast %v", c)
	}
}

func TestRoundTrips(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 20000; i++ {
		c := RGB{r.Float64(), r.Float64(), r.Float64(), r.Float64()}
		check := func(name string, back RGB) {
			if !near(back.R, c.R, 1e-9) || !near(back.G, c.G, 1e-9) || !near(back.B, c.B, 1e-9) || back.Alpha != c.Alpha {
				t.Fatalf("%s round trip of %+v gave %+v", name, [4]float64{c.R, c.G, c.B, c.Alpha}, [4]float64{back.R, back.G, back.B, back.Alpha})
			}
		}
		check("HSV", c.HSV().RGB())
		check("HSL", c.HSL().RGB())
		check("HWB", c.HWB().RGB())
		check("OKLab", c.OKLab().RGB())
		check("OKLCH", c.OKLCH().RGB())
		check("Lab", c.Lab().RGB())
		check("LCH", c.LCH().RGB())
		if p, err := Parse(c.Hex()); err != nil || p.NRGBA() != c.NRGBA() {
			t.Fatalf("Hex %s parsed as %v, %v", c.Hex(), p, err)
		}
	}
	// Out of gamut colours survive String.
	wide := OKLCH{0.7, 0.35, 150, 1}.RGB()
	if wide.InGamut() {
		t.Fatal("expected an out-of-gamut colour")
	}
	back, err := Parse(wide.String())
	if err != nil || !near(back.R, wide.R, 1e-3) || !near(back.G, wide.G, 1e-3) || !near(back.B, wide.B, 1e-3) {
		t.Errorf("String %q parsed as %+v, %v; want %+v", wide.String(), back, err, wide)
	}
}

func TestImageColor(t *testing.T) {
	var _ color.Color = RGB{}
	c := FromColor(color.NRGBA{10, 20, 30, 128})
	if c.NRGBA() != (color.NRGBA{10, 20, 30, 128}) {
		t.Errorf("FromColor round trip: %v", c.NRGBA())
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"#abc", "rgb(1 2 3 / 50%)", "hsl(1turn, 10%, 20%)", "oklch(0.5 0.1 none)", "lab(50% 40 -20)"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		c, err := Parse(s)
		if err != nil {
			return
		}
		_ = c.String()
		_ = c.NRGBA()
	})
}

func ExampleParse() {
	c, _ := Parse("hsl(210deg 100% 50% / 80%)")
	fmt.Println(c.Hex())
	o := c.OKLCH()
	fmt.Printf("L %.3f C %.3f H %.1f\n", o.L, o.C, o.H)
	// Output:
	// #0080ffcc
	// L 0.614 C 0.211 H 256.2
}

func ExampleHSV() {
	// A colour picker's saturation-value square at hue 120.
	c := HSV{H: 120, S: 0.5, V: 0.8, Alpha: 1}.RGB()
	fmt.Println(c.Hex())
	// Output: #66cc66
}

// TestHueRange checks that hues are in [0, 360): a tiny negative angle
// used to come out as exactly 360, and -360 as negative zero.
func TestHueRange(t *testing.T) {
	for _, h := range []float64{-1e-20, -1e-15, -360, -720, 360, 1e300, -1e300, math.NaN(), math.Inf(-1)} {
		if got := normHue(h); !(got >= 0 && got < 360) || math.Signbit(got) {
			t.Errorf("normHue(%g) = %g", h, got)
		}
	}
	c := RGB{1, 0, 1e-17, 1} // hue a hair below 360
	for name, h := range map[string]float64{"HSV": c.HSV().H, "HSL": c.HSL().H, "HWB": c.HWB().H, "OKLCH": RGB{0.5, 0.5, 0.5, 1}.OKLCH().H} {
		if !(h >= 0 && h < 360) {
			t.Errorf("%s hue = %g", name, h)
		}
	}
}

// TestOKLabWhite checks the neutral axis against the CSS Color 4 values:
// white is exactly L=1, a=b=0, greys have no chroma, and oklab(1 0 0)
// is #ffffff rather than a hair out of gamut.
func TestOKLabWhite(t *testing.T) {
	w := RGB{1, 1, 1, 1}.OKLab()
	if math.Abs(w.L-1) > 1e-12 || math.Abs(w.A) > 1e-12 || math.Abs(w.B) > 1e-12 {
		t.Errorf("white = %+v", w)
	}
	for _, s := range []string{"oklab(1 0 0)", "oklch(100% 0 0)"} {
		c := MustParse(s)
		if !c.InGamut() || c.String() != "#ffffff" {
			t.Errorf("%s = %v, InGamut %v", s, c, c.InGamut())
		}
	}
	// Reference values from CSS Color 4 / Color.js.
	for _, ref := range []struct {
		c       RGB
		l, a, b float64
	}{
		{RGB{1, 0, 0, 1}, 0.6279553606, 0.2248630684, 0.1258462985},
		{RGB{0, 1, 0, 1}, 0.8664396115, -0.2338875742, 0.1794984908},
		{RGB{0, 0, 1, 1}, 0.4520137184, -0.0324569842, -0.3115281477},
	} {
		o := ref.c.OKLab()
		if math.Abs(o.L-ref.l) > 1e-6 || math.Abs(o.A-ref.a) > 1e-6 || math.Abs(o.B-ref.b) > 1e-6 {
			t.Errorf("%v: got %+v, want %v %v %v", ref.c, o, ref.l, ref.a, ref.b)
		}
	}
}

// TestStringNaN checks that String always gives text Parse accepts, and
// that Parse never returns infinite or NaN channels.
func TestStringNaN(t *testing.T) {
	nan := math.NaN()
	for _, c := range []RGB{{nan, 0, 0, 1}, {0, 0, 0, nan}, {math.Inf(1), 0, 0, 1}, {1e300, 0, 0, 1}} {
		s := c.String()
		if _, err := Parse(s); err != nil {
			t.Errorf("%v: String() = %q does not parse: %v", c, s, err)
		}
	}
	for _, s := range []string{"oklch(0.5 1e300 20)", "lab(50 1e300 -1e300)", "lch(50 1e300 20)", "oklab(0.5 -1e300 1e300)", "lab(1e300 0 0)"} {
		c, err := Parse(s)
		if err != nil {
			t.Errorf("%s: %v", s, err)
			continue
		}
		for _, v := range []float64{c.R, c.G, c.B, c.Alpha} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Errorf("%s parsed to %v", s, c)
				break
			}
		}
		if _, err := Parse(c.String()); err != nil {
			t.Errorf("%s: String() = %q does not parse: %v", s, c.String(), err)
		}
	}
}
