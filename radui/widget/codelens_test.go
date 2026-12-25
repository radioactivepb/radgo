package widget

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func TestCodeEditorLens(t *testing.T) {
	c, r, h := newTestCode(t, foldSrc)
	lh, lensH := c.lineH(), c.lensH()
	flat := c.textHeight()
	clicked := ""
	lens := func(line int, title string) CodeLens {
		return CodeLens{Line: line, Title: title, OnClick: func() { clicked = title }}
	}
	c.SetCodeLenses([]CodeLens{
		lens(2, "3 references"), lens(9, "run test"), lens(2, "debug"),
		{Line: 4, Title: "plain"}, lens(-1, "no"), lens(99, "no"), lens(3, ""),
	})
	if got := c.textHeight(); got != flat+3*lensH {
		t.Fatalf("height %v, want %v", got, flat+3*lensH)
	}
	for ln, rows := range map[int]float64{0: 0, 1: 0, 2: 1, 3: 1, 4: 2, 9: 3, 12: 3} {
		if got, want := c.lineTop(ln), float64(ln)*lh+rows*lensH; got != want {
			t.Errorf("line %d top %v, want %v", ln, got, want)
		}
	}
	for ln := 0; ln < c.buf.LineCount(); ln++ {
		top := c.lineTop(ln)
		if got, ok := c.rowAt(top + 1); !ok || got != ln {
			t.Fatalf("rowAt(%v) = %d %v, want %d", top+1, got, ok, ln)
		}
		if a := c.lensAbove(ln); a > 0 {
			if got, ok := c.rowAt(top - a/2); ok || got != ln {
				t.Fatalf("lens row of %d is %d %v", ln, got, ok)
			}
		}
	}
	checkRoundTrip(t, c)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	r.Paint(h.Framebuffer())
	wr := c.WindowRect()
	boxOf := func(ln, k int) gfx.Rect {
		_, b := c.lensRects(ln)
		return moved(b[k], wr.X, wr.Y)
	}
	a, b := boxOf(2, 0), boxOf(2, 1)
	if a.Y != b.Y || b.X <= a.X+a.W || a.Y+a.H > c.OffsetRect(c.buf.LineStart(2)).Y {
		t.Fatalf("lenses %v and %v", a, b)
	}
	// Indented as their line.
	c.Replace(c.buf.LineStart(9), c.buf.LineStart(9), "    ")
	if got, want := boxOf(9, 0).X, c.OffsetRect(c.buf.LineStart(9)+4).X; got != want {
		t.Errorf("lens at %v, text at %v", got, want)
	}
	c.Undo()
	c.Select(0, 0)
	click(r, b.X+2, b.Y+b.H/2)
	if clicked != "debug" || c.caret.Offset() != 0 {
		t.Fatalf("click: %q, caret %d", clicked, c.caret.Offset())
	}
	if h.cursor != window.CursorPointer {
		t.Error("no hand over the lens")
	}
	// Released elsewhere, nothing happens.
	clicked = ""
	move(r, a.X+2, a.Y+a.H/2)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: a.X + 2, Y: a.Y + a.H/2})
	move(r, a.X+200, a.Y+100)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: a.X + 200, Y: a.Y + 100})
	if clicked != "" || c.hasSelection() {
		t.Fatalf("a press dragged off: %q, selection %v", clicked, c.hasSelection())
	}
	// A lens that cannot be clicked is no button.
	p := boxOf(4, 0)
	move(r, p.X+2, p.Y+p.H/2)
	if h.cursor != window.CursorText {
		t.Error("hand over plain text")
	}
	// Vertical movement steps over the lens rows.
	c.Select(c.buf.LineStart(1), c.buf.LineStart(1))
	press(r, window.KeyDown, 0)
	if got := c.buf.LineOf(c.caret.Offset()); got != 2 {
		t.Fatalf("down to %d", got)
	}
	// Assistive technology finds them and clicks them.
	tree := r.AccessTree("code")
	var names []string
	var run uint64
	for _, n := range tree.Nodes {
		if n.Role == a11y.RoleButton {
			names = append(names, n.Name)
			if n.Name == "run test" {
				run = n.ID
			}
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"3 references", "debug", "run test"}) {
		t.Fatalf("buttons %q", names)
	}
	r.HandleAccess(a11y.Request{Node: run, Kind: a11y.DoAction, Action: a11y.Click})
	if clicked != "run test" {
		t.Fatalf("clicked %q", clicked)
	}
	// They follow their lines; folded lines hide theirs.
	c.Replace(0, 0, "\n\n")
	want := []int{4, 4, 6, 11}
	var got []int
	for _, l := range c.CodeLenses() {
		got = append(got, l.Line)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("lines %v, want %v", got, want)
	}
	c.SetFoldRanges([]FoldRange{{Start: 4, End: 8}})
	before := c.textHeight()
	c.Fold(4)
	if got := c.textHeight(); got != before-4*lh-lensH {
		t.Errorf("folded height %v, was %v", got, before)
	}
	checkFolded(t, c)
	checkRoundTrip(t, c)
	c.SetCodeLenses(nil)
	c.SetFoldRanges(nil)
	if got := c.textHeight(); got != float64(c.buf.LineCount())*lh {
		t.Errorf("height %v after removing both", got)
	}
}

