package widget

import (
	"image/color"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// lineIcon is the gutter icon Paint draws on the shown line ln.
func lineIcon(c *CodeEditor, ln int) (GutterMarkKind, gfx.Color) {
	first, last := c.lineAtY(0), c.lineAtY(c.rect.H)
	marks := c.gutterMarks(c.Theme(), first, last)
	if marks == nil {
		return 0, gfx.Color{}
	}
	m := marks[c.lineIndex(ln)-c.lineIndex(first)]
	return m.icon, m.iconCol
}

// The first line of a closed fold shows the most severe diagnostic of
// the lines it hides (issue #501).
func TestCodeEditorFoldDiagnostics(t *testing.T) {
	c, _, _ := newTestCode(t, foldSrc)
	c.MarkerColumn = true
	c.SetFoldRanges(foldRanges)
	own := gfx.RGB(1, 2, 3)
	for _, tc := range []struct {
		name  string
		marks []GutterMark
		want  GutterMarkKind
	}{
		{"none", nil, 0},
		{"info", []GutterMark{{Line: 3, Kind: GutterInfo}}, GutterInfo},
		{"most severe", []GutterMark{{Line: 3, Kind: GutterInfo}, {Line: 5, Kind: GutterError}, {Line: 6, Kind: GutterWarning}}, GutterError},
		{"last hidden line", []GutterMark{{Line: 6, Kind: GutterWarning}}, GutterWarning},
		{"after the fold", []GutterMark{{Line: 7, Kind: GutterError}}, 0},
		{"worse than its own", []GutterMark{{Line: 2, Kind: GutterInfo}, {Line: 4, Kind: GutterError}}, GutterError},
		{"its own is worse", []GutterMark{{Line: 2, Kind: GutterError}, {Line: 4, Kind: GutterWarning}}, GutterError},
		{"its own breakpoint stays", []GutterMark{{Line: 2, Kind: GutterBreakpoint}, {Line: 4, Kind: GutterError}}, GutterBreakpoint},
		{"a hidden breakpoint is not the line's", []GutterMark{{Line: 4, Kind: GutterBreakpoint}}, 0},
		{"a change bar is not a diagnostic", []GutterMark{{Line: 4, Kind: GutterModified}}, 0},
	} {
		c.SetGutterMarks("d", tc.marks)
		c.Fold(2)
		if got, _ := lineIcon(c, 2); got != tc.want {
			t.Errorf("%s: icon %v, want %v", tc.name, got, tc.want)
		}
		c.UnfoldAll()
	}

	// Across sets, in a fold inside a fold, with a colour of its own.
	c.SetGutterMarks("d", []GutterMark{{Line: 3, Kind: GutterWarning}})
	c.SetGutterMarks("e", []GutterMark{{Line: 5, Kind: GutterError, Color: own}, {Line: 10, Kind: GutterInfo}})
	c.FoldAll()
	if k, col := lineIcon(c, 2); k != GutterError || col != own {
		t.Errorf("outer fold: %v %v", k, col)
	}
	if k, _ := lineIcon(c, 9); k != GutterInfo {
		t.Errorf("second fold: %v", k)
	}
	c.Unfold(2)
	if k, _ := lineIcon(c, 2); k != 0 {
		t.Errorf("opened: line 2 has %v", k)
	}
	if k, col := lineIcon(c, 4); k != GutterError || col != own {
		t.Errorf("inner fold: %v %v", k, col)
	}

	// The marks follow edits.
	c.Replace(0, 0, "// one\n// two\n")
	if k, _ := lineIcon(c, 6); k != GutterError {
		t.Errorf("after an edit: %v", k)
	}
	if k, _ := lineIcon(c, 11); k != GutterInfo {
		t.Errorf("after an edit, second fold: %v", k)
	}
}

// Resting on the gutter or the "…" of a closed fold says what it hides.
func TestCodeEditorFoldDiagnosticTips(t *testing.T) {
	c, r, h := newTestCode(t, foldSrc)
	c.MarkerColumn = true
	c.SetFoldRanges(foldRanges)
	c.SetGutterMarks("d", []GutterMark{
		{Line: 2, Kind: GutterInfo, Tip: "on the line"},
		{Line: 3, Kind: GutterWarning, Tip: "unused a"},
		{Line: 4, Kind: GutterBreakpoint, Tip: "a breakpoint"},
		{Line: 5, Kind: GutterError, Tip: "bad a++"},
	})
	at := func(x float64, ln int) string {
		_, oy := c.origin()
		return c.tipAt(gfx.Point{X: x, Y: oy + c.lineTop(ln) + c.lineH()/2})
	}
	dots := func(ln int) float64 { m := c.foldMark(ln); return m.X + m.W/2 }
	c.Fold(2)
	r.Paint(h.Framebuffer())
	if got, want := at(c.markerX()+2, 2), "on the line\n6: bad a++\n4: unused a"; got != want {
		t.Errorf("gutter: %q, want %q", got, want)
	}
	if got, want := at(dots(2), 2), "6: bad a++\n4: unused a"; got != want {
		t.Errorf("fold mark: %q, want %q", got, want)
	}
	c.UnfoldAll()
	if got := at(c.markerX()+2, 2); got != "on the line" {
		t.Errorf("open: %q", got)
	}

	// A fold with many says the worst few, and how many more.
	var many []GutterMark
	for ln := 3; ln <= 6; ln++ {
		many = append(many, GutterMark{Line: ln, Kind: GutterWarning, Tip: "w"},
			GutterMark{Line: ln, Kind: GutterError, Tip: strings.Repeat("e", ln)})
	}
	c.SetGutterMarks("d", many)
	c.Fold(2)
	got := strings.Split(at(c.markerX()+2, 2), "\n")
	want := []string{"4: eee", "5: eeee", "6: eeeee", "7: eeeeee", "4: w", "+3"}
	if !slices.Equal(got, want) {
		t.Errorf("many: %q, want %q", got, want)
	}

	// Marks with no tips say nothing.
	c.SetGutterMarks("d", []GutterMark{{Line: 3, Kind: GutterError}})
	if got := at(c.markerX()+2, 2); got != "" {
		t.Errorf("no tip: %q", got)
	}
}

// The "…" takes the colour of the worst diagnostic it stands for, so it
// shows too on a line with a breakpoint, or with no line numbers and no
// marker column.
func TestCodeEditorFoldDiagnosticDots(t *testing.T) {
	c, r, h := newTestCode(t, foldSrc)
	c.HideLineNumbers = true
	c.SetFoldRanges(foldRanges)
	c.Fold(2)
	pixel := func() color.Color {
		r.Paint(h.Framebuffer())
		wr, m := c.WindowRect(), c.foldMark(2)
		return h.Framebuffer().At(int(wr.X+m.X+3), int(wr.Y+m.Y+3))
	}
	plain := pixel()
	c.SetGutterMarks("d", []GutterMark{{Line: 2, Kind: GutterError}, {Line: 3, Kind: GutterBreakpoint}})
	if pixel() != plain {
		t.Error("coloured for a breakpoint or the line's own error")
	}
	c.SetGutterMarks("d", []GutterMark{{Line: 3, Kind: GutterWarning}})
	warn := pixel()
	c.SetGutterMarks("d", []GutterMark{{Line: 3, Kind: GutterWarning}, {Line: 5, Kind: GutterError}})
	bad := pixel()
	if warn == plain || bad == plain || bad == warn {
		t.Errorf("plain %v, warning %v, error %v", plain, warn, bad)
	}
}

// Many diagnostics in folded lines: a repaint and a pointer move must
// not go through them all.
func BenchmarkCodeEditorFoldDiagnostics(b *testing.B) {
	const n = 100_000
	c := NewCodeEditor()
	c.SetText("func f() {\n" + strings.Repeat("\tx++\n", n) + "}\n")
	r, h := newTestRoot(b, 600, 400, c)
	c.MarkerColumn = true
	c.SetFoldRanges([]FoldRange{{Start: 0, End: n}})
	marks := make([]GutterMark, n)
	for i := range marks {
		marks[i] = GutterMark{Line: i + 1, Kind: GutterWarning, Tip: "unused"}
	}
	c.SetGutterMarks("d", marks)
	c.Fold(0)
	benchFrame(b, r, h)
	b.Run("paint", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			lineIcon(c, 0)
		}
	})
	b.Run("tip", func(b *testing.B) {
		b.ReportAllocs()
		_, oy := c.origin()
		for range b.N {
			c.tipAt(gfx.Point{X: 2, Y: oy + c.lineH()/2})
		}
	})
}
