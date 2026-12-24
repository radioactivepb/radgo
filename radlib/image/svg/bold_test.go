package svg

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

func TestBoldStrength(t *testing.T) {
	// Each side's share of size/24 at 9 px and below, size/32 from 36 px.
	for _, tc := range []struct{ size, extra float64 }{
		{6, 6.0 / 24}, {9, 9.0 / 24}, {22.5, 22.5 * (1.0/24 + 1.0/32) / 2}, {36, 36.0 / 32}, {200, 200.0 / 32},
	} {
		got := 2 * boldStrength(tc.size, 1000) * tc.size / 1000
		if math.Abs(got-tc.extra) > 1e-9 {
			t.Errorf("size %v: extra %v, want %v", tc.size, got, tc.extra)
		}
	}
}

// contourSegs makes closed contours of straight lines.
func contourSegs(contours ...[]sfnt.Point) []sfnt.Segment {
	var out []sfnt.Segment
	for _, c := range contours {
		out = append(out, sfnt.Segment{Op: sfnt.MoveTo, Args: [3]sfnt.Point{c[0]}})
		for _, p := range c[1:] {
			out = append(out, sfnt.Segment{Op: sfnt.LineTo, Args: [3]sfnt.Point{p}})
		}
	}
	return out
}

func square(x0, y0, x1, y1 float32, clockwise bool) []sfnt.Point {
	p := []sfnt.Point{{X: x0, Y: y0}, {X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y1}}
	if clockwise {
		slices.Reverse(p)
	}
	return p
}

// TestEmbolden checks that outer contours grow and holes shrink, in the
// direction of TrueType outlines and of CFF ones.
func TestEmbolden(t *testing.T) {
	var b emboldener
	for _, cw := range []bool{false, true} {
		in := contourSegs(square(0, 0, 100, 100, cw), square(30, 30, 70, 70, !cw))
		want := contourSegs(square(-5, -5, 105, 105, cw), square(35, 35, 65, 65, !cw))
		if got := b.embolden(in, 5); !slices.Equal(got, want) {
			t.Errorf("clockwise %v:\n got %v\nwant %v", cw, got, want)
		}
		// Two overlapping squares both grow.
		in = contourSegs(square(0, 0, 100, 100, cw), square(50, 50, 150, 150, cw))
		want = contourSegs(square(-5, -5, 105, 105, cw), square(45, 45, 155, 155, cw))
		if got := b.embolden(in, 5); !slices.Equal(got, want) {
			t.Errorf("overlap, clockwise %v:\n got %v\nwant %v", cw, got, want)
		}
	}
	// Of two separate squares, one drawn the wrong way, both grow.
	in2 := contourSegs(square(0, 0, 100, 100, false), square(200, 0, 250, 50, true))
	want2 := contourSegs(square(-5, -5, 105, 105, false), square(195, -5, 255, 55, true))
	if got := b.embolden(in2, 5); !slices.Equal(got, want2) {
		t.Errorf("mixed directions:\n got %v\nwant %v", got, want2)
	}
	// A closing point written twice moves once, and a repeated point
	// with its twin.
	p := square(0, 0, 10, 10, false)
	in := contourSegs(append(p[:2:2], p[1], p[2], p[3], p[0]))
	q := square(-1, -1, 11, 11, false)
	if got, want := b.embolden(in, 1), contourSegs(append(q[:2:2], q[1], q[2], q[3], q[0])); !slices.Equal(got, want) {
		t.Errorf("repeated points:\n got %v\nwant %v", got, want)
	}
}

// TestEmboldenSharp checks that a sharp corner does not shoot out.
func TestEmboldenSharp(t *testing.T) {
	var b emboldener
	tri := contourSegs([]sfnt.Point{{X: 0, Y: 0}, {X: 1000, Y: 5}, {X: 0, Y: 10}})
	for _, s := range b.embolden(tri, 10) {
		if p := s.Args[0]; p.X > 1040 || p.X < -40 || p.Y < -40 || p.Y > 50 {
			t.Errorf("point %v", p)
		}
	}
}

