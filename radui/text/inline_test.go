package text

import (
	"image/color"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// inlineFace is the face the inline-box tests use: Inter with DejaVu
// for Hebrew.
func inlineFace(t *testing.T) *Face {
	dv, in := testFonts(t)
	return NewFace(14, in, dv)
}

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// TestInlineGeometry checks a box between two words: its place in the
// text, its rectangle, the line's height, carets and hit testing.
func TestInlineGeometry(t *testing.T) {
	f := inlineFace(t)
	box := &Inline{Width: 40, Height: 30}
	spans := []Span{
		{Text: "ab", Style: Style{Face: f}},
		{Text: "alt text is not laid out", Style: Style{Face: f, Inline: box, Data: "pic"}},
		{Text: "cd", Style: Style{Face: f}},
	}
	l := LayoutRich(spans, Options{})
	if want := "ab" + ObjectReplacement + "cd"; l.Text != want {
		t.Fatalf("Text = %q, want %q", l.Text, want)
	}
	if len(l.Lines) != 1 {
		t.Fatalf("%d lines", len(l.Lines))
	}
	ln := l.Lines[0]
	m := f.Metrics()
	if !approx(ln.Ascent, max(m.Ascent, 30)) || !approx(ln.Descent, m.Descent) {
		t.Errorf("line ascent %v descent %v, want %v and %v", ln.Ascent, ln.Descent, max(m.Ascent, 30), m.Descent)
	}
	r, ok := l.InlineRect(1)
	if !ok {
		t.Fatal("InlineRect(1) not ok")
	}
	ab := f.Advance("ab")
	if !approx(r.X, ab) || !approx(r.Y, ln.Y-30) || r.W != 40 || r.H != 30 {
		t.Errorf("box %+v, want X %v Y %v 40x30", r, ab, ln.Y-30)
	}
	if _, ok := l.InlineRect(0); ok {
		t.Error("InlineRect of a text span is ok")
	}
	if _, ok := l.InlineRect(7); ok {
		t.Error("InlineRect out of range is ok")
	}
	// The width counts the box.
	if math.Abs(ln.Width-(ab+40+f.Advance("cd"))) > 0.5 {
		t.Errorf("line width %v, want about %v", ln.Width, ab+40+f.Advance("cd"))
	}
	// Carets: before the box at its left, after it at its right, none
	// inside the replacement character.
	x2, top, bot := l.Caret(2)
	x5, _, _ := l.Caret(5)
	if !approx(x2, r.X) || !approx(x5, r.X+40) {
		t.Errorf("carets around the box at %v and %v, want %v and %v", x2, x5, r.X, r.X+40)
	}
	if !approx(top, ln.Y-ln.Ascent) || !approx(bot, ln.Y+ln.Descent) {
		t.Errorf("caret from %v to %v, want the line's %v to %v", top, bot, ln.Y-ln.Ascent, ln.Y+ln.Descent)
	}
	xs := l.LineCarets(0)
	if !math.IsNaN(xs[3]) || !math.IsNaN(xs[4]) {
		t.Errorf("carets inside U+FFFC: %v %v", xs[3], xs[4])
	}
	// Hit testing: the box is span 1; its left half maps to before it,
	// its right half to after it.
	cy := r.Y + r.H/2
	if k := l.SpanAt(r.X+5, cy); k != 1 {
		t.Errorf("SpanAt in the box = %d", k)
	}
	if i := l.Index(r.X+5, cy); i != 2 {
		t.Errorf("Index in the box's left half = %d, want 2", i)
	}
	if i := l.Index(r.X+35, cy); i != 5 {
		t.Errorf("Index in the box's right half = %d, want 5", i)
	}
	if k := l.SpanOf(3); k != 1 {
		t.Errorf("SpanOf inside the box = %d", k)
	}
	if k := l.SpanOf(5); k != 2 {
		t.Errorf("SpanOf after the box = %d", k)
	}
}

// TestInlineDescent checks a box reaching below the baseline and one
// raised off it.
func TestInlineDescent(t *testing.T) {
	f := inlineFace(t)
	m := f.Metrics()
	for _, d := range []float64{12, -5} {
		l := LayoutRich([]Span{
			{Text: "x", Style: Style{Face: f}},
			{Style: Style{Face: f, Inline: &Inline{Width: 10, Height: 40, Descent: d}}},
		}, Options{})
		ln := l.Lines[0]
		if !approx(ln.Ascent, max(m.Ascent, 40-d)) || !approx(ln.Descent, max(m.Descent, d)) {
			t.Errorf("descent %v: line %v/%v, want %v/%v", d, ln.Ascent, ln.Descent, max(m.Ascent, 40-d), max(m.Descent, d))
		}
		r, _ := l.InlineRect(1)
		if !approx(r.Y+r.H, ln.Y+d) {
			t.Errorf("descent %v: box bottom %v, want %v", d, r.Y+r.H, ln.Y+d)
		}
		if !approx(l.Height, ln.Y+ln.Descent) {
			t.Errorf("descent %v: height %v", d, l.Height)
		}
	}
}

// TestInlineDescentClamped checks that a huge Descent is clamped to
// [-Height, Height] (#108 review), so the box neither sits far below
// the baseline nor makes the line enormously tall.
func TestInlineDescentClamped(t *testing.T) {
	f := inlineFace(t)
	for _, c := range []struct{ d, want float64 }{{1e308, 40}, {-1e308, -40}, {50, 40}, {-41, -40}} {
		l := LayoutRich([]Span{
			{Text: "x", Style: Style{Face: f}},
			{Style: Style{Face: f, Inline: &Inline{Width: 10, Height: 40, Descent: c.d}}},
		}, Options{})
		ln := l.Lines[0]
		r, _ := l.InlineRect(1)
		if !approx(r.Y+r.H, ln.Y+c.want) {
			t.Errorf("descent %v: box bottom %v, want %v", c.d, r.Y+r.H, ln.Y+c.want)
		}
		if l.Height > 200 {
			t.Errorf("descent %v: height %v", c.d, l.Height)
		}
	}
}

// TestInlineLineHeight checks that only the line holding a tall box
// grows, and the line after it moves down by as much.
func TestInlineLineHeight(t *testing.T) {
	f := inlineFace(t)
	plain := LayoutRich([]Span{{Text: "one\ntwo\nthree", Style: Style{Face: f}}}, Options{})
	l := LayoutRich([]Span{
		{Text: "one\ntwo ", Style: Style{Face: f}},
		{Style: Style{Face: f, Inline: &Inline{Width: 20, Height: 100}}},
		{Text: "\nthree", Style: Style{Face: f}},
	}, Options{})
	if len(l.Lines) != 3 || len(plain.Lines) != 3 {
		t.Fatalf("%d and %d lines", len(l.Lines), len(plain.Lines))
	}
	if !approx(l.Lines[0].Y, plain.Lines[0].Y) {
		t.Errorf("first line moved: %v vs %v", l.Lines[0].Y, plain.Lines[0].Y)
	}
	grow := 100 - plain.Lines[1].Ascent
	if !approx(l.Lines[1].Y, plain.Lines[1].Y+grow) || !approx(l.Lines[2].Y, plain.Lines[2].Y+grow) {
		t.Errorf("baselines %v %v, want %v %v", l.Lines[1].Y, l.Lines[2].Y, plain.Lines[1].Y+grow, plain.Lines[2].Y+grow)
	}
}

// TestInlineWrap checks that a box is never split, moves to the next
// line when it does not fit, and allows breaks on both sides even
// without spaces.
func TestInlineWrap(t *testing.T) {
	f := inlineFace(t)
	word := f.Advance("word")
	pic := func(w float64) Span { return Span{Style: Style{Face: f, Inline: &Inline{Width: w, Height: 10}}} }
	// "word" box "word" with no spaces, at a width that holds one word
	// and the box but not all three.
	spans := []Span{{Text: "word", Style: Style{Face: f}}, pic(30), {Text: "word", Style: Style{Face: f}}}
	l := LayoutRich(spans, Options{MaxWidth: word + 35})
	if len(l.Lines) != 2 {
		t.Fatalf("%d lines, want 2", len(l.Lines))
	}
	if l.Lines[1].Start != 7 {
		t.Errorf("second line starts at %d, want 7 (after the box)", l.Lines[1].Start)
	}
	// Narrower: the box does not fit after the word and goes down.
	l = LayoutRich(spans, Options{MaxWidth: word + 10})
	if len(l.Lines) < 2 || l.Lines[1].Start != 4 {
		t.Fatalf("lines %v, want the second to start at the box", lineStarts(l.Layout))
	}
	for i, ln := range l.Lines {
		if ln.Width > word+10+1e-9 {
			t.Errorf("line %d is %v wide", i, ln.Width)
		}
	}
	// A box wider than the line sits alone on its line and is not cut.
	l = LayoutRich([]Span{{Text: "a b ", Style: Style{Face: f}}, pic(500), {Text: " c d", Style: Style{Face: f}}}, Options{MaxWidth: 100})
	r, _ := l.InlineRect(1)
	if r.W != 500 {
		t.Errorf("wide box %+v", r)
	}
	found := false
	for _, ln := range l.Lines {
		if ln.Start == 4 {
			found = true
			if vis := trimSpace(l.Text, ln.Start, trimNewline(l.Text, ln.Start, ln.End)); vis != 7 {
				t.Errorf("the wide box's line holds %q", l.Text[ln.Start:ln.End])
			}
		}
	}
	if !found {
		t.Errorf("no line starts at the wide box: %v", lineStarts(l.Layout))
	}
	// Many boxes in a row wrap between them.
	var row []Span
	for range 10 {
		row = append(row, pic(30))
	}
	l = LayoutRich(row, Options{MaxWidth: 100})
	if len(l.Lines) != 4 {
		t.Errorf("10 boxes of 30 at width 100: %d lines, want 4", len(l.Lines))
	}
	for i := range row {
		r, _ := l.InlineRect(i)
		if want := float64(i%3) * 30; !approx(r.X, want) {
			t.Errorf("box %d at x %v, want %v", i, r.X, want)
		}
	}
}

func lineStarts(l *Layout) []int {
	var out []int
	for _, ln := range l.Lines {
		out = append(out, ln.Start)
	}
	return out
}

// TestInlineRTL checks a box inside right-to-left text: it reads in
// the paragraph's order and its caret is at its right edge.
func TestInlineRTL(t *testing.T) {
	f := inlineFace(t)
	l := LayoutRich([]Span{
		{Text: "שלום ", Style: Style{Face: f}},
		{Style: Style{Face: f, Inline: &Inline{Width: 30, Height: 10}}},
		{Text: " עולם", Style: Style{Face: f}},
	}, Options{})
	ln := l.Lines[0]
	if !ln.RTL {
		t.Fatal("line is not right to left")
	}
	r, _ := l.InlineRect(1)
	start := strings.Index(l.Text, ObjectReplacement)
	first := strings.Index(l.Text, "ש")
	xFirst, _, _ := l.Caret(first)
	// The first word is at the right, so the box is left of it.
	if r.X+r.W > xFirst+1e-6 {
		t.Errorf("box %+v not left of the first word's caret %v", r, xFirst)
	}
	if x, _, _ := l.Caret(start); !approx(x, r.X+r.W) {
		t.Errorf("caret before the box at %v, want its right edge %v", x, r.X+r.W)
	}
	if i := l.Index(r.X+r.W-3, r.Y+5); i != start {
		t.Errorf("Index near the box's right edge = %d, want %d", i, start)
	}
}

// TestInlineBadSizes checks that NaN, infinite and negative sizes lay
// out as empty boxes.
func TestInlineBadSizes(t *testing.T) {
	f := inlineFace(t)
	for _, in := range []Inline{{Width: math.NaN(), Height: math.Inf(1), Descent: math.NaN()}, {Width: -5, Height: -5, Descent: math.Inf(-1)}} {
		l := LayoutRich([]Span{{Text: "a", Style: Style{Face: f}}, {Style: Style{Face: f, Inline: &in}}}, Options{MaxWidth: 50})
		r, _ := l.InlineRect(1)
		if r.W != 0 || r.H != 0 || math.IsNaN(l.Height) || math.IsInf(l.Height, 0) {
			t.Errorf("%+v: box %+v, height %v", in, r, l.Height)
		}
	}
}

// TestInlineDraw checks that DrawRich fills a box's background and
// draws nothing else in it.
func TestInlineDraw(t *testing.T) {
	f := inlineFace(t)
	l := LayoutRich([]Span{
		{Text: "a", Style: Style{Face: f}},
		{Text: "zzz", Style: Style{Face: f, Inline: &Inline{Width: 20, Height: 20}, Background: gfx.RGB(255, 0, 0), Underline: true}},
	}, Options{})
	s := gfx.NewSurface(100, 60)
	s.Clear(gfx.RGB(255, 255, 255))
	NewRenderer().DrawRich(s, l, 5, 5, gfx.RGB(0, 0, 0))
	r, _ := l.InlineRect(1)
	for _, p := range [][2]float64{{r.X + 2, r.Y + 2}, {r.X + 10, r.Y + 10}, {r.X + 18, r.Y + 18}} {
		c := color.RGBAModel.Convert(s.At(int(5+p[0]), int(5+p[1]))).(color.RGBA)
		if c.R != 255 || c.G != 0 || c.B != 0 {
			t.Errorf("pixel at %v is %v, want the red background", p, c)
		}
	}
}
