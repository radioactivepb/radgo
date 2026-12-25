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
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radui/gfx"
)

var updateGamma = flag.Bool("update-gamma", false, "rewrite the golden images in testdata/gamma")

const sample = "Illuminating hamburgefonts 0123"

// setLook sets systemLook for the length of the test, so that it checks
// the same on every system.
func setLook(t *testing.T, l textLook) {
	t.Helper()
	old := systemLook
	systemLook = l
	t.Cleanup(func() { systemLook = old })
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
	setLook(t, lookBoth)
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
	setLook(t, lookBoth)
	old := stemDarkenDefault
	stemDarkenDefault = true // off on macOS
	defer func() { stemDarkenDefault = old }()
	dv, inter := testFonts(t)
	// DejaVu Sans's 'l' stem is 184 of 2048 units.
	if w := dv.stemWidth(); math.Abs(w-184) > 2 {
		t.Errorf("DejaVu stem %v units, want 184", w)
	}
	if w := inter.stemWidth(); w < 0.05*inter.data().upem || w > 0.12*inter.data().upem {
		t.Errorf("Inter stem %v of %v units", w, inter.data().upem)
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

// TestMacBold checks macOS's thickening: the colours at which AppKit
// changes it, how it grows, and that text drawn with it is heavier than
// plain text and has no gamma correction.
func TestMacBold(t *testing.T) {
	grey := func(v uint8) gfx.Color { return gfx.RGB(v, v, v) }
	for _, tc := range []struct {
		c    gfx.Color
		want uint8
	}{
		{grey(0), 0}, {grey(99), 0}, {grey(100), 1}, {grey(164), 1}, {grey(165), 2}, {grey(207), 2}, {grey(208), 3},
		{grey(240), 3}, {grey(241), 4}, {grey(255), 4}, {gfx.RGBA(255, 255, 255, 40), 4},
		{gfx.RGB(201, 0, 0), 0}, {gfx.RGB(202, 0, 0), 1}, {gfx.RGB(255, 0, 0), 1}, {gfx.RGB(0, 0, 255), 0},
		{gfx.RGB(0, 116, 0), 0}, {gfx.RGB(0, 117, 0), 1}, {gfx.RGB(0, 192, 0), 2}, {gfx.RGB(0, 241, 0), 3},
		{gfx.RGB(255, 99, 255), 1}, {gfx.RGB(255, 100, 255), 2}, {gfx.RGB(171, 255, 255), 3}, {gfx.RGB(172, 255, 255), 4},
	} {
		if got := macLevel(tc.c); got != tc.want {
			t.Errorf("level of %v: %d, want %d", tc.c, got, tc.want)
		}
	}
	for lv := range uint8(len(macLevels)) {
		last := 0.0
		for ppem := 1.0; ppem < 200; ppem++ {
			b := macBold(ppem, lv)
			if b < last || b-last > 0.034 || b > macBoldMax || lv > 0 && b < macBold(ppem, lv-1) {
				t.Fatalf("level %d at %v: %v after %v", lv, ppem, b, last)
			}
			last = b
		}
		if last != macBoldMax {
			t.Errorf("level %d ends at %v", lv, last)
		}
	}
	setLook(t, lookMac)
	dv, _ := testFonts(t)
	for _, c := range [][2]gfx.Color{{grey(0), grey(255)}, {grey(255), grey(0)}, {grey(170), grey(0)}} {
		for _, size := range []float64{12, 26, 60} {
			ink := func(r *Renderer) float64 {
				s, sum := drawOn(r, dv, size, 1, c[0], c[1]), 0.0
				for i := 0; i < len(s.Pix); i += 4 {
					sum += (float64(s.Pix[i]) - float64(c[1].R)) / (float64(c[0].R) - float64(c[1].R))
				}
				return sum
			}
			on, off := ink(&Renderer{}), ink(&Renderer{NoGamma: true, NoStemDarkening: true})
			// A stem of the font is 0.09 em wide.
			if want := 1 + macBold(size, macLevel(c[0]))/(0.09*size); on < off*(1+(want-1)*0.6) || on > off*(1+(want-1)*1.2) {
				t.Errorf("%v on %v at %v px: %.3f times the plain ink, want about %.3f", c[0], c[1], size, on/off, want)
			}
		}
	}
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
		embolden(s, 2, false, &pts, &idx)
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
	embolden(s, 2, false, &pts, &idx)
	if p := s[1].Args[0]; p != (sfnt.Point{X: 10, Y: 0}) {
		t.Errorf("spike tip moved to %v", p)
	}
}

// TestGammaPartialRepaint: a repaint clipped to a band equals the full
// paint there, at the HiDPI scales the README promises.
func TestGammaPartialRepaint(t *testing.T) {
	setLook(t, lookBoth)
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
	setLook(t, lookBoth)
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
	setLook(t, lookBoth)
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

// TestSystemLook checks what text each system gets which effect for by
// default, that text without one is drawn as rasterized, with no grey row
// under the baseline, and that switching one effect off gives the same
// pixels on every system.
func TestSystemLook(t *testing.T) {
	type opts struct{ noGamma, noDarken bool }
	for goos, want := range map[string]textLook{"darwin": lookMac, "windows": lookWindows, "linux": lookLinux, "freebsd": lookLinux} {
		if got := lookFor(goos); got != want {
			t.Errorf("%s: look %d, want %d", goos, got, want)
		}
	}
	if systemLook != lookFor(runtime.GOOS) {
		t.Errorf("systemLook is %d on %s", systemLook, runtime.GOOS)
	}
	if want := runtime.GOOS != "darwin"; stemDarkenDefault != want {
		t.Errorf("%s: stem darkening %v, want %v", runtime.GOOS, stemDarkenDefault, want)
	}
	old := stemDarkenDefault
	stemDarkenDefault = true
	defer func() { stemDarkenDefault = old }()
	dv, _ := testFonts(t)
	black, white := gfx.RGB(0, 0, 0), gfx.RGB(255, 255, 255)
	draw := func(o opts, l textLook, size float64, fg, bg gfx.Color) *gfx.Surface {
		setLook(t, l)
		s := gfx.NewSurface(120, 32)
		s.Clear(bg)
		r := NewRenderer()
		r.NoGamma, r.NoStemDarkening = o.noGamma, o.noDarken
		r.DrawString(s, NewFace(size, dv), "EHTLxzkn", 4, 24, fg)
		return s
	}
	plain, gamma := opts{true, true}, opts{noDarken: true}
	light := []gfx.Color{white, gfx.RGB(144, 144, 144), gfx.RGB(110, 170, 255)}
	dark := []gfx.Color{black, gfx.RGB(143, 143, 143), gfx.RGB(204, 60, 50)}
	for _, tc := range []struct {
		name string
		look textLook
		size float64
		fg   []gfx.Color
		bg   gfx.Color
		want opts // drawn with lookBoth
	}{
		{"Linux light", lookLinux, 14, light, black, plain},
		{"Linux large light", lookLinux, 20, light, black, plain},
		{"Linux dark", lookLinux, 14, dark, white, opts{}},
	} {
		for _, fg := range tc.fg {
			got := draw(opts{}, tc.look, tc.size, fg, tc.bg)
			if !bytes.Equal(got.Pix, draw(tc.want, lookBoth, tc.size, fg, tc.bg).Pix) {
				t.Errorf("%s, %v: other pixels than wanted", tc.name, fg)
			}
			if isPlain := bytes.Equal(got.Pix, draw(plain, lookBoth, tc.size, fg, tc.bg).Pix); isPlain != (tc.want == plain) {
				t.Errorf("%s, %v: plain %v", tc.name, fg, isPlain)
			}
			if tc.want != (opts{}) {
				for x := range got.W { // y 24 is the first row below the baseline
					if v := got.Pix[24*got.Stride+x*4+1]; v != tc.bg.G {
						t.Fatalf("%s, %v: pixel (%d, 24) under the baseline is %d, want %d", tc.name, fg, x, v, tc.bg.G)
					}
				}
			}
		}
	}
	// Windows' text has the coverages measured there, without darkening.
	grey := func(v uint8) gfx.Color { return gfx.RGB(v, v, v) }
	for _, tc := range []struct {
		fg   gfx.Color
		want [5]int // of 1/6, 1/3, 1/2, 2/3 and 5/6
		near int    // more for greys between two levels
	}{
		{black, [5]int{37, 69, 106, 149, 199}, 2},
		{grey(64), [5]int{52, 91, 127, 166, 208}, 2},
		{grey(102), [5]int{62, 103, 140, 177, 213}, 5},
		{grey(128), [5]int{68, 112, 149, 183, 219}, 2},
		{grey(160), [5]int{75, 123, 158, 191, 223}, 3},
		{grey(204), [5]int{85, 140, 175, 205, 230}, 6},
		{white, [5]int{98, 155, 191, 216, 237}, 2},
	} {
		setLook(t, lookWindows)
		m := &gfx.Mask{W: 5, H: 1, Stride: 5, Pix: []uint8{43, 85, 128, 170, 213}}
		adj := NewRenderer().adjustment(tc.fg, true, true)
		applyGamma(m, adj)
		for i, w := range tc.want {
			if d := int(m.Pix[i]) - w; d < -tc.near || d > tc.near {
				t.Errorf("Windows %v: coverage %d/6 is %d, want about %d", tc.fg, i+1, m.Pix[i], w)
			}
		}
		if adj&adjDarken != 0 {
			t.Errorf("Windows %v: stem darkening is on", tc.fg)
		}
	}
	tb := windowsTables()
	for lv := range tb {
		if tb[lv][0] != 0 || tb[lv][255] != 255 || !slices.IsSorted(tb[lv][:]) || lv > 0 && tb[lv][128] <= tb[lv-1][128] {
			t.Errorf("Windows level %d: not a coverage curve above the darker one", lv)
		}
	}
	// With one effect switched off macOS still has no stem darkening.
	stemDarkenDefault = false
	if !bytes.Equal(draw(opts{}, lookBoth, 14, white, black).Pix, draw(gamma, lookBoth, 14, white, black).Pix) {
		t.Error("macOS: stem darkening is on")
	}
	stemDarkenDefault = true
	for _, o := range []opts{{noGamma: true}, {noDarken: true}, plain} {
		for _, l := range []textLook{lookLinux, lookWindows, lookMac} {
			for i, fg := range []gfx.Color{white, black} {
				bg := []gfx.Color{black, white}[i]
				if !bytes.Equal(draw(o, l, 14, fg, bg).Pix, draw(o, lookBoth, 14, fg, bg).Pix) {
					t.Errorf("look %d, NoGamma %v, NoStemDarkening %v: pixels differ between systems", l, o.noGamma, o.noDarken)
				}
			}
		}
	}
}
