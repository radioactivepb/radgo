package imghash

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/image/colorspace"
)

func imghashLoad(t testing.TB, name string) image.Image {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// imghashHalve box-filters m to half size, as a thumbnailer would.
func imghashHalve(m image.Image) *image.NRGBA {
	b := m.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx()/2, b.Dy()/2))
	for y := 0; y < b.Dy()/2; y++ {
		for x := 0; x < b.Dx()/2; x++ {
			var s [3]uint32
			for _, d := range [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
				c := color.NRGBAModel.Convert(m.At(b.Min.X+2*x+d[0], b.Min.Y+2*y+d[1])).(color.NRGBA)
				s[0] += uint32(c.R)
				s[1] += uint32(c.G)
				s[2] += uint32(c.B)
			}
			out.SetNRGBA(x, y, color.NRGBA{uint8(s[0] / 4), uint8(s[1] / 4), uint8(s[2] / 4), 255})
		}
	}
	return out
}

func imghashFill(w, h int, f func(x, y int) color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.SetNRGBA(x, y, f(x, y))
		}
	}
	return m
}

func TestHashSynthetic(t *testing.T) {
	grad := imghashFill(64, 48, func(x, y int) color.NRGBA { v := uint8(x * 4); return color.NRGBA{v, v, v, 255} })
	if h := DHash(grad); h != ^Hash(0) {
		t.Errorf("DHash(gradient) = %v, want all ones", h)
	}
	half := imghashFill(64, 48, func(x, y int) color.NRGBA {
		if x >= 32 {
			return color.NRGBA{255, 255, 255, 255}
		}
		return color.NRGBA{0, 0, 0, 255}
	})
	if h := AHash(half); h != 0x0f0f0f0f0f0f0f0f {
		t.Errorf("AHash(half) = %v", h)
	}
	if s := Hash(0xab).String(); s != "00000000000000ab" {
		t.Errorf("String = %q", s)
	}
	if d := Hash(0b1011).Distance(0b0001); d != 2 {
		t.Errorf("Distance = %d", d)
	}
	var empty image.NRGBA
	if AHash(&empty) != 0 || DHash(&empty) != 0 || PHash(&empty) != 0 {
		t.Error("empty image should hash to 0")
	}
	// Tiny images are enlarged, not rejected.
	one := imghashFill(1, 1, func(int, int) color.NRGBA { return color.NRGBA{9, 9, 9, 255} })
	_, _, _ = AHash(one), DHash(one), PHash(one)
}

func TestHashNearDuplicates(t *testing.T) {
	p1, p2 := imghashLoad(t, "pic1.png"), imghashLoad(t, "pic2.png")
	small := imghashHalve(p1)
	// The same picture as an RGBA image at an offset.
	moved := image.NewRGBA(image.Rect(10, 20, 10+p1.Bounds().Dx(), 20+p1.Bounds().Dy()))
	draw.Draw(moved, moved.Bounds(), p1, p1.Bounds().Min, draw.Src)
	for _, tc := range []struct {
		name string
		f    func(image.Image) Hash
		near int
	}{{"AHash", AHash, 4}, {"DHash", DHash, 6}, {"PHash", PHash, 6}} {
		h1 := tc.f(p1)
		if d := h1.Distance(tc.f(moved)); d != 0 {
			t.Errorf("%s: same pixels, distance %d", tc.name, d)
		}
		if d := h1.Distance(tc.f(small)); d > tc.near {
			t.Errorf("%s: halved copy distance %d > %d", tc.name, d, tc.near)
		}
		if d := h1.Distance(tc.f(p2)); d < 16 {
			t.Errorf("%s: different pictures distance only %d", tc.name, d)
		}
	}
}

// Published vectors from the BlurHash reference (see testdata/README.md).
func TestBlurHashReference(t *testing.T) {
	for _, tc := range []struct{ file, want string }{
		{"pic1.png", "LaJHjmVu8_~po#smR+a~xaoLWCRj"},
		{"pic2.png", "LlMF%n00%#MwS|WCWEM{R*bbWBbH"},
	} {
		m := imghashLoad(t, tc.file)
		got, err := EncodeBlurHash(m, 4, 3)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v; want %q", tc.file, got, err, tc.want)
		}
		// Same pixels through the generic and RGBA paths, at an offset.
		rgba := image.NewRGBA(image.Rect(-5, 7, -5+m.Bounds().Dx(), 7+m.Bounds().Dy()))
		draw.Draw(rgba, rgba.Bounds(), m, m.Bounds().Min, draw.Src)
		if got, _ := EncodeBlurHash(rgba, 4, 3); got != tc.want {
			t.Errorf("%s as RGBA: got %q", tc.file, got)
		}
	}
}

