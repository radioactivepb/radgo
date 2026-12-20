package icc

import (
	"bufio"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func loadTest(t testing.TB, name string) *Profile {
	t.Helper()
	switch name {
	case "srgb":
		return SRGB()
	case "lab4":
		return lab4Profile
	}
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func floats(s string) []float64 {
	var v []float64
	for _, f := range strings.Fields(s) {
		x, _ := strconv.ParseFloat(f, 64)
		v = append(v, x)
	}
	return v
}

// TestGolden checks Float against LittleCMS output recorded in
// testdata/lcms.golden.txt (see testdata/gen_golden.py).
func TestGolden(t *testing.T) {
	f, err := os.Open("testdata/lcms.golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cache := map[string]*Transform{}
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		c := strings.Split(sc.Text(), "\t")
		intent, _ := strconv.Atoi(c[2])
		flags, _ := strconv.Atoi(c[3])
		key := strings.Join(c[:4], " ")
		tr, ok := cache[key]
		if !ok {
			var err error
			tr, err = NewTransform(loadTest(t, c[0]), loadTest(t, c[1]), Intent(intent), Flags(flags))
			if c[4] == "ERR" {
				if err == nil {
					t.Errorf("%s: LittleCMS refuses, we do not", key)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s: %v", key, err)
			}
			cache[key] = tr
		}
		in, want := floats(c[4]), floats(c[5])
		got := make([]float64, tr.DstChannels())
		tr.Float(got, in)
		for i := range got {
			w := want[i]
			if formatterInk(tr.DstSpace()) {
				w /= 100
			}
			scale := 1.0
			if tr.DstSpace() == SpaceLab {
				scale = 100
			}
			if d := math.Abs(got[i]-w) / scale / math.Max(1, math.Abs(w)/scale); d > 2e-4 {
				t.Errorf("%s %v: got %v, want %v", key, in, got, want)
				break
			}
		}
		n++
	}
	if n < 1000 {
		t.Fatalf("only %d golden values", n)
	}
}

func TestParseErrors(t *testing.T) {
	good, _ := os.ReadFile("testdata/sRGB-v4.icc")
	for name, b := range map[string][]byte{
		"empty":     nil,
		"short":     good[:100],
		"not icc":   append([]byte("x"), good[1:]...),
		"directory": good[:140],
	} {
		if name == "not icc" {
			b = append([]byte(nil), good...)
			copy(b[36:], "nope")
		}
		if _, err := Parse(b); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	v5 := append([]byte(nil), good...)
	v5[8] = 5
	if _, err := Parse(v5); err == nil {
		t.Error("version 5: no error")
	}
	many := append([]byte(nil), good...)
	many[128], many[129], many[130], many[131] = 0, 0, 0, 101
	if _, err := Parse(many); err == nil {
		t.Error("101 tags: no error")
	}
	p, err := Parse(good)
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != 0x04200000 || p.Class != ClassDisplay || p.ColorSpace != SpaceRGB || p.PCS != SpaceXYZ {
		t.Errorf("header: %#x %v %v %v", p.Version, p.Class, p.ColorSpace, p.PCS)
	}
	if !p.IsMatrixShaper() || p.Description == "" {
		t.Errorf("matrix shaper %v, description %q", p.IsMatrixShaper(), p.Description)
	}
}

func TestSRGBRoundTrip(t *testing.T) {
	tr, err := NewTransform(SRGB(), loadTest(t, "sRGB-v4.icc"), Perceptual, 0)
	if err != nil {
		t.Fatal(err)
	}
	src := make([]byte, 256*3)
	for i := range src {
		src[i] = byte(i / 3)
	}
	dst := make([]byte, len(src))
	tr.Bytes(dst, src)
	for i := range src {
		if d := int(dst[i]) - int(src[i]); d < -1 || d > 1 {
			t.Fatalf("grey %d -> %d", src[i], dst[i])
		}
	}
}

func TestImage(t *testing.T) {
	adobe := loadTest(t, "AdobeCompat-v2.icc")
	tr, err := NewTransform(adobe, SRGB(), Perceptual, 0)
	if err != nil {
		t.Fatal(err)
	}
	r := image.Rect(3, 5, 40, 29)
	nrgba := image.NewNRGBA(r)
	for i := range nrgba.Pix {
		nrgba.Pix[i] = byte(i * 37)
	}
	want := func(c color.NRGBA) color.NRGBA {
		out := make([]byte, 3)
		tr.Bytes(out, []byte{c.R, c.G, c.B})
		return color.NRGBA{out[0], out[1], out[2], c.A}
	}
	got, err := tr.Image(nrgba)
	if err != nil {
		t.Fatal(err)
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if g, w := got.At(x, y), want(nrgba.NRGBAAt(x, y)); g != w {
				t.Fatalf("NRGBA at %d,%d: %v want %v", x, y, g, w)
			}
		}
	}
	// Premultiplied input gives the same colours, give or take rounding.
	rgba := image.NewRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			rgba.Set(x, y, nrgba.NRGBAAt(x, y))
		}
	}
	got2, _ := tr.Image(rgba)
	if _, ok := got2.(*image.NRGBA); !ok {
		t.Fatalf("RGBA gave %T", got2)
	}
	// Palette images keep their pixels.
	pal := image.NewPaletted(r, color.Palette{color.NRGBA{10, 200, 30, 255}, color.NRGBA{200, 20, 90, 128}})
	pal.Pix[7] = 1
	got3, err := tr.Image(pal)
	if err != nil {
		t.Fatal(err)
	}
	p3 := got3.(*image.Paletted)
	if p3.Pix[7] != 1 || p3.Palette[1] != want(color.NRGBA{200, 20, 90, 128}) {
		t.Errorf("paletted: %v", p3.Palette)
	}
	// 16-bit stays 16-bit.
	n64 := image.NewNRGBA64(r)
	n64.SetNRGBA64(4, 6, color.NRGBA64{0x8000, 0x4000, 0xffff, 0xffff})
	got4, _ := tr.Image(n64)
	if _, ok := got4.(*image.NRGBA64); !ok {
		t.Fatalf("NRGBA64 gave %T", got4)
	}
	f := make([]float64, 3)
	tr.Float(f, []float64{0x8000 / 65535.0, 0x4000 / 65535.0, 1})
	c := got4.(*image.NRGBA64).NRGBA64At(4, 6)
	for i, v := range []uint16{c.R, c.G, c.B} {
		if w := saturateWord(clamp01(f[i]) * 65535); int(v)-int(w) > 8 || int(w)-int(v) > 8 {
			t.Errorf("16-bit channel %d: %d want %d", i, v, w)
		}
	}
	// Grey and CMYK sources.
	grey, _ := NewTransform(loadTest(t, "sGrey-v4.icc"), SRGB(), Perceptual, 0)
	g := image.NewGray(r)
	g.Pix[0] = 128
	out, err := grey.Image(g)
	if err != nil {
		t.Fatal(err)
	}
	if c := out.(*image.NRGBA).NRGBAAt(r.Min.X, r.Min.Y); c.R != c.G || c.G != c.B || c.A != 255 {
		t.Errorf("grey: %v", c)
	}
	cmyk, _ := NewTransform(loadTest(t, "CGATS001Compat-v2-micro.icc"), SRGB(), Perceptual, 0)
	ci := image.NewCMYK(r)
	out, err = cmyk.Image(ci)
	if err != nil {
		t.Fatal(err)
	}
	if c := out.(*image.NRGBA).NRGBAAt(r.Min.X, r.Min.Y); c.R < 240 || c.G < 240 || c.B < 240 {
		t.Errorf("CMYK paper white: %v", c)
	}
	if _, err := cmyk.Image(nrgba); err == nil {
		t.Error("CMYK transform took an NRGBA image")
	}
}

func TestToSRGB(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	if out, err := ToSRGB(img, nil); err != nil || out != image.Image(img) {
		t.Errorf("no profile: %v %v", out, err)
	}
	b, _ := os.ReadFile("testdata/DisplayP3-v4.icc")
	img.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})
	out, err := ToSRGB(img, b)
	if err != nil {
		t.Fatal(err)
	}
	// Display P3 red is outside sRGB: it clips to pure red with a
	// little green and blue clipped to 0.
	if c := out.(*image.NRGBA).NRGBAAt(0, 0); c.R != 255 || c.G != 0 || c.B != 0 {
		t.Errorf("P3 red: %v", c)
	}
	img.SetNRGBA(1, 0, color.NRGBA{200, 150, 100, 255})
	out, _ = ToSRGB(img, b)
	if c := out.(*image.NRGBA).NRGBAAt(1, 0); c == (color.NRGBA{200, 150, 100, 255}) {
		t.Errorf("P3 colour unchanged: %v", c)
	}
}

