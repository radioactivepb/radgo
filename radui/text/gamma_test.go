package text

import (
	"bytes"
	"flag"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"runtime"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radui/gfx"
)

var updateGamma = flag.Bool("update-gamma", false, "rewrite the golden images in testdata/gamma")

const sample = "Illuminating hamburgefonts 0123"

// setPlainLight sets plainLightText for the length of the test, so that
// it checks the same on every system.
func setPlainLight(t *testing.T, on bool) {
	t.Helper()
	old := plainLightText
	plainLightText = on
	t.Cleanup(func() { plainLightText = old })
}

// drawOn draws sample at size px with r, fg on bg, at scale.
func drawOn(r *Renderer, f *Font, size, scale float64, fg, bg gfx.Color) *gfx.Surface {
	s := gfx.NewSurface(int(260*scale), int(24*scale))
	s.Clear(bg)
	s.SetTransform(gfx.Scale(scale, scale))
	r.DrawString(s, NewFace(size, f), sample, 4, 17, fg)
	return s
}

// linearInk sums, over the surface, how far each pixel's light is from
// the background's toward the text's, in linear light (the gamma model
// of gamma.go), in units of fully covered pixels.
func linearInk(s *gfx.Surface, fg, bg uint8) float64 {
	lin := func(v uint8) float64 { return math.Pow(float64(v)/255, textGamma) }
	lf, lb := lin(fg), lin(bg)
	sum := 0.0
	for y := 0; y < s.H; y++ {
		for x := 0; x < s.W; x++ {
			sum += (lin(s.Pix[y*s.Stride+x*4+1]) - lb) / (lf - lb)
		}
	}
	return sum
}

// TestGammaStemsMatch is the issue's check: dark text on light and light
// text on dark must put out the same light (stem weight); with plain
// sRGB blending (NoGamma) they do not.
func TestGammaStemsMatch(t *testing.T) {
	dv, inter := testFonts(t)
	black, white := gfx.RGB(0, 0, 0), gfx.RGB(255, 255, 255)
	for _, f := range []*Font{dv, inter} {
		for _, size := range []float64{11, 13, 20} {
			ratio := func(noGamma bool) float64 {
				r := &Renderer{NoGamma: noGamma, NoStemDarkening: true}
				dark := linearInk(drawOn(r, f, size, 1, black, white), 0, 255)
				light := linearInk(drawOn(r, f, size, 1, white, black), 255, 0)
				return light / dark
			}
			if q := ratio(false); math.Abs(q-1) > 0.02 {
				t.Errorf("%s %v px: light/dark ink %.3f with gamma, want 1 ± 0.02", f.Family(), size, q)
			}
			if q := ratio(true); q > 0.8 {
				t.Errorf("%s %v px: light/dark ink %.3f without gamma; the test no longer tells them apart", f.Family(), size, q)
			}
		}
	}
}

func TestGammaTables(t *testing.T) {
	tab := gammaTables()
	for lv := range tab {
		if tab[lv][0] != 0 || tab[lv][255] != 255 {
			t.Errorf("level %d: ends %d, %d", lv, tab[lv][0], tab[lv][255])
		}
		for i := 1; i < 256; i++ {
			if tab[lv][i] < tab[lv][i-1] {
				t.Fatalf("level %d not monotonic at %d", lv, i)
			}
		}
	}
	// Light text gains coverage, dark text loses a little.
	if tab[gammaLevels][128] <= 128 || tab[0][128] >= 128 {
		t.Errorf("half coverage: white %d, black %d", tab[gammaLevels][128], tab[0][128])
	}
	for _, tc := range []struct {
		c    gfx.Color
		ok   bool
		want uint8
	}{
		{gfx.RGB(0, 0, 0), true, 1},
		{gfx.RGB(255, 255, 255), true, 1 + gammaLevels},
		{gfx.RGBA(255, 255, 255, 40), true, 1 + gammaLevels}, // straight alpha
		{gfx.RGB(255, 255, 255), false, 0},                   // not one colour
	} {
		if got := gammaLevel(tc.c, tc.ok); got != tc.want {
			t.Errorf("gammaLevel(%v, %v) = %d, want %d", tc.c, tc.ok, got, tc.want)
		}
	}
}