// imghashDecodeSpec decodes one pixel straight from the Algorithm.md
// description, as an independent check of DecodeBlurHash.
func imghashDecodeSpec(s string, w, h, px, py int, punch float64) [3]uint8 {
	idx := func(sub string) int {
		v := 0
		for _, c := range sub {
			v = v*83 + strings.IndexRune(base83, c)
		}
		return v
	}
	size := idx(s[:1])
	nx, ny := size%9+1, size/9+1
	maxAC := float64(idx(s[1:2])+1) / 166 * punch
	lin := func(v int) float64 {
		f := float64(v) / 255
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	var out [3]float64
	for j := 0; j < ny; j++ {
		for i := 0; i < nx; i++ {
			var c [3]float64
			if i == 0 && j == 0 {
				dc := idx(s[2:6])
				c = [3]float64{lin(dc >> 16), lin(dc >> 8 & 255), lin(dc & 255)}
			} else {
				n := j*nx + i
				v := idx(s[4+2*n : 6+2*n])
				for k, q := range []int{v / 361, v / 19 % 19, v % 19} {
					f := float64(q-9) / 9
					c[k] = math.Copysign(f*f, f) * maxAC
				}
			}
			basis := math.Cos(math.Pi*float64(px)*float64(i)/float64(w)) * math.Cos(math.Pi*float64(py)*float64(j)/float64(h))
			for k := range out {
				out[k] += c[k] * basis
			}
		}
	}
	var r [3]uint8
	for k, v := range out {
		r[k] = uint8(linearToSRGB(v))
	}
	return r
}

func TestBlurHashDecode(t *testing.T) {
	for _, s := range []string{"LaJHjmVu8_~po#smR+a~xaoLWCRj", "LlMF%n00%#MwS|WCWEM{R*bbWBbH", "LEHV6nWB2yk8pyo0adR*.7kCMdnj", "00TI:j"} {
		for _, punch := range []float64{1, 2.5} {
			const w, h = 21, 13
			m, err := DecodeBlurHash(s, w, h, punch)
			if err != nil {
				t.Fatal(s, err)
			}
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					want := imghashDecodeSpec(s, w, h, x, y, punch)
					c := m.NRGBAAt(x, y)
					if [3]uint8{c.R, c.G, c.B} != want || c.A != 255 {
						t.Fatalf("%s punch %v (%d,%d): got %v want %v", s, punch, x, y, c, want)
					}
				}
			}
		}
	}
	// Round trip: re-encoding a decoded placeholder gives back nearly the
	// same hash (the DC part, chars 2-6, exactly or almost).
	m, _ := DecodeBlurHash("LaJHjmVu8_~po#smR+a~xaoLWCRj", 64, 48, 1)
	got, _ := EncodeBlurHash(m, 4, 3)
	a1, _ := BlurHashAverage(got)
	a2, _ := BlurHashAverage("LaJHjmVu8_~po#smR+a~xaoLWCRj")
	if d := imghashColorDist(a1, a2); d > 3 {
		t.Errorf("round trip %q: average %v vs %v", got, a1, a2)
	}
}

func imghashColorDist(a, b color.NRGBA) int {
	abs := func(x int) int { return max(x, -x) }
	return max(abs(int(a.R)-int(b.R)), abs(int(a.G)-int(b.G)), abs(int(a.B)-int(b.B)))
}

