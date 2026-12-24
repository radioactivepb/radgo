package widget

import (
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

const foldSrc = `package main

func one() {
	a := 1
	if a > 0 {
		a++
	}
}

func two() {
	b := 2
}
// end`

// foldSrc's ranges: one() with its if, and two().
var foldRanges = []FoldRange{{Start: 2, End: 6}, {Start: 4, End: 5}, {Start: 9, End: 10}}

// checkFolded checks what must always hold: the caret is in sight, and
// the shown lines follow each other with no gap, each found again from
// its height.
func checkFolded(t testing.TB, c *CodeEditor) {
	t.Helper()
	if ln := c.buf.LineOf(c.caret.Offset()); c.lineHidden(ln) {
		t.Fatalf("caret on hidden line %d (folded %v)", ln, c.Folded())
	}
	top, n := 0.0, 0
	for ln := 0; ln < c.buf.LineCount(); ln = c.nextLine(ln) {
		if c.lineHidden(ln) {
			t.Fatalf("nextLine gave hidden line %d", ln)
		}
		top += c.lensAbove(ln)
		if got := c.lineTop(ln); got != top {
			t.Fatalf("lineTop(%d) = %v, want %v", ln, got, top)
		}
		if got, ok := c.rowAt(top + c.lineH()/2); !ok || got != ln {
			t.Fatalf("rowAt(%v) = %d %v, want %d", top, got, ok, ln)
		}
		if got := c.indexLine(c.lineIndex(ln)); got != ln {
			t.Fatalf("indexLine(lineIndex(%d)) = %d", ln, got)
		}
		top += c.lineH()
		n++
	}
	if n != c.shownCount() || c.textHeight() != top {
		t.Fatalf("shown %d height %v, want %d %v", c.shownCount(), c.textHeight(), n, top)
	}
}

// checkRoundTrip checks that every caret position in sight is found
// again from where it is drawn.
func checkRoundTrip(t testing.TB, c *CodeEditor) {
	t.Helper()
	wr := c.WindowRect()
	for ln := 0; ln < c.buf.LineCount(); ln = c.nextLine(ln) {
		ls, le := c.buf.LineStart(ln), c.buf.LineEnd(ln)
		for off := ls; off <= le; off = c.nextGrapheme(off) {
			r := c.OffsetRect(off)
			p := gfx.Point{X: r.X - wr.X + 0.25, Y: r.Y - wr.Y + r.H/2}
			if got := c.OffsetAt(p); got != off {
				t.Fatalf("line %d offset %d: OffsetAt(%v) = %d", ln, off, p, got)
			}
			if off >= le {
				break
			}
		}
	}
}

func TestCodeEditorFold(t *testing.T) {
	c, r, _ := newTestCode(t, foldSrc)
	plain := c.gutterW()
	c.SetFoldRanges(foldRanges)
	if c.gutterW() <= plain {
		t.Fatal("no room for the chevrons")
	}
	full := c.textHeight()
	if !c.Fold(3) { // inside one(), not in the if
		t.Fatal("Fold(3)")
	}
	if got := c.Folded(); !slices.Equal(got, []int{2}) {
		t.Fatalf("folded %v", got)
	}
	if !c.lineHidden(3) || !c.lineHidden(6) || c.lineHidden(2) || c.lineHidden(7) {
		t.Fatal("wrong lines hidden")
	}
	if got := c.textHeight(); got != full-4*c.lineH() {
		t.Fatalf("height %v, was %v", got, full)
	}
	checkFolded(t, c)
	checkRoundTrip(t, c)
	if !c.ToggleFold(2) || len(c.Folded()) != 0 || !c.ToggleFold(4) || !slices.Equal(c.Folded(), []int{4}) {
		t.Fatalf("toggle: %v", c.Folded())
	}
	c.FoldAll()
	if got := c.Folded(); !slices.Equal(got, []int{2, 4, 9}) {
		t.Fatalf("FoldAll: %v", got)
	}
	checkFolded(t, c)
	c.UnfoldAll()
	c.SetFolded([]int{4, 9})
	if got := c.Folded(); !slices.Equal(got, []int{4, 9}) {
		t.Fatalf("SetFolded: %v", got)
	}
	if !c.Unfold(5) || !slices.Equal(c.Folded(), []int{9}) {
		t.Fatalf("Unfold of a hidden line: %v", c.Folded())
	}
	if c.Fold(12) || c.Fold(-1) || c.Fold(99) || c.Unfold(0) {
		t.Fatal("folded or unfolded nothing")
	}
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	// The same ranges again keep what is closed.
	c.SetFoldRanges(foldRanges)
	if got := c.Folded(); !slices.Equal(got, []int{9}) {
		t.Fatalf("after setting again: %v", got)
	}
	c.SetFoldRanges(nil)
	if c.gutterW() != plain || c.textHeight() != full {
		t.Fatal("removing the ranges did not restore the editor")
	}
}

func TestCodeEditorFoldCaret(t *testing.T) {
	c, r, _ := newTestCode(t, foldSrc)
	c.SetFoldRanges(foldRanges)
	line := func(i int) int { return c.buf.LineStart(i) }
	end := func(i int) int { return c.buf.LineEnd(i) }
	at := func() int { _, b := c.caret.Offset(), c.caret.Offset(); return b }
	// Folding over the caret moves it to the first line's end.
	c.Select(line(5), line(5))
	c.Fold(2)
	if at() != end(2) || c.anchor.Offset() != end(2) {
		t.Fatalf("caret %d, want %d", at(), end(2))
	}
	// Left and right step over the fold, up and down too.
	press(r, window.KeyRight, 0)
	if at() != line(7) {
		t.Fatalf("right: %d, want %d", at(), line(7))
	}
	press(r, window.KeyLeft, 0)
	if at() != end(2) {
		t.Fatalf("left: %d, want %d", at(), end(2))
	}
	press(r, window.KeyDown, 0)
	if c.buf.LineOf(at()) != 7 {
		t.Fatalf("down: line %d", c.buf.LineOf(at()))
	}
	press(r, window.KeyUp, 0)
	if at() != end(2) {
		t.Fatalf("up: %d, want %d", at(), end(2))
	}
	press(r, window.KeyRight, window.ModShift)
	if a, b := c.Selection(); a != end(2) || b != line(7) || len(c.Folded()) != 1 {
		t.Fatalf("shift+right: %d %d %v", a, b, c.Folded())
	}
	checkFolded(t, c)
	// Going into the fold opens it.
	c.Select(line(5), line(5))
	if len(c.Folded()) != 0 || at() != line(5) {
		t.Fatalf("Select: %v at %d", c.Folded(), at())
	}
	c.FoldAll()
	c.GoToLine(5)
	if c.lineHidden(5) || c.buf.LineOf(at()) != 5 {
		t.Fatalf("GoToLine: folded %v", c.Folded())
	}
	if !slices.Contains(c.Folded(), 9) {
		t.Fatalf("GoToLine opened an unrelated fold: %v", c.Folded())
	}
	c.FoldAll()
	c.Select(0, 0)
	s, e, ok := c.Find(regexp.MustCompile(`a\+\+`), 0, false)
	if !ok {
		t.Fatal("not found")
	}
	c.Select(s, e)
	if c.lineHidden(5) {
		t.Fatal("find left the match folded")
	}
	// Undo of an edit inside a fold opens it.
	c.UnfoldAll()
	c.Select(line(5), line(5))
	typeText(r, "x")
	c.FoldAll()
	c.Undo()
	if c.lineHidden(5) {
		t.Fatal("undo left the line folded")
	}
	// A program's edit that leaves the caret in sight keeps the fold.
	c.Select(0, 0)
	c.FoldAll()
	c.Replace(line(5), line(5), "// x\n")
	if got := c.Folded(); len(got) != 3 || !c.lineHidden(5) {
		t.Fatalf("Replace inside a fold: %v", got)
	}
	checkFolded(t, c)
}

func TestCodeEditorFoldEdits(t *testing.T) {
	c, r, _ := newTestCode(t, foldSrc)
	c.SetFoldRanges(foldRanges)
	// Lines added above move the ranges with their text.
	c.Fold(9)
	c.Replace(0, 0, "// one\n// two\n")
	want := []FoldRange{{Start: 4, End: 8}, {Start: 6, End: 7}, {Start: 11, End: 12}}
	if got := c.FoldRanges(); !slices.Equal(got, want) || !slices.Equal(c.Folded(), []int{11}) {
		t.Fatalf("ranges %v folded %v", got, c.Folded())
	}
	// Enter at the end of a closed fold's first line opens it.
	c.Select(c.buf.LineEnd(11), c.buf.LineEnd(11))
	press(r, window.KeyEnter, 0)
	if len(c.Folded()) != 0 {
		t.Fatalf("Enter: folded %v", c.Folded())
	}
	c.Undo()
	// So does Delete there, and Backspace just after a fold.
	c.FoldAll()
	c.Select(c.buf.LineEnd(11), c.buf.LineEnd(11))
	press(r, window.KeyDelete, 0)
	if slices.Contains(c.Folded(), 11) {
		t.Fatalf("Delete: folded %v", c.Folded())
	}
	c.Undo()
	c.FoldAll()
	c.Select(c.buf.LineStart(9), c.buf.LineStart(9))
	press(r, window.KeyBackspace, 0)
	if slices.Contains(c.Folded(), 4) {
		t.Fatalf("Backspace: folded %v", c.Folded())
	}
	checkFolded(t, c)
	// A range is still found after typing at the start of its first line.
	c.SetText(foldSrc)
	c.SetFoldRanges(foldRanges)
	c.Select(c.buf.LineStart(9), c.buf.LineStart(9))
	typeText(r, "// ")
	if !c.Fold(9) || !slices.Equal(c.Folded(), []int{9}) || !c.ToggleFold(9) || !c.ToggleFold(9) {
		t.Fatalf("fold after typing at column 0: %v", c.Folded())
	}
	// Removing a whole range removes it.
	c.SetText(foldSrc)
	if c.FoldRanges() != nil {
		t.Fatal("SetText kept the ranges")
	}
	c.SetFoldRanges(foldRanges)
	c.Fold(9)
	c.Replace(c.buf.LineStart(9), c.buf.LineEnd(11), "")
	if got := c.FoldRanges(); len(got) != 2 {
		t.Fatalf("ranges %v", got)
	}
	checkFolded(t, c)
}

// A line number or triple click on a folded line takes the hidden lines.
func TestCodeEditorFoldPointer(t *testing.T) {
	c, r, h := newTestCode(t, foldSrc)
	c.SetFoldRanges(foldRanges)
	wr := c.WindowRect()
	lh := c.lineH()
	y := func(ln int) float64 { _, oy := c.origin(); return wr.Y + oy + c.lineTop(ln) + lh/2 }
	chevX := wr.X + c.gutterW() - 1 - c.foldColW()/2
	click(r, chevX, y(2))
	if !slices.Equal(c.Folded(), []int{2}) {
		t.Fatalf("chevron: %v", c.Folded())
	}
	if h.cursor != window.CursorPointer {
		t.Error("no hand over the chevron")
	}
	click(r, chevX, y(2))
	if len(c.Folded()) != 0 {
		t.Fatalf("chevron again: %v", c.Folded())
	}
	// A line without a range does nothing but select the line.
	click(r, chevX, y(0))
	if len(c.Folded()) != 0 {
		t.Fatal("folded line 0")
	}
	c.Fold(2)
	move(r, wr.X+c.gutterW()+40, y(0))
	if h.cursor != window.CursorText {
		t.Errorf("cursor over text %v", h.cursor)
	}
	click(r, wr.X+10, y(2))
	a, b := c.Selection()
	if a != c.buf.LineStart(2) || b != c.buf.LineStart(7) || len(c.Folded()) != 1 {
		t.Fatalf("line number: %d %d %v", a, b, c.Folded())
	}
	c.Select(0, 0)
	m := c.foldMark(2)
	move(r, wr.X+m.X+m.W/2, wr.Y+m.Y+m.H/2)
	if h.cursor != window.CursorPointer {
		t.Error("no hand over the …")
	}
	click(r, wr.X+m.X+m.W/2, wr.Y+m.Y+m.H/2)
	if len(c.Folded()) != 0 {
		t.Fatalf("…: %v", c.Folded())
	}
}

func TestCodeEditorFoldKeys(t *testing.T) {
	c, r, _ := newTestCode(t, foldSrc)
	c.Select(c.buf.LineStart(5), c.buf.LineStart(5))
	press(r, window.KeyLeftBracket, ModCommand|window.ModShift) // no ranges: nothing
	c.SetFoldRanges(foldRanges)
	press(r, window.KeyLeftBracket, ModCommand|window.ModShift)
	if !slices.Equal(c.Folded(), []int{4}) || c.caret.Offset() != c.buf.LineEnd(4) {
		t.Fatalf("fold key: %v", c.Folded())
	}
	press(r, window.KeyLeftBracket, ModCommand|window.ModShift)
	if !slices.Equal(c.Folded(), []int{2, 4}) {
		t.Fatalf("fold key again: %v", c.Folded())
	}
	press(r, window.KeyRightBracket, ModCommand|window.ModShift)
	if !slices.Equal(c.Folded(), []int{4}) {
		t.Fatalf("unfold key: %v", c.Folded())
	}
}

// Gutter marks and whole-line decorations stay with their lines around
// folds, and hit testing over the gutter finds the right one.
func TestCodeEditorFoldMarks(t *testing.T) {
	c, r, h := newTestCode(t, foldSrc)
	c.MarkerColumn = true
	got := -1
	c.OnGutterClick = func(line int, _ window.Button) { got = line }
	c.SetGutterMarks("bp", []GutterMark{
		{Line: 3, Kind: GutterBreakpoint, Tip: "hidden"},
		{Line: 9, Kind: GutterBreakpoint, Tip: "shown"},
	})
	c.SetDecorations("d", []CodeDecoration{{Start: 0, End: c.buf.Len(), WholeLine: true, Style: TextStyle{Background: c.Theme().Accent}}})
	c.SetFoldRanges(foldRanges)
	c.Fold(2)
	r.Paint(h.Framebuffer())
	first, last := c.lineAtY(0), c.lineAtY(c.rect.H)
	marks := c.gutterMarks(c.Theme(), first, last)
	if len(marks) != c.shownCount() {
		t.Fatalf("%d entries, %d lines shown", len(marks), c.shownCount())
	}
	for k, m := range marks {
		if ln := c.indexLine(k); (m.icon != 0) != (ln == 9) {
			t.Errorf("row %d (line %d): icon %v", k, ln, m.icon)
		}
	}
	wr := c.WindowRect()
	_, oy := c.origin()
	y := oy + c.lineTop(9) + c.lineH()/2
	if tip := c.tipAt(gfx.Point{X: c.markerX() + 2, Y: y}); tip != "shown" {
		t.Errorf("tip %q", tip)
	}
	click(r, wr.X+c.markerX()+c.markerW()/2, wr.Y+y)
	if got != 9 {
		t.Errorf("gutter click on line %d", got)
	}
}

func TestCodeEditorFoldAccess(t *testing.T) {
	c, r, _ := newTestCode(t, foldSrc)
	c.SetFoldRanges(foldRanges)
	c.Fold(2)
	n := codeAccessNode(t, r)
	want := "package main\n\nfunc one() {…\n}\n\nfunc two() {\n\tb := 2\n}\n// end"
	if n.Text.Value != want {
		t.Fatalf("value %q", n.Text.Value)
	}
	check := func() *a11y.Node {
		t.Helper()
		n := codeAccessNode(t, r)
		prev := -1
		for _, ln := range n.Text.Lines {
			if ln.Start <= prev || ln.End > len(n.Text.Value) || len(ln.X) != ln.End-ln.Start+1 {
				t.Fatalf("line %d..%d after %d, %d positions", ln.Start, ln.End, prev, len(ln.X))
			}
			if s := n.Text.Value[ln.Start:ln.End]; strings.Contains(s, "\n") {
				t.Fatalf("line %q", s)
			}
			prev = ln.End
		}
		return n
	}
	check()
	// Offsets go both ways.
	two := strings.Index(want, "func two")
	req := func(q a11y.Request) {
		q.Node = codeAccessNode(t, r).ID
		r.HandleAccess(q)
	}
	req(a11y.Request{Kind: a11y.SetSelection, Start: two, End: two + 4})
	if got := c.SelectedText(); got != "func" || len(c.Folded()) != 1 {
		t.Fatalf("selection %q %v", got, c.Folded())
	}
	if n := check(); n.Text.SelStart != two || n.Text.SelEnd != two+4 {
		t.Fatalf("selection %d %d", n.Text.SelStart, n.Text.SelEnd)
	}
	req(a11y.Request{Kind: a11y.InsertText, Start: two, Str: "// two\n"})
	if !strings.Contains(c.Text(), "}\n\n// two\nfunc two") || len(c.Folded()) != 1 {
		t.Fatalf("insert: %q %v", c.Text(), c.Folded())
	}
	c.Undo()
	// SetText with the text as it was read, one word changed, keeps the
	// lines that were not in it.
	c.Fold(2)
	n = check()
	req(a11y.Request{Kind: a11y.SetText, Str: strings.Replace(n.Text.Value, "end", "fin", 1)})
	if got := c.Text(); got != strings.Replace(foldSrc, "end", "fin", 1) {
		t.Fatalf("SetText: %q", got)
	}
	c.UnfoldAll()
	if n := check(); n.Text.Value != c.Text() {
		t.Fatal("unfolded, the value is not the text")
	}
}

// Random folding, moving and editing never hides the caret or leaves
// the rows out of step, whatever ranges the program gives.
func TestCodeEditorFoldRandom(t *testing.T) {
	for seed := int64(0); seed < 6; seed++ {
		rnd := rand.New(rand.NewSource(seed))
		c, r, h := newTestCode(t, strings.Repeat("alpha beta {\n\tgamma\n}\n\n", 20))
		ranges := func() {
			var rs []FoldRange
			for i := 0; i < 30; i++ {
				a := rnd.Intn(c.buf.LineCount()+4) - 2
				rs = append(rs, FoldRange{Start: a, End: a + rnd.Intn(12) - 2})
			}
			c.SetFoldRanges(rs)
		}
		ranges()
		keys := []window.Key{window.KeyUp, window.KeyDown, window.KeyLeft, window.KeyRight, window.KeyPageUp, window.KeyPageDown, window.KeyBackspace, window.KeyDelete, window.KeyEnter, window.KeyHome, window.KeyEnd}
		for step := 0; step < 400; step++ {
			switch rnd.Intn(12) {
			case 0:
				c.Fold(rnd.Intn(c.buf.LineCount()))
			case 1:
				c.Unfold(rnd.Intn(c.buf.LineCount()))
			case 2:
				c.FoldAll()
			case 3:
				c.Select(rnd.Intn(c.buf.Len()+1), rnd.Intn(c.buf.Len()+1))
			case 4:
				c.Undo()
			case 5:
				a := rnd.Intn(c.buf.Len() + 1)
				c.Replace(a, a+rnd.Intn(20), []string{"", "x", "\n", "{\n\n}\n", "\r\n"}[rnd.Intn(5)])
			case 6:
				ranges()
			case 7:
				mods := []window.Mods{0, window.ModShift, ModWord}[rnd.Intn(3)]
				press(r, keys[rnd.Intn(len(keys))], mods)
			case 8:
				wr := c.WindowRect()
				click(r, wr.X+rnd.Float64()*wr.W, wr.Y+rnd.Float64()*wr.H)
			case 9:
				c.SelectAll()
			case 10:
				c.ToggleFold(rnd.Intn(c.buf.LineCount()))
			default:
				press(r, keys[rnd.Intn(len(keys))], 0)
			}
			checkFolded(t, c)
			if step%50 == 0 {
				if err := r.Frame(); err != nil {
					t.Fatal(err)
				}
				r.Paint(h.Framebuffer())
				codeAccessNode(t, r)
				checkRoundTrip(t, c)
			}
		}
	}
}

// foldMany returns an editor of 100 functions that can be folded.
func foldMany(t testing.TB) (*CodeEditor, *Root) {
	t.Helper()
	c, r, _ := newTestCode(t, strings.Repeat("func f() {\n\tx\n}\n", 100))
	var fs []FoldRange
	for i := 0; i < 100; i++ {
		fs = append(fs, FoldRange{Start: i * 3, End: i*3 + 1})
	}
	c.SetFoldRanges(fs)
	return c, r
}

// Folding with the pointer leaves the view where it is, also when the
// caret is somewhere else.
func TestCodeEditorFoldClickStays(t *testing.T) {
	c, r := foldMany(t)
	c.ScrollTo(gfx.Point{Y: 1500})
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	was := c.Offset()
	ln := c.lineAtY(100)
	for c.foldStarting(ln) < 0 {
		ln++
	}
	_, oy := c.origin()
	wr := c.WindowRect()
	y := wr.Y + oy + c.lineTop(ln) + c.lineH()/2
	click(r, wr.X+c.gutterW()-1-c.foldColW()/2, y)
	if got := c.Folded(); !slices.Equal(got, []int{ln}) || c.Offset() != was {
		t.Fatalf("folded %v at %v, want %d at %v", got, c.Offset(), ln, was)
	}
	m := c.foldMark(ln)
	click(r, wr.X+m.X+m.W/2, y)
	if got := c.Folded(); len(got) != 0 || c.Offset() != was {
		t.Fatalf("folded %v at %v after a click on the mark, want none at %v", got, c.Offset(), was)
	}
}

// A language server sends ranges and lenses again after each edit, at any
// time: that neither closes the signature being shown nor stops a wheel
// glide.
func TestCodeEditorFoldRefresh(t *testing.T) {
	c, r, _ := newTestCode(t, foldSrc)
	c.SetFoldRanges(foldRanges)
	c.Fold(9)
	c.Select(20, 20)
	c.ShowInfo("signature", 20, NewLabel("f(a, b)"), nil)
	typeText(r, "x")
	c.SetFoldRanges(foldRanges)
	if !c.InfoShown("signature") {
		t.Error("the same ranges again closed the info")
	}
	c.UnfoldAll()
	if c.InfoShown("signature") {
		t.Error("the info stayed as the text moved")
	}

	c, _ = foldMany(t)
	c.ScrollTo(gfx.Point{Y: 300})
	c.s.scrollBy(gfx.Point{Y: 200}, true)
	want := c.s.target
	c.SetFoldRanges(c.FoldRanges())
	if c.s.target != want {
		t.Errorf("ranges: glide to %v, want %v", c.s.target, want)
	}
	c.SetCodeLenses([]CodeLens{{Line: 1, Title: "above the view"}})
	want.Y += c.lensH()
	if c.s.target != want || c.s.stopAnim == nil {
		t.Errorf("lenses: glide to %v, want %v", c.s.target, want)
	}
}

// Tab with a folded function selected by its line number indents all of
// it and leaves it folded.
func TestCodeEditorFoldTab(t *testing.T) {
	c, r, _ := newTestCode(t, foldSrc)
	c.SetFoldRanges(foldRanges)
	c.Fold(2)
	a, b := c.lineBounds(c.buf.LineStart(2))
	c.Select(a, b)
	for i := 0; i < 2; i++ {
		press(r, window.KeyTab, 0)
	}
	if got := c.Folded(); !slices.Equal(got, []int{2}) {
		t.Errorf("folded %v", got)
	}
	unit := strings.Repeat(c.indentUnit(), 2)
	for ln, want := range map[int]string{2: unit + "func one() {", 6: unit + "\t}", 7: "}"} {
		if got := c.lineText(ln); got != want {
			t.Errorf("line %d %q, want %q", ln, got, want)
		}
	}
	checkFolded(t, c)
}
