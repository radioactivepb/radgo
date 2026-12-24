package sfnt

import (
	"errors"
	"math"
	"os"
	"testing"
)

// The subset of an instance is a font of its own that draws the glyphs as
// the instance does: the same outline within the rounding to whole units,
// and the same advance.
func TestSubsetInstance(t *testing.T) {
	for _, tc := range []struct {
		file string
		axes map[string]float64
	}{
		{"notosansmono-vf-subset.ttf", map[string]float64{"wght": 700, "wdth": 80}},
		{"jetbrainsmono-vf-subset.ttf", map[string]float64{"wght": 730}},
		{"composite.ttf", nil},
	} {
		b, err := os.ReadFile("testdata/" + tc.file)
		if err != nil {
			t.Fatal(err)
		}
		f, err := Parse(b)
		if err != nil {
			t.Fatal(err)
		}
		f = f.Instance(tc.axes)
		order := []GlyphID{0}
		for g := f.NumGlyphs() - 1; g > 0; g-- {
			order = append(order, GlyphID(g))
		}
		order = append(order, 1) // twice
		sub, err := f.SubsetInstance(order)
		if err != nil {
			t.Fatal(tc.file, err)
		}
		s, err := Parse(sub)
		if err != nil {
			t.Fatal(tc.file, err)
		}
		if s.NumGlyphs() != len(order) || s.NormalizedCoords() != nil || s.Axes() != nil {
			t.Errorf("%s: %d glyphs, coordinates %v", tc.file, s.NumGlyphs(), s.NormalizedCoords())
		}
		drawn := 0
		for i, g := range order {
			if a, b := f.AdvanceWidth(g), s.AdvanceWidth(GlyphID(i)); a != b {
				t.Errorf("%s: glyph %d is %d wide, in the subset %d", tc.file, g, a, b)
			}
			var want, got Outline
			if err := f.LoadGlyph(g, &want); err != nil {
				t.Fatal(err)
			}
			if err := s.LoadGlyph(GlyphID(i), &got); err != nil {
				t.Fatal(err)
			}
			wa, wb := areaBox(want.Segments)
			ga, gb := areaBox(got.Segments)
			if len(want.Segments) > 0 {
				drawn++
			}
			if math.Abs(wa-ga) > 0.01*math.Abs(wa)+500 {
				t.Errorf("%s: glyph %d has area %.0f, in the subset %.0f", tc.file, g, wa, ga)
			}
			for k := range wb {
				if math.Abs(wb[k]-gb[k]) > 1 {
					t.Errorf("%s: glyph %d has box %v, in the subset %v", tc.file, g, wb, gb)
					break
				}
			}
		}
		if drawn < 3 {
			t.Errorf("%s: only %d glyphs with an outline", tc.file, drawn)
		}
		out := GlyphID(f.NumGlyphs())
		_, err = f.SubsetInstance([]GlyphID{0, out})
		if !errors.Is(err, ErrMalformed) || !errors.Is(err, ErrNoGlyph) {
			t.Errorf("a glyph the font does not have: %v, want ErrMalformed and ErrNoGlyph", err)
		}
		_, _, want := f.SubsetRenumbered([]GlyphID{0, out})
		if err != nil && want != nil && err.Error() != want.Error() {
			t.Errorf("a glyph the font does not have: %q, SubsetRenumbered says %q", err, want)
		}
		if _, err := f.SubsetInstance(nil); !errors.Is(err, ErrMalformed) || errors.Is(err, ErrNoGlyph) {
			t.Errorf("no glyphs: %v", err)
		}
	}
	// A damaged glyph is drawn as nothing, a wide one keeps its width.
	b, err := os.ReadFile("testdata/dejavu-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	bad, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	g := bad.GlyphIndex('A')
	bad.glyfData(int(g))[0] = 0x7F // 32,512 contours and more
	sub, err := bad.SubsetInstance([]GlyphID{g})
	if err != nil {
		t.Fatal(err)
	}
	if s, err := Parse(sub); err != nil || s.AdvanceWidth(0) != bad.AdvanceWidth(g) || s.LoadGlyph(0, &Outline{}) != nil {
		t.Errorf("a damaged glyph: %v", err)
	}
	if d, _, _, _ := encodeGlyph([]Segment{{Op: MoveTo}, {Op: LineTo, Args: [3]Point{{X: 18500}}}, {Op: LineTo, Args: [3]Point{{Y: 9}}}}); d[6] != 18500>>8 {
		t.Errorf("a glyph 18500 wide has the box % x", d[2:10])
	}
	b, err = os.ReadFile("testdata/cff2-vf.otf")
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SubsetInstance([]GlyphID{0}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("CFF2: %v", err)
	}
}

// areaBox returns the area within segs, with curves as steps, and the box
// of their points.
func areaBox(segs []Segment) (area float64, box [4]float64) {
	box = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	var start, at Point
	line := func(p Point) {
		area += float64(at.X)*float64(p.Y) - float64(p.X)*float64(at.Y)
		at = p
	}
	for _, s := range segs {
		n := 1
		switch s.Op {
		case MoveTo:
			line(start)
			start, at = s.Args[0], s.Args[0]
		case LineTo:
			line(s.Args[0])
		case QuadTo:
			n = 2
			a, c, e := at, s.Args[0], s.Args[1]
			for i := 1; i <= 16; i++ {
				k := float32(i) / 16
				j := 1 - k
				line(Point{X: j*j*a.X + 2*j*k*c.X + k*k*e.X, Y: j*j*a.Y + 2*j*k*c.Y + k*k*e.Y})
			}
		}
		for _, p := range s.Args[:n] {
			x, y := float64(p.X), float64(p.Y)
			box = [4]float64{min(box[0], x), min(box[1], y), max(box[2], x), max(box[3], y)}
		}
	}
	line(start)
	if len(segs) == 0 {
		box = [4]float64{}
	}
	return area / 2, box
}