// Rows that come and go above the caret leave it where it was on screen.
func TestCodeEditorLensKeepsPlace(t *testing.T) {
	c, _, _ := newTestCode(t, bigLines(500))
	c.GoToLine(200)
	y := c.CaretRect().Y
	var ls []CodeLens
	for i := 0; i < 500; i += 3 {
		ls = append(ls, CodeLens{Line: i, Title: "lens"})
	}
	c.SetCodeLenses(ls)
	if got := c.CaretRect().Y; got != y {
		t.Fatalf("caret moved from %v to %v", y, got)
	}
	c.SetCodeLenses(nil)
	if got := c.CaretRect().Y; got != y {
		t.Fatalf("caret moved from %v to %v on removal", y, got)
	}
	// At the top, a lens above the first line shows.
	c.Select(0, 0)
	c.SetCodeLenses(ls)
	if c.Offset().Y != 0 {
		t.Fatalf("scrolled to %v", c.Offset())
	}
	if _, boxes := c.lensRects(0); boxes[0].Y < 0 {
		t.Fatalf("lens at %v", boxes[0])
	}
}

func bigLines(n int) string {
	var b []byte
	for i := 0; i < n; i++ {
		b = append(b, "func f() {\n"...)
	}
	return string(b)
}

// Folds, hints and lenses together: every caret position in sight is
// found where it is drawn, also scrolled.
func TestCodeEditorViewTogether(t *testing.T) {
	src := ""
	for i := 0; i < 30; i++ {
		src += "func name(a, b) {\n\tx := call(a, b) + other(x) // a long line that scrolls sideways past the view edge\n}\n"
	}
	c, r, h := newTestCode(t, src)
	c.MarkerColumn = true
	var folds []FoldRange
	var hints []InlayHint
	var lenses []CodeLens
	var marks []GutterMark
	for i := 0; i < 30; i++ {
		ln := i * 3
		folds = append(folds, FoldRange{Start: ln, End: ln + 1})
		lenses = append(lenses, CodeLens{Line: ln, Title: "2 references", OnClick: func() {}})
		ls := c.buf.LineStart(ln + 1)
		hints = append(hints, InlayHint{Offset: ls + 2, Text: ": int"}, InlayHint{Offset: ls + 11, Text: "a:", Leading: true, PaddingRight: true})
		marks = append(marks, GutterMark{Line: ln + 2, Kind: GutterError})
	}
	c.SetFoldRanges(folds)
	c.SetInlayHints(hints)
	c.SetCodeLenses(lenses)
	c.SetGutterMarks("d", marks)
	for i := 0; i < 30; i += 2 {
		c.Fold(i * 3)
	}
	check := func() {
		t.Helper()
		r.Frame()
		r.Paint(h.Framebuffer())
		wr := c.WindowRect()
		_, oy := c.origin()
		for ln := c.lineAtY(0); ln <= c.lineAtY(c.rect.H); ln = c.nextLine(ln) {
			y := oy + c.lineTop(ln) + c.lineH()/2
			if y < 0 || y > c.rect.H {
				continue
			}
			if got := c.lineAtY(y); got != ln {
				t.Fatalf("lineAtY(%v) = %d, want %d", y, got, ln)
			}
			for off := c.buf.LineStart(ln); off <= c.buf.LineEnd(ln); off++ {
				rc := c.OffsetRect(off)
				if rc.Y != wr.Y+oy+c.lineTop(ln) {
					t.Fatalf("offset %d at y %v", off, rc.Y)
				}
				if x := rc.X - wr.X; x < c.gutterW() || x+1 > c.rect.W-10 {
					continue
				}
				p := gfx.Point{X: rc.X - wr.X + 0.25, Y: y}
				if got := c.OffsetAt(p); got != off {
					t.Fatalf("line %d offset %d: %d", ln, off, got)
				}
			}
			// The gutter mark of the line is where its number is.
			if ln%3 == 2 {
				if m := c.gutterMarks(c.Theme(), ln, ln); m == nil || m[0].icon != GutterError {
					t.Fatalf("no mark on %d", ln)
				}
			}
		}
	}
	check()
	for _, p := range []gfx.Point{{Y: 100}, {Y: 333}, {X: 200, Y: 700}, {X: 90, Y: 1e6}, {}} {
		c.ScrollTo(p)
		check()
	}
	// Down through everything, then up again: one shown line each time.
	c.Select(0, 0)
	c.ScrollTo(gfx.Point{})
	for i := 1; i < c.shownCount(); i++ {
		press(r, window.KeyDown, 0)
		if got := c.lineIndex(c.buf.LineOf(c.caret.Offset())); got != i {
			t.Fatalf("down %d: row %d", i, got)
		}
		cr, wr := c.CaretRect(), c.WindowRect()
		if cr.Y < wr.Y || cr.Y+cr.H > wr.Y+wr.H {
			t.Fatalf("down %d: caret at %v outside %v", i, cr, wr)
		}
	}
	for i := c.shownCount() - 2; i >= 0; i-- {
		press(r, window.KeyUp, 0)
		if got := c.lineIndex(c.buf.LineOf(c.caret.Offset())); got != i {
			t.Fatalf("up %d: row %d", i, got)
		}
	}
	if len(c.Folded()) != 15 {
		t.Fatalf("walking opened folds: %v", c.Folded())
	}
	checkFolded(t, c)
}

