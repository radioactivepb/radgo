package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/testfont"
	"git.radon.win/radon/radui-go/v2/text"
)

// TestParaLayoutMatchesLayout checks that laying text out a paragraph
// at a time gives the lines, carets and hit tests of one layout, also
// with a font that has a line gap (as macOS's UI fonts do, #82) and with
// line spacing. Positions are compared up to float rounding: the two
// add the same distances in a different order.
func TestParaLayoutMatchesLayout(t *testing.T) {
	f := testTheme(t, Light).Body()
	s := "First paragraph that is long enough to wrap twice at this width.\n\nשלום world\n" +
		"emoji 🎉 here\n\n"
	o := text.Options{MaxWidth: 140, Align: text.AlignStart}
	gapFont, err := testfont.LineGap()
	if err != nil {
		t.Fatal(err)
	}
	fs, _ := testfont.Fonts()
	gapFace := text.NewFace(f.Size, append([]*text.Font{gapFont}, fs.Regular[1:]...)...)
	if gapFace.Metrics().LineGap == 0 {
		t.Fatal("the line gap font has no line gap")
	}
	spaced := o
	spaced.LineSpacing = 1.5
	for _, tc := range []struct {
		name string
		f    *text.Face
		o    text.Options
	}{{"theme", f, o}, {"line gap", gapFace, o}, {"line gap and spacing", gapFace, spaced}} {
		t.Run(tc.name, func(t *testing.T) { checkParaLayout(t, tc.f, s, tc.o) })
	}

	var c paraCache
	got := c.layout(f, s, o, nil)
	// An edit reshapes only its paragraph.
	before := got.paras[0].lay
	again := c.layout(f, s+"x", o, nil)
	if again.paras[0].lay != before {
		t.Error("unchanged paragraph was laid out again")
	}
}

func checkParaLayout(t *testing.T, f *text.Face, s string, o text.Options) {
	want := f.Layout(s, o)
	var c paraCache
	got := c.layout(f, s, o, nil)
	if !near(got.Height, want.Height) || !near(got.Width, want.Width) {
		t.Fatalf("size %vx%v, want %vx%v", got.Width, got.Height, want.Width, want.Height)
	}
	gl := got.Lines()
	if len(gl) != len(want.Lines) {
		t.Fatalf("%d lines, want %d", len(gl), len(want.Lines))
	}
	for k, w := range want.Lines {
		g := gl[k]
		if g.Start != w.Start || g.End != w.End || !near(g.Y, w.Y) || !near(g.X, w.X) || !near(g.Width, w.Width) {
			t.Errorf("line %d: %d-%d y%v x%v w%v, want %d-%d y%v x%v w%v", k,
				g.Start, g.End, g.Y, g.X, g.Width, w.Start, w.End, w.Y, w.X, w.Width)
		}
		if got.LineEnd(k) != want.LineEnd(k) {
			t.Errorf("line %d end %d, want %d", k, got.LineEnd(k), want.LineEnd(k))
		}
	}
	for i := 0; i <= len(s); i++ {
		gx, gt, gb := got.Caret(i)
		wx, wt, wb := want.Caret(i)
		if !near(gx, wx) || !near(gt, wt) || !near(gb, wb) {
			t.Errorf("caret %d: %v %v %v, want %v %v %v", i, gx, gt, gb, wx, wt, wb)
		}
	}
	// Hit tests away from the line boundaries, where rounding could
	// pick either side.
	for y := -5.0; y < want.Height+10; y += 3 {
		if onBoundary(want, y) {
			continue
		}
		for x := -5.0; x < 160; x += 7 {
			if g, w := got.Index(x, y), want.Index(x, y); g != w {
				t.Errorf("index (%v,%v) = %d, want %d", x, y, g, w)
			}
		}
	}
}

// onBoundary reports whether y is within rounding of where Index moves
// from one line to the next.
func onBoundary(l *text.Layout, y float64) bool {
	for _, ln := range l.Lines {
		if near(y, ln.Y+ln.Descent) {
			return true
		}
	}
	return false
}

// Issue #103: styled paragraphs are spaced as one rich layout spaces
// its lines, with the larger line gap of the faces on the two lines
// that meet, not the base face's gap. Here the bold face has a line
// gap and the base face none.
func TestParaLayoutStyledLineGap(t *testing.T) {
	f := testTheme(t, Light).Body()
	gapFont, err := testfont.LineGap()
	if err != nil {
		t.Fatal(err)
	}
	fs, _ := testfont.Fonts()
	gapFace := text.NewFace(f.Size, append([]*text.Font{gapFont}, fs.Regular[1:]...)...)
	if f.Metrics().LineGap != 0 || gapFace.Metrics().LineGap == 0 {
		t.Fatalf("line gaps %v and %v, want 0 and more", f.Metrics().LineGap, gapFace.Metrics().LineGap)
	}
	paras := []string{"plain one", "bold two", "plain three", "plain four", "mixed bold five"}
	bold := map[int][2]int{1: {0, 8}, 4: {6, 10}}
	st := &paraStyle{
		styles: func(i int, para string) []TextStyle {
			if r, ok := bold[i]; ok {
				return []TextStyle{{Start: r[0], End: r[1], Bold: true}}
			}
			return nil
		},
		faceFor: func(bold, italic bool) *text.Face { return gapFace },
	}
	// The same text as one rich layout.
	var spans []text.Span
	for i, p := range paras {
		if i > 0 {
			spans = append(spans, text.Span{Text: "\n", Style: text.Style{Face: f}})
		}
		r, ok := bold[i]
		if !ok {
			spans = append(spans, text.Span{Text: p, Style: text.Style{Face: f}})
			continue
		}
		for _, sp := range []text.Span{
			{Text: p[:r[0]], Style: text.Style{Face: f}},
			{Text: p[r[0]:r[1]], Style: text.Style{Face: gapFace}},
			{Text: p[r[1]:], Style: text.Style{Face: f}},
		} {
			if sp.Text != "" {
				spans = append(spans, sp)
			}
		}
	}
	s := strings.Join(paras, "\n")
	for _, spacing := range []float64{1, 1.5} {
		o := text.Options{LineSpacing: spacing}
		want := text.LayoutRich(spans, o)
		var c paraCache
		got := c.layout(f, s, o, st)
		gl := got.Lines()
		if len(gl) != len(want.Lines) {
			t.Fatalf("spacing %v: %d lines, want %d", spacing, len(gl), len(want.Lines))
		}
		for k, w := range want.Lines {
			if g := gl[k]; !near(g.Y, w.Y) || g.LineGap != w.LineGap {
				t.Errorf("spacing %v, line %d: y %v gap %v, want y %v gap %v", spacing, k, g.Y, g.LineGap, w.Y, w.LineGap)
			}
		}
		if !near(got.Height, want.Height) {
			t.Errorf("spacing %v: height %v, want %v", spacing, got.Height, want.Height)
		}
	}
}
