package text

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// colorGoldens lists the colour test fonts and the characters that have
// HarfBuzz renderings at 100 px in testdata/color (testdata/color.sh).
var colorGoldens = []struct {
	font, chars string
	baseline    float64 // ascent at 100 px
}{
	{"colr", "EFGHIJKLMNOPQRSTUYZ[]^_`a", 90},
	{"bitmap", "ABCF", 1800 * 100 / 2048.0},
}

// golden reads HarfBuzz's rendering of c in font as a white-backed
// premultiplied surface.
func golden(t *testing.T, font string, c rune) *gfx.Surface {
	t.Helper()
	name := fmt.Sprintf("testdata/color/%s-%d.png", font, c)
	fh, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	ref, err := png.Decode(fh)
	if err != nil {
		t.Fatal(err)
	}
	b := ref.Bounds()
	s := gfx.NewSurface(b.Dx(), b.Dy())
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			cr, cg, cb, ca := ref.At(b.Min.X+x, b.Min.Y+y).RGBA()
			q := s.Pix[y*s.Stride+x*4:]
			q[0], q[1], q[2], q[3] = uint8(cb>>8), uint8(cg>>8), uint8(cr>>8), uint8(ca>>8)
		}
	}
	return s
}

// compareGolden reports an error when s differs from ref by more than
// anti-aliasing: more than 1 pixel in 200 off by over limit in a
// channel, or a mean difference over 1.5 levels.
func compareGolden(t *testing.T, what string, s, ref *gfx.Surface, limit int) {
	t.Helper()
	if s.W != ref.W || s.H != ref.H {
		t.Fatalf("%s: size %dx%d, want %dx%d", what, s.W, s.H, ref.W, ref.H)
	}
	bad, sum := 0, 0
	for y := 0; y < s.H; y++ {
		for x := 0; x < s.W; x++ {
			p, q := s.Pix[y*s.Stride+x*4:], ref.Pix[y*ref.Stride+x*4:]
			worst := 0
			for k := range 3 {
				d := int(p[k]) - int(q[k])
				worst = max(worst, d, -d)
				sum += max(d, -d)
			}
			if worst > limit {
				bad++
			}
		}
	}
	n := s.W * s.H
	// Anti-aliased edges and the sweep gradient's seam differ by a few
	// pixels.
	if mean := float64(sum) / float64(3*n); bad*200 > n || mean > 1.5 {
		t.Errorf("%s: %d pixels differ, mean %.2f", what, bad, mean)
	}
}

// TestColorGlyphsMatchHarfBuzz draws each glyph of the colour test fonts
// and compares it with HarfBuzz's own rendering (testdata/color.sh).
func TestColorGlyphsMatchHarfBuzz(t *testing.T) {
	for _, tc := range colorGoldens {
		fo, err := Open("testdata/"+tc.font+".ttf", 0)
		if err != nil {
			t.Fatal(err)
		}
		if !fo.IsColor() {
			t.Fatalf("%s: not a colour font", tc.font)
		}
		face := NewFace(100, fo)
		r := NewRenderer()
		for _, c := range tc.chars {
			ref := golden(t, tc.font, c)
			s := gfx.NewSurface(ref.W, ref.H)
			s.Clear(gfx.RGB(255, 255, 255))
			r.DrawString(s, face, string(c), 0, tc.baseline, gfx.RGB(0x20, 0x30, 0x40))
			compareGolden(t, fmt.Sprintf("%s %q", tc.font, c), s, ref, 24)
		}
	}
}