// Everything works on an editor that is not in a window yet, as when a
// file is opened with its folds.
func TestCodeEditorViewNoWindow(t *testing.T) {
	c := NewCodeEditor()
	c.SetText(foldSrc)
	c.SetFoldRanges(foldRanges)
	c.SetInlayHints(hintsFor())
	c.SetCodeLenses([]CodeLens{{Line: 2, Title: "x"}})
	c.SetFolded([]int{2, 9})
	if got := c.Folded(); !slices.Equal(got, []int{2, 9}) {
		t.Fatalf("folded %v", got)
	}
	c.Select(c.buf.LineStart(10), c.buf.LineStart(10))
	if got := c.Folded(); !slices.Equal(got, []int{2}) {
		t.Fatalf("folded %v after Select", got)
	}
	c.FoldAll()
	c.GoToLine(5)
	c.Replace(0, 0, "\n")
	c.UnfoldAll()
	if len(c.CodeLenses()) != 1 || len(c.InlayHints()) == 0 || len(c.FoldRanges()) != 3 {
		t.Fatal("lost something")
	}
	r, _ := newTestRoot(t, 600, 400, c)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
}

// Random edits, folds, hints and lenses with tabs, wide characters and
// CRLF line breaks: the caret stays in sight, rows are found where they
// are, and clicking where the caret is drawn finds it.
func TestCodeEditorViewRandom(t *testing.T) {
	for seed := int64(0); seed < 8; seed++ {
		rnd := rand.New(rand.NewSource(seed))
		src := strings.Repeat("f(a, b) {\r\n\tx := 語 + é\r\n\t\ty()\r\n}\r\n\r\n", 12)
		c, r, h := newTestCode(t, src)
		c.MarkerColumn = seed%2 == 0
		off := func() int { return rnd.Intn(c.buf.Len() + 1) }
		line := func() int { return rnd.Intn(c.buf.LineCount()) }
		set := func() {
			var fs []FoldRange
			var hs []InlayHint
			var ls []CodeLens
			for i := 0; i < 20; i++ {
				a := line()
				fs = append(fs, FoldRange{Start: a, End: a + rnd.Intn(6)})
				hs = append(hs, InlayHint{Offset: off(), Text: []string{"T", ": long", "語:"}[rnd.Intn(3)],
					Leading: rnd.Intn(2) == 0, PaddingLeft: rnd.Intn(3) == 0, PaddingRight: rnd.Intn(3) == 0})
				ls = append(ls, CodeLens{Line: line(), Title: "lens", OnClick: func() {}})
			}
			c.SetFoldRanges(fs)
			c.SetInlayHints(hs)
			c.SetCodeLenses(ls)
		}
		set()
		keys := []window.Key{window.KeyUp, window.KeyDown, window.KeyLeft, window.KeyRight, window.KeyPageUp, window.KeyPageDown, window.KeyHome, window.KeyEnd, window.KeyBackspace, window.KeyDelete, window.KeyEnter, window.KeyTab}
		for step := 0; step < 250; step++ {
			switch rnd.Intn(14) {
			case 0:
				c.ToggleFold(line())
			case 1:
				c.FoldAll()
			case 2:
				c.UnfoldAll()
			case 3:
				c.Select(off(), off())
			case 4:
				c.Undo()
			case 5:
				c.Redo()
			case 6:
				a := off()
				c.Replace(a, a+rnd.Intn(30), []string{"", "q", "\r\n", "{\r\n}\r\n", "\t"}[rnd.Intn(5)])
			case 7:
				if rnd.Intn(4) == 0 {
					set()
				}
			case 8:
				typeText(r, "z")
			case 9:
				wr := c.WindowRect()
				click(r, wr.X+rnd.Float64()*wr.W, wr.Y+rnd.Float64()*wr.H)
			case 10:
				c.ScrollTo(gfx.Point{Y: rnd.Float64() * c.textHeight()})
			default:
				mods := []window.Mods{0, 0, window.ModShift, ModWord}[rnd.Intn(4)]
				press(r, keys[rnd.Intn(len(keys))], mods)
			}
			checkFolded(t, c)
			if step%25 == 0 {
				if err := r.Frame(); err != nil {
					t.Fatal(err)
				}
				r.Paint(h.Framebuffer())
				codeAccessNode(t, r)
				checkRoundTripCarets(t, c)
			}
		}
	}
}