func TestStemDarkening(t *testing.T) {
	old := stemDarkenDefault
	stemDarkenDefault = true // as on Linux and Windows; off on macOS
	defer func() { stemDarkenDefault = old }()
	dv, inter := testFonts(t)
	// DejaVu Sans's 'l' stem is 184 of 2048 units.
	if w := dv.stemWidth(); math.Abs(w-184) > 2 {
		t.Errorf("DejaVu stem %v units, want 184", w)
	}
	if w := inter.stemWidth(); w < 0.05*inter.upem || w > 0.12*inter.upem {
		t.Errorf("Inter stem %v of %v units", w, inter.upem)
	}
	// The curve, at stems of 0.5, 1.2 and 3 px (DejaVu: ppem = w*2048/184).
	for _, tc := range []struct{ px, want float64 }{{0.4, 0.4}, {0.75, 0.3375}, {1.2, 0.275}, {3, 0}} {
		ppem := tc.px * 2048 / dv.stemWidth()
		want := tc.want
		if ppem > darkenFull {
			want *= (darkenNone - ppem) / (darkenNone - darkenFull)
		}
		if got := darkenAmount(dv, ppem); math.Abs(got-max(0, want)) > 1e-9 {
			t.Errorf("stem %v px (%.1f ppem): %v, want %v", tc.px, ppem, got, want)
		}
	}
	if darkenAmount(dv, darkenNone) != 0 || darkenAmount(dv, 40) != 0 {
		t.Error("darkening above 18 px per em")
	}
	black, white := gfx.RGB(0, 0, 0), gfx.RGB(255, 255, 255)
	for _, size := range []float64{9, 12} {
		on := linearInk(drawOn(&Renderer{NoGamma: true}, dv, size, 1, black, white), 0, 255)
		off := linearInk(drawOn(&Renderer{NoGamma: true, NoStemDarkening: true}, dv, size, 1, black, white), 0, 255)
		if on < off*1.05 || on > off*1.4 {
			t.Errorf("%v px: ink %.0f darkened, %.0f plain", size, on, off)
		}
	}
	on := drawOn(&Renderer{}, dv, 24, 1, black, white)
	off := drawOn(&Renderer{NoStemDarkening: true}, dv, 24, 1, black, white)
	compareGolden(t, "24 px darkened", on, off, 0)
}

// TestEmbolden grows squares wound both ways by 2 units in each
// direction, with their duplicate closing points, and leaves curves'
// control points moving with them.
func TestEmbolden(t *testing.T) {
	sq := func(cw bool) []sfnt.Segment {
		p := []sfnt.Point{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}, {X: 0, Y: 10}}
		if cw {
			p[1], p[3] = p[3], p[1]
		}
		return []sfnt.Segment{
			{Op: sfnt.MoveTo, Args: [3]sfnt.Point{p[0]}},
			{Op: sfnt.LineTo, Args: [3]sfnt.Point{p[1]}},
			{Op: sfnt.LineTo, Args: [3]sfnt.Point{p[2]}},
			{Op: sfnt.LineTo, Args: [3]sfnt.Point{p[3]}},
			{Op: sfnt.LineTo, Args: [3]sfnt.Point{p[0]}},
		}
	}
	var pts []sfnt.Point
	var idx [][2]int
	for _, cw := range []bool{false, true} {
		s := sq(cw)
		embolden(s, 2, &pts, &idx)
		for _, g := range s {
			p := g.Args[0]
			for _, v := range []float32{p.X, p.Y} {
				if v != -1 && v != 11 {
					t.Fatalf("cw %v: point %v, want corners of (-1,-1)-(11,11): %v", cw, p, s)
				}
			}
		}
		if s[0].Args[0] != s[4].Args[0] {
			t.Errorf("cw %v: closing point %v moved apart from start %v", cw, s[4].Args[0], s[0].Args[0])
		}
	}
	// A spike that turns back on itself stays put.
	s := []sfnt.Segment{
		{Op: sfnt.MoveTo, Args: [3]sfnt.Point{{X: 0, Y: 0}}},
		{Op: sfnt.LineTo, Args: [3]sfnt.Point{{X: 10, Y: 0}}},
		{Op: sfnt.LineTo, Args: [3]sfnt.Point{{X: 0, Y: 0.001}}},
		{Op: sfnt.LineTo, Args: [3]sfnt.Point{{X: 0, Y: 10}}},
	}
	embolden(s, 2, &pts, &idx)
	if p := s[1].Args[0]; p != (sfnt.Point{X: 10, Y: 0}) {
		t.Errorf("spike tip moved to %v", p)
	}
}