// TestEmboldenHostile feeds outlines no font would have.
func TestEmboldenHostile(t *testing.T) {
	var b emboldener
	same := make([]sfnt.Point, 100_000)
	cases := [][]sfnt.Segment{
		nil,
		contourSegs([]sfnt.Point{{}}),
		contourSegs([]sfnt.Point{{}, {}}),
		contourSegs(same),
		contourSegs(append(same, sfnt.Point{X: 1})),
		contourSegs([]sfnt.Point{{X: -math.MaxFloat32}, {X: math.MaxFloat32}, {Y: math.MaxFloat32}}),
		{{Op: sfnt.LineTo}, {Op: sfnt.CubicTo}},
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 500 {
		var segs []sfnt.Segment
		pt := func() sfnt.Point { return sfnt.Point{X: float32(r.IntN(5)), Y: float32(r.IntN(5))} }
		for range r.IntN(20) {
			segs = append(segs, sfnt.Segment{Op: sfnt.Op(r.IntN(4)), Args: [3]sfnt.Point{pt(), pt(), pt()}})
		}
		cases = append(cases, segs)
	}
	for _, segs := range cases {
		if got := b.embolden(segs, 30); len(got) != len(segs) {
			t.Fatalf("%d segments became %d", len(segs), len(got))
		}
	}
}

// ink is how much a document covers of a 200x100 canvas.
func ink(doc *Document) float64 {
	img := doc.Rasterize(200, 100)
	sum := 0.0
	for y := range 100 {
		for x := range 200 {
			_, _, _, a := img.At(x, y).RGBA()
			sum += float64(a) / 0xFFFF
		}
	}
	return sum
}

func TestSyntheticBold(t *testing.T) {
	text := func(attrs, body string) *Document {
		return buildText(t, `<text x="5" y="70" font-size="60" `+attrs+`>`+body+`</text>`, nil)
	}
	plain := ink(text("", "Hello"))
	bold := ink(text(`font-weight="bold"`, "Hello"))
	if bold < plain*1.1 {
		t.Errorf("bold covers %v, plain %v", bold, plain)
	}
	if w600, w599 := ink(text(`font-weight="600"`, "Hello")), ink(text(`font-weight="599"`, "Hello")); w600 != bold || w599 != plain {
		t.Errorf("600 covers %v and 599 %v; want %v and %v", w600, w599, bold, plain)
	}
	for _, css := range []string{"font-synthesis:none", "font-synthesis-weight:none", "font-synthesis:style"} {
		if got := ink(text(`font-weight="bold" style="`+css+`"`, "Hello")); got != plain {
			t.Errorf("%s: covers %v, want %v", css, got, plain)
		}
	}
	italic := text(`font-style="italic"`, "H")
	upright := textBounds(t, text("", "H"))
	if got := textBounds(t, italic); !(got.W > upright.W+5) {
		t.Errorf("no oblique: %+v", got)
	}
	for _, css := range []string{"font-synthesis:none", "font-synthesis-style:none"} {
		if got := textBounds(t, text(`font-style="italic" style="`+css+`"`, "H")); got != upright {
			t.Errorf("%s: %+v, want %+v", css, got, upright)
		}
	}
	// The advances stay: the second H moves by no more than the outline
	// grows.
	a, b := textBounds(t, text("", "HHHH")), textBounds(t, text(`font-weight="bold"`, "HHHH"))
	if grow := b.W - a.W; grow <= 0 || grow > 60.0/32+0.01 {
		t.Errorf("width grew by %v", grow)
	}
	// The cache of outlines is not the worse for it: the same glyph thin
	// and thick in one document.
	two := buildText(t, `<text x="5" y="70" font-size="60">H<tspan font-weight="bold">H</tspan>H</text>`, nil)
	one := buildText(t, `<text x="5" y="70" font-size="60">HHH</text>`, nil)
	if d := ink(two) - ink(one); d <= 0 || d > (bold-plain)/2 {
		t.Errorf("one bold glyph of three adds %v", d)
	}
}