// A lens goes with its line when that is deleted, and stays when only
// text in it, or the break before it, is.
func TestCodeEditorLensDeleted(t *testing.T) {
	set := func() *CodeEditor {
		c, _, _ := newTestCode(t, "a\nbbb\nccc\n")
		c.SetCodeLenses([]CodeLens{{Line: 1, Title: "B"}, {Line: 2, Title: "C"}})
		return c
	}
	for _, tt := range []struct {
		a, b int
		s    string
		want string
	}{
		{2, 6, "", "C1"},     // all of line 1
		{1, 5, "", "C1"},     // with the break before it
		{0, 4, "", "C1"},     // from the line before into it
		{2, 5, "", "B1C2"},   // its text only
		{1, 2, "", "B0C1"},   // joined to the line before
		{2, 2, "\n", "B2C3"}, // moved down
		{5, 6, "", "B1C1"},   // the next line joined to it
	} {
		c := set()
		c.Replace(tt.a, tt.b, tt.s)
		got := ""
		for _, l := range c.CodeLenses() {
			got += fmt.Sprint(l.Title, l.Line)
		}
		if got != tt.want {
			t.Errorf("Replace(%d, %d, %q): lenses %s, want %s", tt.a, tt.b, tt.s, got, tt.want)
		}
		checkFolded(t, c)
	}
}

