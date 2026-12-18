package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/text/buffer"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

// codeMarksLines returns the lines of the marks of set.
func codeMarksLines(c *CodeEditor, set string) []int {
	var out []int
	for _, m := range c.GutterMarks(set) {
		out = append(out, m.Line)
	}
	return out
}

// codeMarksLineY returns the window y of the middle of line ln.
func codeMarksLineY(c *CodeEditor, ln int) float64 {
	_, oy := c.origin()
	return c.WindowRect().Y + oy + (float64(ln)+0.5)*c.lineH()
}

func TestCodeEditorGutterMarksFollowEdits(t *testing.T) {
	c, r, h := newTestCode(t, "a\nb\nc\nd\ne")
	c.SetGutterMarks("bp", []GutterMark{
		{Line: 3, Kind: GutterBreakpoint},
		{Line: 1, Kind: GutterBreakpoint, Tip: "one"},
		{Line: 99, Kind: GutterBreakpoint}, // past the end: dropped
	})
	if got := codeMarksLines(c, "bp"); len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Fatalf("marks at %v, want [1 3]", got)
	}
	// A line inserted above both moves them down; Enter at the start of
	// a marked line takes the mark along with the text.
	c.Replace(0, 0, "top\n")
	if got := codeMarksLines(c, "bp"); got[0] != 2 || got[1] != 4 {
		t.Fatalf("after insert: %v, want [2 4]", got)
	}
	ls := c.Buffer().LineStart(2)
	c.Replace(ls, ls, "\n")
	if got := codeMarksLines(c, "bp"); got[0] != 3 || got[1] != 5 {
		t.Fatalf("after Enter at line start: %v, want [3 5]", got)
	}
	// Undo moves them back.
	c.Undo()
	c.Undo()
	if got := codeMarksLines(c, "bp"); got[0] != 1 || got[1] != 3 {
		t.Fatalf("after undo: %v, want [1 3]", got)
	}
	// Removing the marked line moves its mark to where the removal was:
	// the start of the line that followed.
	c.Replace(c.Buffer().LineStart(3), c.Buffer().LineStart(4), "")
	if got := codeMarksLines(c, "bp"); got[1] != 3 || c.lineText(3) != "e" {
		t.Fatalf("after removing the line: %v", got)
	}
	// Sets are separate; nil removes one; SetText removes all.
	c.SetGutterMarks("diag", []GutterMark{{Line: 0, Kind: GutterError, Tip: "bad"}})
	c.SetGutterMarks("bp", nil)
	if c.GutterMarks("bp") != nil || len(c.GutterMarks("diag")) != 1 {
		t.Fatal("sets not kept apart")
	}
	r.Frame()
	r.Paint(h.Framebuffer())
	c.SetText("x")
	if c.GutterMarks("diag") != nil {
		t.Fatal("SetText kept the marks")
	}
}

func TestCodeEditorGutterClick(t *testing.T) {
	c, r, h := newTestCode(t, "a\nb\nc")
	w0 := c.gutterW()
	c.MarkerColumn = true
	r.Frame()
	if w := c.gutterW(); w <= w0 {
		t.Fatalf("gutter %v wide with the marker column, %v without", w, w0)
	}
	type hit struct {
		line int
		b    window.Button
	}
	var got []hit
	c.OnGutterClick = func(line int, b window.Button) { got = append(got, hit{line, b}) }
	wr := c.WindowRect()
	click(r, wr.X+c.markerX()+2, codeMarksLineY(c, 2))
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: wr.X + 2, Y: codeMarksLineY(c, 1)})
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: false, X: wr.X + 2, Y: codeMarksLineY(c, 1)})
	if len(got) != 2 || got[0] != (hit{2, window.ButtonLeft}) || got[1] != (hit{1, window.ButtonRight}) {
		t.Fatalf("clicks %v", got)
	}
	if s, e := c.Selection(); s != 0 || e != 0 {
		t.Errorf("a marker click selected %d-%d", s, e)
	}
	// Below the last line: no call.
	click(r, wr.X+c.markerX()+2, codeMarksLineY(c, 8))
	if len(got) != 2 {
		t.Errorf("click below the text reported line %d", got[len(got)-1].line)
	}
	// The line numbers still select their line.
	click(r, wr.X+c.gutterW()-4, codeMarksLineY(c, 1))
	if s, e := c.Selection(); s != 2 || e != 4 {
		t.Errorf("line number click selected %d-%d, want 2-4", s, e)
	}
	c.SetGutterMarks("x", []GutterMark{
		{Line: 0, Kind: GutterWarning}, {Line: 0, Kind: GutterBreakpoint},
		{Line: 1, Kind: GutterAdded}, {Line: 2, Kind: GutterDeleted, Color: gfx.RGB(1, 2, 3)},
		{Line: 2, Kind: GutterInfo}, {Line: 1, Kind: GutterError},
	})
	lm := c.gutterMarks(c.Theme(), 0, 2)
	if lm[0].icon != GutterBreakpoint || lm[1].icon != GutterError || lm[1].bar != GutterAdded ||
		!lm[2].del || lm[2].delCol != gfx.RGB(1, 2, 3) || lm[2].icon != GutterInfo {
		t.Errorf("line marks %+v", lm)
	}
	r.Paint(h.Framebuffer())
	c.SetDirection(DirRTL)
	r.Frame()
	r.Paint(h.Framebuffer())
}

