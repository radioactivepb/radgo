package text

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"testing"

	"git.radon.win/radon/radui-go/gfx"
)

// TestColorGlyphsMatchHarfBuzz draws each glyph of the colour test fonts
// and compares it with HarfBuzz's own rendering (testdata/color.sh).
func TestColorGlyphsMatchHarfBuzz(t *testing.T) {
	for _, tc := range []struct {
		font, chars string
		baseline    float64 // ascent at 100 px
	}{
		{"colr", "EFGHIJKLMNOPQRSTUYZ[]^_`a", 90},
		{"bitmap", "ABCF", 1800 * 100 / 2048.0},
	} {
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
			name := fmt.Sprintf("testdata/color/%s-%d.png", tc.font, c)
			fh, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			ref, err := png.Decode(fh)
			fh.Close()
			if err != nil {
				t.Fatal(err)
			}
			b := ref.Bounds()
			s := gfx.NewSurface(b.Dx(), b.Dy())
			s.Clear(gfx.RGB(255, 255, 255))
			r.DrawString(s, face, string(c), 0, tc.baseline, gfx.RGB(0x20, 0x30, 0x40))
			bad, sum := 0, 0
			for y := 0; y < b.Dy(); y++ {
				for x := 0; x < b.Dx(); x++ {
					cr, cg, cb, _ := ref.At(b.Min.X+x, b.Min.Y+y).RGBA()
					q := s.Pix[y*s.Stride+x*4:]
					worst := 0
					for k, v := range [3]uint32{cb, cg, cr} {
						d := int(v>>8) - int(q[k])
						worst = max(worst, d, -d)
						sum += max(d, -d)
					}
					if worst > 24 {
						bad++
					}
				}
			}
			n := b.Dx() * b.Dy()
			// Anti-aliased edges and the sweep gradient's seam differ
			// by a few pixels.
			if mean := float64(sum) / float64(3*n); bad*200 > n || mean > 1.5 {
				t.Errorf("%s %q: %d pixels differ, mean %.2f", tc.font, c, bad, mean)
			}
		}
	}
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