// TestGammaPartialRepaint: a repaint clipped to a band equals the full
// paint there, at the HiDPI scales the README promises.
func TestGammaPartialRepaint(t *testing.T) {
	setPlainLight(t, false)
	dv, _ := testFonts(t)
	fg, bg := gfx.RGB(230, 230, 230), gfx.RGB(30, 32, 36)
	for _, scale := range []float64{1, 1.25, 1.5, 2} {
		r := NewRenderer()
		full := drawOn(r, dv, 12, scale, fg, bg)
		part := gfx.NewSurface(full.W, full.H)
		part.Clear(bg)
		band := gfx.Rect{X: 37, Y: 3, W: 61, H: 9} // cuts through glyphs
		part.ClipRect(band)
		part.SetTransform(gfx.Scale(scale, scale))
		NewRenderer().DrawString(part, NewFace(12, dv), sample, 4, 17, fg)
		dev := image.Rect(int(band.X), int(band.Y), int(band.X+band.W), int(band.Y+band.H)) // clipped before the transform: device pixels
		for y := dev.Min.Y; y < dev.Max.Y; y++ {
			for x := dev.Min.X; x < dev.Max.X; x++ {
				i := y*full.Stride + x*4
				if full.Pix[i+1] != part.Pix[i+1] {
					t.Fatalf("scale %v: pixel (%d, %d) %d in the full paint, %d in the partial one", scale, x, y, full.Pix[i+1], part.Pix[i+1])
				}
			}
		}
	}
}

// TestGammaGolden compares 12 px text, dark on light and light on dark,
// with the images in testdata/gamma (go test -run GammaGolden
// -update-gamma rewrites them; compare old and new side by side). Stem
// darkening is set on explicitly, so the images hold on macOS too.
func TestGammaGolden(t *testing.T) {
	setPlainLight(t, false)
	old := stemDarkenDefault
	stemDarkenDefault = true
	defer func() { stemDarkenDefault = old }()
	dv, _ := testFonts(t)
	for _, tc := range []struct {
		name   string
		fg, bg gfx.Color
	}{
		{"dark-on-light", gfx.RGB(0, 0, 0), gfx.RGB(255, 255, 255)},
		{"light-on-dark", gfx.RGB(255, 255, 255), gfx.RGB(0, 0, 0)},
	} {
		s := drawOn(NewRenderer(), dv, 12, 1, tc.fg, tc.bg)
		name := "testdata/gamma/" + tc.name + ".png"
		if *updateGamma {
			saveGray(t, name, s)
		}
		compareGolden(t, name, s, loadGray(t, name), 24)
	}
}

func saveGray(t *testing.T, name string, s *gfx.Surface) {
	t.Helper()
	g := image.NewGray(image.Rect(0, 0, s.W, s.H))
	for y := 0; y < s.H; y++ {
		for x := 0; x < s.W; x++ {
			g.SetGray(x, y, color.Gray{Y: s.Pix[y*s.Stride+x*4+1]})
		}
	}
	if err := os.MkdirAll("testdata/gamma", 0o755); err != nil {
		t.Fatal(err)
	}
	fh, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(fh, g); err != nil {
		t.Fatal(err)
	}
	if err := fh.Close(); err != nil {
		t.Fatal(err)
	}
}