// Page Down and Page Up go by height where lenses take rows of the view:
// every line is wholly in view at one press or another.
func TestCodeEditorLensPaging(t *testing.T) {
	lines := 400
	if smallRuns() {
		lines = 160 // half the presses, every combination
	}
	for _, every := range []int{1, 3, 5, 10, 20} {
		for _, folds := range []bool{false, true} {
			for _, start := range []int{0, 7, 19} {
				c, r, _ := newTestCode(t, strings.Repeat("line\n", lines-1)+"end")
				var l []CodeLens
				for i := 0; i < lines; i += every {
					l = append(l, CodeLens{Line: i, Title: "1 reference"})
				}
				c.SetCodeLenses(l)
				if folds {
					var f []FoldRange
					for i := 30; i+6 < lines; i += 23 {
						f = append(f, FoldRange{Start: i, End: i + 5})
					}
					c.SetFoldRanges(f)
					c.FoldAll()
				}
				for _, key := range []window.Key{window.KeyPageDown, window.KeyPageUp} {
					down := key == window.KeyPageDown
					from, to := 0, c.buf.Len()
					if !down {
						from, to = to, from
					}
					c.Select(from, from)
					step := window.KeyDown
					if !down {
						step = window.KeyUp
					}
					for range start {
						press(r, step, 0)
					}
					r.Frame()
					// The lines in view before the first press.
					seen := map[int]bool{}
					look := func() {
						_, oy := c.origin()
						for ln := c.lineAtY(0); ln < c.buf.LineCount() && oy+c.lineTop(ln) < c.rect.H; ln = c.nextLine(ln) {
							if y := oy + c.lineTop(ln); y >= -0.5 && y+c.lineH() <= c.rect.H+0.5 {
								seen[ln] = true
							}
						}
					}
					look()
					first, last, presses := lines, 0, 0
					for ln := range seen {
						first, last = min(first, ln), max(last, ln)
					}
					for ; c.caret.Offset() != to; presses++ {
						if presses > lines/4 {
							t.Fatalf("every %d folds %v start %d down %v: no end", every, folds, start, down)
						}
						press(r, key, 0)
						r.Frame()
						look()
					}
					for ln := 0; ln < lines; ln = c.nextLine(ln) {
						passed := down && ln >= first || !down && ln <= last
						if passed && !seen[ln] {
							t.Fatalf("every %d folds %v start %d down %v: line %d never in view", every, folds, start, down, ln)
						}
					}
				}
			}
		}
	}
}

// A list set between the press and the release does not lose the click.
func TestCodeEditorLensPressOutlastsNewList(t *testing.T) {
	c, r, _ := newTestCode(t, "a\nfunc f() {\n}")
	old, fresh := 0, 0
	c.SetCodeLenses([]CodeLens{{Line: 1, Title: "run test", OnClick: func() { old++ }}})
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	_, boxes := c.lensRects(1)
	p := gfx.Point{X: boxes[0].X + boxes[0].W/2, Y: boxes[0].Y + boxes[0].H/2}
	ev := &PointerEvent{Kind: PointerDown, Pos: p, Button: window.ButtonLeft}
	c.Event(ev)
	c.SetCodeLenses([]CodeLens{{Line: 1, Title: "run test", OnClick: func() { fresh++ }}})
	c.Event(&PointerEvent{Kind: PointerUp, Pos: p, Button: window.ButtonLeft})
	if old != 0 || fresh != 1 {
		t.Fatalf("old ran %d times, new %d", old, fresh)
	}
}