// TestDrawColorGlyph draws the same glyphs with the exported painter,
// with no Face or Renderer, and compares them with the same goldens.
func TestDrawColorGlyph(t *testing.T) {
	for _, tc := range colorGoldens {
		fo, err := Open("testdata/"+tc.font+".ttf", 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range tc.chars {
			id := fo.Sfnt().GlyphIndex(c)
			if !fo.IsColorGlyph(id) {
				t.Fatalf("%s %q: not a colour glyph", tc.font, c)
			}
			ref := golden(t, tc.font, c)
			s := gfx.NewSurface(ref.W, ref.H)
			s.Clear(gfx.RGB(255, 255, 255))
			if !fo.DrawColorGlyph(s, id, 100, 0, tc.baseline, gfx.RGB(0x20, 0x30, 0x40)) {
				t.Fatalf("%s %q: DrawColorGlyph reported no colour glyph", tc.font, c)
			}
			compareGolden(t, fmt.Sprintf("%s %q", tc.font, c), s, ref, 24)

			// The canvas transform applies: half size on a canvas scaled
			// by 2 is the same picture.
			s2 := gfx.NewSurface(ref.W, ref.H)
			s2.Clear(gfx.RGB(255, 255, 255))
			s2.Scale(2, 2)
			fo.DrawColorGlyph(s2, id, 50, 0, tc.baseline/2, gfx.RGB(0x20, 0x30, 0x40))
			compareGolden(t, fmt.Sprintf("%s %q scaled canvas", tc.font, c), s2, ref, 24)
		}
	}
}

// TestDrawColorGlyphBitmapScale draws the sbix bitmap glyphs at half and
// double the golden size: shrunk, they match the golden reduced 2×2;
// grown, reduced 2×2 they match the golden.
func TestDrawColorGlyphBitmapScale(t *testing.T) {
	const font, baseline = "bitmap", 1800 * 100 / 2048.0
	fo, err := Open("testdata/"+font+".ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	fg := gfx.RGB(0x20, 0x30, 0x40)
	for _, c := range "ABCF" {
		id := fo.Sfnt().GlyphIndex(c)
		ref := golden(t, font, c)

		small := gfx.NewSurface(ref.W/2, ref.H/2)
		small.Clear(gfx.RGB(255, 255, 255))
		fo.DrawColorGlyph(small, id, 50, 0, baseline/2, fg)
		compareGolden(t, fmt.Sprintf("%q at 50 px", c), small, reduce(ref, 2), 48)

		big := gfx.NewSurface(ref.W*2, ref.H*2)
		big.Clear(gfx.RGB(255, 255, 255))
		fo.DrawColorGlyph(big, id, 200, 0, baseline*2, fg)
		compareGolden(t, fmt.Sprintf("%q at 200 px", c), reduce(big, 2), ref, 48)

		// The bounds scale with the size and hold the ink.
		b100, ok := fo.ColorGlyphBounds(id, 100)
		if !ok {
			t.Fatalf("%q: no bounds", c)
		}
		b50, _ := fo.ColorGlyphBounds(id, 50)
		if math.Abs(b50.W*2-b100.W) > 1e-9 || math.Abs(b50.H*2-b100.H) > 1e-9 {
			t.Errorf("%q: bounds at 50 %+v, at 100 %+v", c, b50, b100)
		}
		s := gfx.NewSurface(ref.W, ref.H)
		fo.DrawColorGlyph(s, id, 100, 0, baseline, fg)
		for y := 0; y < s.H; y++ {
			for x := 0; x < s.W; x++ {
				if s.Pix[y*s.Stride+x*4+3] == 0 {
					continue
				}
				if px, py := float64(x)+0.5, float64(y)+0.5-baseline; px < b100.X-1 || px > b100.X+b100.W+1 || py < b100.Y-1 || py > b100.Y+b100.H+1 {
					t.Fatalf("%q: ink at (%d, %d) outside bounds %+v from baseline %v", c, x, y, b100, baseline)
				}
			}
		}
	}
}

// TestDrawColorGlyphNotColor checks the cases that draw nothing.
func TestDrawColorGlyphNotColor(t *testing.T) {
	plain, err := Open("testdata/dejavu.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	col, err := Open("testdata/colr.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	s := gfx.NewSurface(40, 40)
	id := plain.Sfnt().GlyphIndex('A')
	if plain.IsColorGlyph(id) || plain.DrawColorGlyph(s, id, 20, 0, 30, gfx.RGB(0, 0, 0)) {
		t.Error("an outline glyph reported colour")
	}
	if _, ok := plain.ColorGlyphBounds(id, 20); ok {
		t.Error("an outline glyph has colour bounds")
	}
	g := col.Sfnt().GlyphIndex('G')
	for _, size := range []float64{0, -5, math.NaN(), math.Inf(1)} {
		if !col.DrawColorGlyph(s, g, size, 0, 30, gfx.RGB(0, 0, 0)) {
			t.Errorf("size %v: colour glyph not reported", size)
		}
		if _, ok := col.ColorGlyphBounds(g, size); ok {
			t.Errorf("size %v: bounds reported", size)
		}
	}
	for i := 3; i < len(s.Pix); i += 4 {
		if s.Pix[i] != 0 {
			t.Fatal("something was drawn")
		}
	}
}

// reduce shrinks s by a whole factor k, averaging k×k blocks.
func reduce(s *gfx.Surface, k int) *gfx.Surface {
	out := gfx.NewSurface(s.W/k, s.H/k)
	for y := range out.H {
		for x := range out.W {
			for c := range 4 {
				sum := 0
				for i := range k * k {
					sum += int(s.Pix[(y*k+i/k)*s.Stride+(x*k+i%k)*4+c])
				}
				out.Pix[y*out.Stride+x*4+c] = uint8((sum + k*k/2) / (k * k))
			}
		}
	}
	return out
}

func TestColorGlyphPaths(t *testing.T) {
	fo, err := Open("testdata/colr.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	face := NewFace(64, fo)
	draw := func(setup func(s *gfx.Surface)) *gfx.Surface {
		s := gfx.NewSurface(200, 200)
		setup(s)
		NewRenderer().DrawString(s, face, "G", 0, 60, gfx.RGB(0, 0, 0))
		return s
	}
	painted := func(s *gfx.Surface) int {
		n := 0
		for i := 3; i < len(s.Pix); i += 4 {
			if s.Pix[i] != 0 {
				n++
			}
		}
		return n
	}
	plain := painted(draw(func(*gfx.Surface) {}))
	if plain < 1500 {
		t.Fatalf("cached path painted %d pixels", plain)
	}
	// Rotated text paints in place.
	if n := painted(draw(func(s *gfx.Surface) { s.Translate(100, 100); s.Rotate(math.Pi / 4); s.Translate(-30, -30) })); math.Abs(float64(n-plain)) > float64(plain)/10 {
		t.Errorf("rotated: %d pixels, unrotated %d", n, plain)
	}
	// Huge glyphs are not cached but still drawn.
	s := gfx.NewSurface(1200, 1200)
	NewRenderer().DrawString(s, NewFace(1000, fo), "G", 0, 900, gfx.RGB(0, 0, 0))
	if n := painted(s); n < 500000 {
		t.Errorf("huge glyph painted %d pixels", n)
	}
	// The cache holds the colour image once per size.
	r := NewRenderer()
	s = gfx.NewSurface(300, 100)
	for i := range 5 {
		r.DrawString(s, face, "GG", float64(i), 60, gfx.RGB(0, 0, 0))
	}
	if n, _ := r.CacheSize(); n > 4 {
		t.Errorf("%d cache entries for one glyph", n)
	}
}

func TestEmojiPresentation(t *testing.T) {
	for _, c := range []struct {
		g    string
		want int
	}{
		{"😀", 1}, {"☺", 0}, {"☺️", 1}, {"😀︎", -1}, {"❤", 0},
		{"👍🏽", 1}, {"👩‍👩‍👧", 1}, {"🇯🇵", 1}, {"#️⃣", 1}, {"a", 0},
	} {
		base := []rune(c.g)[0]
		if got := presentation(c.g, base); got != c.want {
			t.Errorf("presentation(%q) = %d, want %d", c.g, got, c.want)
		}
	}
	// An emoji-style cluster picks the colour font even when a text font
	// earlier in the list has the character; text style picks the text
	// font.
	text, err := Open("testdata/dejavu.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	col, err := Open("testdata/colr.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	f := NewFace(16, text, col)
	if got := f.pick("G️"); got != col {
		t.Error("emoji style did not pick the colour font")
	}
	if got := f.pick("G︎"); got != text {
		t.Error("text style did not pick the text font")
	}
	if got := f.pick("G"); got != text {
		t.Error("plain character left the first font")
	}
}