func TestCodeEditorDecorations(t *testing.T) {
	c, r, h := newTestCode(t, "alpha beta gamma\nsecond line\nthird")
	red := gfx.RGB(200, 0, 0)
	band := gfx.RGBA(0, 0, 200, 40)
	c.SetDecorations("diag", []CodeDecoration{
		{Start: 6, End: 10, Style: TextStyle{Wavy: red}, Tip: "unknown beta"},
		{Start: 17, End: 18, WholeLine: true, Style: TextStyle{Background: band}, Tip: "stopped"},
	})
	st, _ := c.lineStyles(0, c.lineText(0))
	if len(st) != 1 || st[0].Start != 6 || st[0].End != 10 || st[0].Wavy != red {
		t.Fatalf("line 0 styles %+v", st)
	}
	if b := c.lineBands(0, 2); b == nil || b[0].A != 0 || b[1] != band || b[2].A != 0 {
		t.Fatalf("bands %v", b)
	}
	// Typing inside widens the range; at its ends it does not.
	c.Replace(8, 8, "XX")
	c.Replace(6, 6, "<")
	c.Replace(13, 13, ">")
	if d := c.Decorations("diag"); d[0].Start != 7 || d[0].End != 13 || c.Text()[7:13] != "beXXta" {
		t.Fatalf("after typing: %+v in %q", d[0], c.Text())
	}
	// Deleting the text leaves an empty range, which shows nothing.
	c.Replace(5, 15, "")
	if d := c.Decorations("diag"); d[0].Start != d[0].End {
		t.Fatalf("after delete: %+v", d[0])
	}
	if st, _ := c.lineStyles(0, c.lineText(0)); len(st) != 0 {
		t.Fatalf("empty range styled: %+v", st)
	}
	r.Frame()
	r.Paint(h.Framebuffer())
	c.SetDecorations("diag", nil)
	if c.Decorations("diag") != nil || len(c.decoSets) != 0 {
		t.Fatal("nil did not remove the set")
	}
}

func TestCodeEditorDecorationOverlap(t *testing.T) {
	c, _, _ := newTestCode(t, "0123456789\nabcdefghij\nklm")
	var ds []CodeDecoration
	ds = append(ds, CodeDecoration{Start: 2, End: 25, Style: TextStyle{Underline: true}}) // three lines
	for i := 0; i < 50; i++ {
		ds = append(ds, CodeDecoration{Start: 12 + i%8, End: 14 + i%8, Style: TextStyle{Color: gfx.RGB(uint8(i), 0, 0)}})
	}
	c.SetDecorations("a", ds)
	c.SetDecorations("b", []CodeDecoration{{Start: 22, End: 22, Style: TextStyle{Wavy: gfx.RGB(1, 1, 1)}}})
	for ln := 0; ln < 3; ln++ {
		st, _ := c.lineStyles(ln, c.lineText(ln))
		for i, s := range st {
			if s.Start >= s.End || (i > 0 && s.Start < st[i-1].End) || !s.Underline && ln < 2 {
				t.Fatalf("line %d styles overlap or miss the underline: %+v", ln, st)
			}
		}
	}
	// each finds exactly the overlapping ones.
	n := 0
	c.decoSets[0].each(0, 5, func(*codeDeco) { n++ })
	if n != 1 {
		t.Errorf("%d decorations touch line 0, want 1", n)
	}
}

