package fontset

import "testing"

// The cases below are the @font-face descriptors and requests of WPT
// css/css-fonts/matching, written as data. The WPT pages render with a
// variable test font whose glyphs scale with the axes, which font/sfnt
// cannot render yet; checking MatchStyle's chosen face and matched values
// instead tests the same algorithm without variations (DESIGN.md
// "Conformance"). Skipped until MatchStyle is implemented.

func oblique(lo, hi float32) SlantRange {
	return SlantRange{Set: true, Kind: SlantOblique, Lo: lo, Hi: hi}
}

type matchCase struct {
	name   string
	faces  []*FontFace
	req    Description
	want   int // index into faces of the face tried first
	width  float32
	weight float32
	slant  Slant
}

func wptStretchDistanceOverWeightDistance() []matchCase {
	// matching/stretch-distance-over-weight-distance.html
	faces := []*FontFace{
		{Family: "variable_axes", Width: Range{62.5, 75}, Slant: oblique(45, 67.5), Weight: Range{700, 800}},
		{Family: "variable_axes", Width: Range{62.5, 75}, Slant: oblique(90, 90), Weight: Range{200, 300}},
		{Family: "variable_axes", Width: Range{125, 150}, Slant: oblique(-67.5, -45), Weight: Range{200, 300}},
		{Family: "variable_axes", Width: Range{125, 150}, Slant: oblique(-90, -90), Weight: Range{700, 800}},
	}
	return []matchCase{
		{"span1", faces, Description{Width: 50, Slant: Slant{SlantOblique, -90}, Weight: 100},
			0, 62.5, 700, Slant{SlantOblique, 45}},
		{"span9", faces, Description{Width: 200, Slant: Slant{SlantOblique, 90}, Weight: 900},
			2, 150, 300, Slant{SlantOblique, -45}},
	}
}

func wptWeightSearchDirection() []matchCase {
	// matching/font-weight-search-direction.html (static Lato faces; this
	// one is also a plain reftest that needs no script).
	faces := []*FontFace{
		{Family: "simple", Weight: Range{400, 400}},
		{Family: "simple", Weight: Range{700, 700}},
	}
	var cs []matchCase
	for _, w := range []float32{100, 400, 499, 500} {
		cs = append(cs, matchCase{"normal", faces, Description{Weight: w}, 0, 100, 400, Slant{}})
	}
	for _, w := range []float32{501, 600, 700, 900} {
		cs = append(cs, matchCase{"bold", faces, Description{Weight: w}, 1, 100, 700, Slant{}})
	}
	return cs
}

func TestMatchStyleWPT(t *testing.T) {
	t.Skip("sketch: MatchStyle is unimplemented")
	cases := append(wptStretchDistanceOverWeightDistance(), wptWeightSearchDirection()...)
	for _, c := range cases {
		m := MatchStyle(c.faces, &c.req)
		if len(m.Faces) == 0 || m.Faces[len(m.Faces)-1] != c.faces[c.want] {
			t.Errorf("%s: wrong face", c.name)
		}
		if m.Width != c.width || m.Weight != c.weight || m.Slant != c.slant {
			t.Errorf("%s: matched %v %v %v, want %v %v %v", c.name, m.Width, m.Weight, m.Slant, c.width, c.weight, c.slant)
		}
	}
}