func loadGray(t *testing.T, name string) *gfx.Surface {
	t.Helper()
	fh, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	img, err := png.Decode(fh)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	s := gfx.NewSurface(b.Dx(), b.Dy())
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			v := color.GrayModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.Gray).Y
			q := s.Pix[y*s.Stride+x*4:]
			q[0], q[1], q[2], q[3] = v, v, v, 255
		}
	}
	return s
}

// TestGradientTextPlain checks that text in a gradient gets neither gamma
// nor stem darkening, as doc.go says: drawn with the defaults it matches
// the same text with both switched off.
func TestGradientTextPlain(t *testing.T) {
	old := stemDarkenDefault
	stemDarkenDefault = true
	defer func() { stemDarkenDefault = old }()
	dv, _ := testFonts(t)
	grad := gfx.LinearGradient{
		End:   gfx.Point{X: 260},
		Stops: []gfx.Stop{{Offset: 0, Color: gfx.RGB(0, 0, 0)}, {Offset: 1, Color: gfx.RGB(0, 0, 255)}},
	}
	draw := func(r *Renderer) *gfx.Surface {
		s := gfx.NewSurface(260, 24)
		s.Clear(gfx.RGB(255, 255, 255))
		r.DrawString(s, NewFace(12, dv), sample, 4, 17, grad)
		return s
	}
	on, off := draw(&Renderer{}), draw(&Renderer{NoGamma: true, NoStemDarkening: true})
	diff := 0
	for i := range on.Pix {
		if on.Pix[i] != off.Pix[i] {
			diff++
		}
	}
	if diff != 0 {
		t.Errorf("gradient text with the defaults differs from plain in %d bytes", diff)
	}
}

// TestPlainLightText: on Linux and the BSDs light text is drawn as
// rasterized, with no grey row under the baseline, while dark text and
// text with one of the effects switched off are drawn as elsewhere.
func TestPlainLightText(t *testing.T) {
	if want := runtime.GOOS != "windows" && runtime.GOOS != "darwin"; plainLightText != want {
		t.Errorf("%s: plainLightText %v, want %v", runtime.GOOS, plainLightText, want)
	}
	old := stemDarkenDefault
	stemDarkenDefault = true
	defer func() { stemDarkenDefault = old }()
	dv, _ := testFonts(t)
	black, white := gfx.RGB(0, 0, 0), gfx.RGB(255, 255, 255)
	draw := func(r Renderer, plainLight bool, fg, bg gfx.Color) *gfx.Surface {
		setPlainLight(t, plainLight)
		s := gfx.NewSurface(80, 24)
		s.Clear(bg)
		r.DrawString(s, NewFace(14, dv), "EHTLxzkn", 4, 17, fg)
		return s
	}
	same := func(name string, a, b *gfx.Surface, want bool) {
		t.Helper()
		if bytes.Equal(a.Pix, b.Pix) != want {
			t.Errorf("%s: same pixels %v, want %v", name, !want, want)
		}
	}
	plain := Renderer{NoGamma: true, NoStemDarkening: true}
	for _, fg := range []gfx.Color{white, gfx.RGB(150, 150, 150), gfx.RGB(110, 170, 255)} {
		s := draw(Renderer{}, true, fg, black)
		same("light text", s, draw(plain, true, fg, black), true)
		for x := range s.W { // y 17 is the first row below the baseline
			if v := s.Pix[17*s.Stride+x*4+1]; v != 0 {
				t.Fatalf("%v: pixel (%d, 17) under the baseline is %d, want 0", fg, x, v)
			}
		}
	}
	same("dark text", draw(Renderer{}, true, black, white), draw(Renderer{}, false, black, white), true)
	same("dark text against plain", draw(Renderer{}, true, black, white), draw(plain, true, black, white), false)
	for _, r := range []Renderer{{NoGamma: true}, {NoStemDarkening: true}} {
		same("light text, one effect off", draw(r, true, white, black), draw(r, false, white, black), true)
	}
}