func TestCodeEditorTips(t *testing.T) {
	c, r, _ := newTestCode(t, "alpha beta\nsecond")
	c.MarkerColumn = true
	r.Frame()
	c.SetGutterMarks("d", []GutterMark{{Line: 1, Kind: GutterError, Tip: "first"}, {Line: 1, Kind: GutterWarning, Tip: strings.Repeat("w", 2*codeTipLimit)}})
	c.SetDecorations("d", []CodeDecoration{{Start: 6, End: 10, Style: TextStyle{Wavy: gfx.RGB(1, 0, 0)}, Tip: "beta?"}})
	_, oy := c.origin()
	y1 := oy + 1.5*c.lineH()
	tip := c.tipAt(gfx.Point{X: 2, Y: y1})
	if !strings.HasPrefix(tip, "first\nwww") || len(tip) > codeTipLimit+20 {
		t.Errorf("gutter tip %.20q (%d bytes)", tip, len(tip))
	}
	ox, _ := c.origin()
	y0 := oy + 0.5*c.lineH()
	if tip := c.tipAt(gfx.Point{X: ox + c.caretX(0, 7), Y: y0}); tip != "beta?" {
		t.Errorf("text tip %q", tip)
	}
	if tip := c.tipAt(gfx.Point{X: ox + c.caretX(0, 2), Y: y0}); tip != "" {
		t.Errorf("tip off the range %q", tip)
	}
	// Resting on it shows the tip after a while.
	wr := c.WindowRect()
	move(r, wr.X+ox+c.caretX(0, 7), wr.Y+y0)
	if c.tipText != "beta?" || r.tipFor != Widget(c) {
		t.Fatalf("hover tip %q", c.tipText)
	}
	move(r, wr.X+ox+c.caretX(0, 2), wr.Y+y0)
	if c.tipText != "" || r.tipFor == Widget(c) {
		t.Fatalf("tip kept off the range: %q", c.tipText)
	}
}

func TestCodeEditorMatchingBracket(t *testing.T) {
	src := "f(a[1], {b: (c)})\n) x ("
	c, r, h := newTestCode(t, src)
	for _, tc := range []struct {
		caret, a, b int
		ok          bool
	}{
		{1, 1, 16, true},   // before "(": after the caret wins
		{2, 1, 16, true},   // after "(" with "a" after it
		{17, 1, 16, true},  // after the last ")"
		{8, 8, 15, true},   // before "{"
		{12, 12, 14, true}, // before the inner "("
		{0, 0, 0, false},   // "f", no bracket
		{18, 0, 0, false},  // ")" whose "(" is taken
		{23, 0, 0, false},  // after an unclosed "("
	} {
		c.Select(tc.caret, tc.caret)
		a, b, ok := c.MatchingBracket()
		if ok != tc.ok || ok && (a != tc.a || b != tc.b) {
			t.Errorf("caret %d: %d,%d,%v want %d,%d,%v", tc.caret, a, b, ok, tc.a, tc.b, tc.ok)
		}
	}
	c.Select(1, 1)
	r.Frame()
	r.Paint(h.Framebuffer())
	// A match beyond the reach is not looked for.
	c.SetText("(" + strings.Repeat(" ", codeBracketScan+10) + ")")
	if _, _, ok := c.MatchingBracket(); ok {
		t.Error("matched past codeBracketScan")
	}
	c.SetText("(" + strings.Repeat("[]", 1000) + ")")
	c.Select(c.Buffer().Len(), c.Buffer().Len())
	if a, b, ok := c.MatchingBracket(); !ok || a != 0 || b != 2001 {
		t.Errorf("backward: %d %d %v", a, b, ok)
	}
}

func TestCodeEditorGoToLine(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 500; i++ {
		sb.WriteString("line ü\n")
	}
	c, r, _ := newTestCode(t, sb.String())
	c.GoToLine(300)
	if s, _ := c.Selection(); s != c.Buffer().LineStart(300) {
		t.Fatalf("caret %d, want line 300", s)
	}
	mid := c.Offset().Y + c.rect.H/2
	if y := 300 * c.lineH(); y < mid-2*c.lineH() || y > mid+2*c.lineH() {
		t.Errorf("line 300 at %v, view middle %v", y, mid)
	}
	c.GoToLine(-5)
	if s, _ := c.Selection(); s != 0 {
		t.Errorf("clamped to %d", s)
	}
	c.ShowGoToLine()
	if c.goClose == nil {
		t.Fatal("no field")
	}
	typeText(r, "12:7x")
	press(r, window.KeyEnter, 0)
	r.Frame()
	if c.goClose != nil {
		t.Fatal("field still open")
	}
	want := c.Buffer().LineStart(11) + len("line ü")
	if s, _ := c.Selection(); s != want {
		t.Errorf("12:7 went to %d, want %d", s, want)
	}
	if r.Focus() != Widget(c) {
		t.Errorf("focus %T after the field closed", r.Focus())
	}
	c.ShowGoToLine()
	press(r, window.KeyEscape, 0)
	if c.goClose != nil {
		t.Error("Escape left the field open")
	}
}