func TestBlurHashShapesAndErrors(t *testing.T) {
	m := imghashFill(17, 11, func(x, y int) color.NRGBA { return color.NRGBA{uint8(x * 15), uint8(y * 23), 99, 255} })
	for nx := 1; nx <= 9; nx++ {
		for ny := 1; ny <= 9; ny++ {
			s, err := EncodeBlurHash(m, nx, ny)
			if err != nil || len(s) != 4+2*nx*ny {
				t.Fatalf("%dx%d: %q %v", nx, ny, s, err)
			}
			if _, err := DecodeBlurHash(s, 8, 8, 0); err != nil {
				t.Fatalf("%dx%d: decode %q: %v", nx, ny, s, err)
			}
		}
	}
	solid := imghashFill(5, 5, func(int, int) color.NRGBA { return color.NRGBA{200, 100, 50, 255} })
	s, _ := EncodeBlurHash(solid, 1, 1)
	if c, err := BlurHashAverage(s); err != nil || c != (color.NRGBA{200, 100, 50, 255}) {
		t.Errorf("solid 1x1 %q: %v %v", s, c, err)
	}
	for _, c := range [][2]int{{0, 1}, {1, 0}, {10, 3}, {3, 10}} {
		if _, err := EncodeBlurHash(m, c[0], c[1]); err != ErrComponents {
			t.Errorf("components %v: %v", c, err)
		}
	}
	if _, err := EncodeBlurHash(&image.NRGBA{}, 4, 3); err != ErrEmpty {
		t.Errorf("empty: %v", err)
	}
	for _, s := range []string{"", "00000", "LaJHjmVu8_~po#smR+a~xaoLWCR", "LaJHjmVu8_~po#smR+a~xaoLWCRjj", "LaJHjmVu8_~po#smR+a~xaoLWCR\"", "\xff0TI:j"} {
		if _, err := DecodeBlurHash(s, 4, 4, 1); err != ErrBlurHash {
			t.Errorf("DecodeBlurHash(%q): %v", s, err)
		}
		if _, err := BlurHashAverage(s); err != ErrBlurHash {
			t.Errorf("BlurHashAverage(%q): %v", s, err)
		}
	}
	if _, err := DecodeBlurHash("00TI:j", 0, 4, 1); err != ErrEmpty {
		t.Errorf("zero width: %v", err)
	}
	if _, err := DecodeBlurHash("00TI:j", 1<<16, 1<<16, 1); err != ErrTooLarge {
		t.Errorf("huge: %v", err)
	}
}

func FuzzDecodeBlurHash(f *testing.F) {
	f.Add("LaJHjmVu8_~po#smR+a~xaoLWCRj")
	f.Add("00TI:j")
	f.Fuzz(func(t *testing.T, s string) {
		m, err := DecodeBlurHash(s, 7, 5, 1)
		if err == nil && m.Bounds().Dx() != 7 {
			t.Fatal("bad size")
		}
	})
}

func TestPalette(t *testing.T) {
	red, green, blue := color.NRGBA{220, 30, 40, 255}, color.NRGBA{20, 160, 60, 255}, color.NRGBA{30, 50, 200, 255}
	// 50% red, 30% green, 20% blue, plus a transparent strip that is skipped.
	m := imghashFill(100, 12, func(x, y int) color.NRGBA {
		switch {
		case y >= 10:
			return color.NRGBA{255, 255, 0, 10}
		case x < 50:
			return red
		case x < 80:
			return green
		}
		return blue
	})
	p := Palette(m, 6)
	if len(p) != 3 {
		t.Fatalf("got %d swatches: %v", len(p), p)
	}
	for i, want := range []Swatch{{red, 0.5}, {green, 0.3}, {blue, 0.2}} {
		if p[i].Color != want.Color || math.Abs(p[i].Weight-want.Weight) > 1e-9 {
			t.Errorf("swatch %d = %v, want %v", i, p[i], want)
		}
	}
	if c, ok := Dominant(m); !ok || c != red {
		t.Errorf("Dominant = %v %v", c, ok)
	}
	if one := Palette(m, 1); len(one) != 1 || one[0].Weight != 1 {
		t.Errorf("Palette(1) = %v", one)
	}
	clear := imghashFill(4, 4, func(int, int) color.NRGBA { return color.NRGBA{1, 2, 3, 0} })
	if p := Palette(clear, 3); p != nil {
		t.Errorf("transparent: %v", p)
	}
	if _, ok := Dominant(&image.NRGBA{}); ok {
		t.Error("Dominant of empty image")
	}
	// Large image: sampled, still the right shares; many colours: n
	// swatches whose weights add to 1.
	big := imghashFill(1000, 600, func(x, y int) color.NRGBA {
		if x < 750 {
			return color.NRGBA{uint8(x), uint8(y), uint8(x ^ y), 255}
		}
		return blue
	})
	p = Palette(big, 8)
	var sum float64
	var blueW float64
	for _, s := range p {
		sum += s.Weight
		if s.Color == blue {
			blueW = s.Weight
		}
	}
	if len(p) != 8 || math.Abs(sum-1) > 1e-9 || math.Abs(blueW-0.25) > 0.01 {
		t.Errorf("big: %d swatches, sum %v, blue %v", len(p), sum, blueW)
	}
}