func FuzzParse(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.icc")
	for _, fn := range files {
		b, _ := os.ReadFile(fn)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := Parse(b)
		if err != nil {
			return
		}
		for _, pair := range [][2]*Profile{{p, SRGB()}, {SRGB(), p}, {p, p}} {
			for intent := Intent(0); intent < 4; intent++ {
				tr, err := NewTransform(pair[0], pair[1], intent, BlackPointCompensation)
				if err != nil {
					continue
				}
				in := make([]float64, 4*tr.SrcChannels())
				for i := range in {
					in[i] = float64(i%3) / 2
				}
				out := make([]float64, 4*tr.DstChannels())
				tr.Float(out, in)
				src := make([]byte, 4*tr.SrcChannels())
				for i := range src {
					src[i] = byte(i * 91)
				}
				tr.Bytes(make([]byte, 4*tr.DstChannels()), src)
			}
		}
	})
}

func TestWordsBeforeBytes(t *testing.T) {
	tr, err := NewTransform(loadTest(t, "ProPhoto-v4.icc"), SRGB(), Perceptual, 0)
	if err != nil {
		t.Fatal(err)
	}
	w := make([]uint16, 3)
	tr.Words(w, []uint16{0x8000, 0x8000, 0x8000})
	b := make([]byte, 3)
	tr.Bytes(b, []byte{128, 128, 128})
	for i := range b {
		if d := int(b[i]) - int(w[i]>>8); d < -1 || d > 1 {
			t.Errorf("channel %d: 8-bit %d, 16-bit %d", i, b[i], w[i])
		}
	}
}