func TestCodeParseGoTo(t *testing.T) {
	for _, tc := range []struct {
		in        string
		line, col int
		ok        bool
	}{
		{"12", 12, 1, true}, {" 3:4 ", 3, 4, true}, {"3:", 3, 1, true},
		{"0", 0, 0, false}, {"", 0, 0, false}, {":4", 0, 0, false}, {"2:0", 0, 0, false},
		{"99999999999999999999999", 0, 0, false}, {"a", 0, 0, false},
	} {
		l, cl, ok := codeParseGoTo(tc.in)
		if ok != tc.ok || ok && (l != tc.line || cl != tc.col) {
			t.Errorf("%q: %d %d %v", tc.in, l, cl, ok)
		}
	}
}

// TestCodeEditorLongLineDecorated checks that decorations and bracket
// matching keep the long-line work of TestCodeEditorLongLineWork:
// typing lays out only the chunks near the edit and moving the caret
// none.
func TestCodeEditorLongLineDecorated(t *testing.T) {
	c, r, h := newTestCode(t, longLine(2<<20))
	n := c.Buffer().Len()
	mid := n / 2
	var ds []CodeDecoration
	for i := 0; i < 200; i++ {
		p := i * n / 200
		ds = append(ds, CodeDecoration{Start: p, End: p + 7, Style: TextStyle{Wavy: gfx.RGB(200, 0, 0)}, Tip: "x"})
	}
	c.SetDecorations("diag", ds)
	c.SetGutterMarks("bp", []GutterMark{{Line: 0, Kind: GutterBreakpoint}})
	c.MarkerColumn = true
	c.Select(mid, mid)
	r.Frame()
	r.Paint(h.Framebuffer())
	for i := 0; i < 20; i++ {
		lays := c.chunkLays
		longs := c.longLays
		typeText(r, "x(")
		r.Frame()
		r.Paint(h.Framebuffer())
		if k := c.chunkLays - lays; k > 4 {
			t.Fatalf("keystroke %d laid out %d chunks", i, k)
		}
		if c.longLays != longs {
			t.Fatalf("keystroke %d laid out the whole line", i)
		}
		press(r, window.KeyLeft, 0)
		lays = c.chunkLays
		press(r, window.KeyRight, 0)
		r.Frame()
		r.Paint(h.Framebuffer())
		if k := c.chunkLays - lays; k > 0 {
			t.Fatalf("caret move %d laid out %d chunks", i, k)
		}
	}
	if d := c.Decorations("diag"); d[100].Start != 100*n/200+40 {
		t.Errorf("decoration after the edits at %d, want %d", d[100].Start, 100*n/200+40)
	}
	// New decorations restyle the chunks they touch, not the line.
	r.Frame()
	r.Paint(h.Framebuffer())
	longs, lays := c.longLays, c.chunkLays
	p := c.caret.Offset() - 10
	c.SetDecorations("diag", []CodeDecoration{{Start: p, End: p + 5, Style: TextStyle{Wavy: gfx.RGB(0, 0, 200)}}})
	r.Frame()
	r.Paint(h.Framebuffer())
	if c.longLays != longs || c.chunkLays-lays > 2 {
		t.Errorf("new decorations: %d whole layouts, %d chunks", c.longLays-longs, c.chunkLays-lays)
	}
	if m := c.row(0).marks; len(m) != 1 || m[0].start != p {
		t.Errorf("row marks %+v, want one at %d", m, p)
	}
}

// FuzzCodeAdjust checks that codeAdjust moves an offset as a
// buffer.Mark of the same bias moves.
func FuzzCodeAdjust(f *testing.F) {
	f.Add(5, 3, 2, "xy", true)
	f.Add(3, 3, 0, "x", false)
	f.Add(0, 0, 10, "", true)
	f.Fuzz(func(t *testing.T, mark, off, del int, ins string, after bool) {
		const n = 20
		b := buffer.NewString(strings.Repeat("a", n))
		mark, off = codeMarksAbs(mark)%(n+1), codeMarksAbs(off)%(n+1)
		del = codeMarksAbs(del) % (n - off + 1)
		bias := buffer.Before
		if after {
			bias = buffer.After
		}
		m := b.NewMark(mark, bias)
		var ch buffer.Change
		b.Watch(func(c buffer.Change) { ch = c })
		b.ReplaceString(off, del, ins)
		if del == 0 && ins == "" {
			return
		}
		if got := codeAdjust(mark, ch, after); got != m.Offset() {
			t.Fatalf("mark %d through %+v: %d, buffer says %d", mark, ch, got, m.Offset())
		}
	})
}

func codeMarksAbs(i int) int {
	if i < 0 {
		if -i < 0 {
			return 0
		}
		return -i
	}
	return i
}