func TestAccent(t *testing.T) {
	yellow := []Swatch{{color.NRGBA{120, 120, 120, 255}, 0.7}, {color.NRGBA{250, 230, 60, 255}, 0.3}}
	for _, tc := range []struct {
		bg  color.Color
		min float64
	}{{color.White, 4.5}, {color.Black, 4.5}, {color.White, 0}, {color.NRGBA{250, 230, 60, 255}, 3}, {color.White, 7}} {
		a := Accent(yellow, tc.bg, tc.min)
		min := tc.min
		if min == 0 {
			min = 4.5
		}
		ac, bg := colorspace.FromColor(a), colorspace.FromColor(tc.bg)
		if c := colorspace.Contrast(ac, bg); c < min-0.05 {
			t.Errorf("bg %v min %v: accent %v contrast %.2f", tc.bg, tc.min, a, c)
		}
		if a.A != 255 {
			t.Errorf("accent not opaque: %v", a)
		}
	}
	// The vivid colour wins over the larger grey, and keeps its hue.
	a := colorspace.FromColor(Accent(yellow, color.White, 4.5)).OKLCH()
	y := colorspace.FromColor(yellow[1].Color).OKLCH()
	if math.Abs(a.H-y.H) > 15 || a.C < 0.03 {
		t.Errorf("accent %+v lost the hue of %+v", a, y)
	}
	// Already enough contrast: unchanged.
	navy := []Swatch{{color.NRGBA{20, 30, 120, 255}, 1}}
	if got := Accent(navy, color.White, 4.5); got != navy[0].Color {
		t.Errorf("navy changed to %v", got)
	}
	if got := Accent(nil, color.White, 21); got != (color.NRGBA{0, 0, 0, 255}) {
		t.Errorf("21:1 on white = %v", got)
	}
	if got := Accent(nil, color.Black, 21); got != (color.NRGBA{255, 255, 255, 255}) {
		t.Errorf("21:1 on black = %v", got)
	}
}

// Issue #521 review: a small vivid area in a large dull image keeps a
// swatch of its own (the volume phase of the median cut).
func TestPaletteSmallVivid(t *testing.T) {
	red := color.NRGBA{230, 20, 30, 255}
	m := imghashFill(200, 200, func(x, y int) color.NRGBA {
		if x >= 190 && y >= 190 {
			return red // 0.25%
		}
		return color.NRGBA{uint8(60 + x/2), uint8(60 + y/2), uint8(60 + (x+y)/4), 255}
	})
	p := Palette(m, 6)
	found := false
	for _, s := range p {
		if s.Color == red {
			found = true
		}
	}
	if !found {
		t.Errorf("no swatch for the small red patch: %v", p)
	}
}

// Accent weighs chroma by the square root of the share, so a small
// vivid colour beats a large dull one; on a dark background it tries
// lighter first.
func TestAccentWeightAndDirection(t *testing.T) {
	vivid := color.NRGBA{30, 90, 230, 255}
	pal := []Swatch{{color.NRGBA{140, 130, 110, 255}, 0.9}, {vivid, 0.1}}
	a := colorspace.FromColor(Accent(pal, color.White, 1)).OKLCH()
	if v := colorspace.FromColor(vivid).OKLCH(); math.Abs(a.H-v.H) > 5 {
		t.Errorf("accent hue %.0f, want the vivid colour's %.0f", a.H, v.H)
	}
	// A mid grey background (luminance about 0.15) that black and white
	// both reach 3:1 on, and a start just darker than it: lighter wins.
	bg := color.NRGBA{107, 107, 107, 255}
	got := colorspace.FromColor(Accent([]Swatch{{color.NRGBA{90, 95, 110, 255}, 1}}, bg, 3))
	if l := colorspace.FromColor(bg).Luminance(); got.Luminance() <= l {
		t.Errorf("accent on a dark background went darker: luminance %.3f, background %.3f", got.Luminance(), l)
	}
}

// punch 0, negative, NaN or +Inf decodes as punch 1.
func TestBlurHashDefaultPunch(t *testing.T) {
	const hash = "LEHV6nWB2yk8pyo0adR*.7kCMdnj"
	want, err := DecodeBlurHash(hash, 8, 6, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, punch := range []float64{0, -2, math.NaN(), math.Inf(1), math.Inf(-1)} {
		got, err := DecodeBlurHash(hash, 8, 6, punch)
		if err != nil || !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("punch %v: differs from punch 1 (%v)", punch, err)
		}
	}
	if got, _ := DecodeBlurHash(hash, 8, 6, 2); bytes.Equal(got.Pix, want.Pix) {
		t.Error("punch 2 changed nothing")
	}
}
