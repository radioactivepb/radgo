package text

import (
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// runRecorder is a canvas that takes the runs drawn on it as text.
type runRecorder struct {
	*gfx.Surface
	runs   []Run
	paints []gfx.Paint
}

func (r *runRecorder) DrawGlyphs(run Run, _ string, _, _ float64, p gfx.Paint) bool {
	r.runs, r.paints = append(r.runs, run), append(r.paints, p)
	return true
}

// Each glyph is drawn once, in the colour of its range, and the parts of
// a run cover its bytes.
func TestDrawRichColors(t *testing.T) {
	dv, err := Open("testdata/dejavu-shape.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	f := NewFace(16, dv)
	black, red, blue := gfx.RGB(0, 0, 0), gfx.RGB(200, 0, 0), gfx.RGB(0, 0, 200)
	const he = "שלום"
	for _, c := range []struct {
		s      string
		ranges []ColorRange
		want   string // the parts' text and colours, in visual order
	}{
		{"guide", nil, "guide:k"},
		{"guide", []ColorRange{{1, 3, red}}, "g:k ui:r de:k"},
		{"guide", []ColorRange{{0, 2, red}, {2, 5, blue}}, "gu:r ide:b"},
		{"guide", []ColorRange{{0, 2, red}, {2, 9, red}}, "guide:r"},
		{"guide", []ColorRange{{7, 9, red}}, "guide:k"},
		{"guide", []ColorRange{{0, 5, gfx.Color{}}}, "guide:k"},
		{he, []ColorRange{{0, 4, red}}, he[4:] + ":k " + he[:4] + ":r"},
		{he, []ColorRange{{2, 4, red}}, he[4:] + ":k " + he[2:4] + ":r " + he[:2] + ":k"},
		// A ligature is one glyph.
		{"office", []ColorRange{{1, 2, red}}, "o:k ffi:r ce:k"},
		{"office", []ColorRange{{2, 5, red}}, "offi:k c:r e:k"},
	} {
		l := LayoutRich([]Span{{Text: c.s, Style: Style{Face: f}}}, Options{})
		rec := &runRecorder{Surface: gfx.NewSurface(10, 10)}
		NewRenderer().DrawRichColors(rec, l, 0, 0, black, c.ranges)
		var got []string
		var glyphs []Glyph
		for i, r := range rec.runs {
			got = append(got, c.s[r.Start:r.End]+":"+map[gfx.Paint]string{black: "k", red: "r", blue: "b"}[rec.paints[i]])
			glyphs = append(glyphs, r.Glyphs...)
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%q %v: drew %q, want %q", c.s, c.ranges, s, c.want)
		}
		if !slices.Equal(glyphs, l.Lines[0].Runs[0].Glyphs) {
			t.Errorf("%q %v: not the glyphs of the layout", c.s, c.ranges)
		}
	}
}

// Where the colour changes there is no seam: every pixel is as with the
// whole text in the one colour or in the other. A rotated canvas lets no
// background through.
func TestDrawRichColorsSeam(t *testing.T) {
	_, in := testFonts(t)
	red, blue := gfx.RGB(160, 0, 0), gfx.RGB(0, 0, 160)
	st := Style{Face: NewFace(21, in), Underline: true, Strikethrough: true}
	l := LayoutRich([]Span{{Text: "nnnnnnnn", Style: st}}, Options{})
	for _, scale := range []float64{1, 1.25, 2} {
		for _, angle := range []float64{0, 0.2} {
			for _, x := range []float64{4, 4.3, 4.71} {
				draw := func(first, second gfx.Color) *gfx.Surface {
					s := gfx.NewSurface(300, 120)
					s.Clear(gfx.RGB(255, 255, 255))
					s.Scale(scale, scale)
					s.Rotate(angle)
					NewRenderer().DrawRichColors(s, l, x, 4, gfx.RGB(0, 0, 0), []ColorRange{{0, 3, first}, {3, 8, second}})
					return s
				}
				got, a, b := draw(red, blue), draw(red, red), draw(blue, blue)
				bad, seen := 0, [2]bool{}
				for py := range got.H {
					for px := range got.W {
						g, r, u := got.Pixel(px, py), a.Pixel(px, py), b.Pixel(px, py)
						seen[0], seen[1] = seen[0] || g == red, seen[1] || g == blue
						if angle == 0 && g != r && g != u || angle != 0 && int(g.G) > int(max(r.G, u.G))+1 {
							bad++
						}
					}
				}
				if bad > 0 || !seen[0] || !seen[1] {
					t.Errorf("scale %v, angle %v, x %v: %d pixels are off, colours seen %v", scale, angle, x, bad, seen)
				}
			}
		}
	}
}
