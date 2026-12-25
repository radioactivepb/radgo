package widget

import (
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// Editing text of both directions. The test fonts have no Hebrew, so its
// letters are boxes; their order comes from the characters.

const shalom = "שלום" // 4 letters, 8 bytes

// fieldWith returns a focused TextField holding s in a left-to-right window.
func fieldWith(t *testing.T, s string) (*Root, *imeLogHost, *TextField) {
	t.Helper()
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	f := NewTextField("")
	f.SetText(s)
	r.SetContent(Column(f).WithPadding(Pad(10)))
	r.Frame()
	f.Focus()
	r.Frame()
	return r, host, f
}

// codeWith returns a focused CodeEditor holding s.
func codeWith(t *testing.T, s string) (*Root, *imeLogHost, *CodeEditor) {
	t.Helper()
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	c := NewCodeEditor()
	c.SetText(s)
	r.SetContent(c)
	r.Frame()
	c.Focus()
	r.Frame()
	return r, host, c
}

// caretPoint returns the window point of the caret before byte i.
func caretPoint(f *TextField, i int) gfx.Point {
	x, top, bot := f.ed.layout(Inf).Caret(i)
	ox, oy := f.textOrigin()
	w := f.WindowRect()
	return gfx.Point{X: w.X + ox + x, Y: w.Y + oy + (top+bot)/2}
}

// charBox returns the left and right edges of the character at byte i in
// l, the layout of one line.
func charBox(t *testing.T, l *paraLayout, i int) (lo, hi float64) {
	t.Helper()
	_, top, bot := l.Caret(0)
	lo, hi = Inf, -Inf
	for x := -200.0; x < 600; x += 0.25 {
		if s, _, ok := l.ClusterAt(x, (top+bot)/2); ok && s == i {
			lo, hi = min(lo, x), max(hi, x)
		}
	}
	if lo > hi {
		t.Fatalf("no character at byte %d of %q", i, l.Text)
	}
	return lo, hi
}

// A click past the end of a line puts the caret at the end of its text,
// also when the word there runs the other way.
func TestClickPastEndMixedDirections(t *testing.T) {
	for _, c := range []struct {
		text string
		left bool // the end is at the left
	}{{"name: " + shalom, false}, {shalom + " abc", true}} {
		r, _, f := fieldWith(t, c.text)
		f.Select(2, 2)
		w := f.WindowRect()
		x := w.X + w.W - 6
		if c.left {
			x = w.X + 2
		}
		click(r, x, caretPoint(f, 0).Y)
		if s, e := f.Selection(); s != len(c.text) || e != len(c.text) {
			t.Errorf("%q: caret %d, want %d", c.text, e, len(c.text))
		}
	}
	text := "// " + shalom
	r, _, c := codeWith(t, text)
	w := c.WindowRect()
	_, oy := c.origin()
	click(r, w.X+300, w.Y+oy+c.lineH()/2)
	if _, e := c.Selection(); e != len(text) {
		t.Errorf("CodeEditor: caret %d, want %d", e, len(text))
	}
}

// A drag past the end selects the word there.
func TestDragPastEndMixedDirections(t *testing.T) {
	text := "name: " + shalom
	r, _, f := fieldWith(t, text)
	w := f.WindowRect()
	a := caretPoint(f, 0)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: a.X + 1, Y: a.Y})
	move(r, w.X+w.W-6, a.Y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: w.X + w.W - 6, Y: a.Y})
	if s, e := f.Selection(); s != 0 || e != len(text) {
		t.Errorf("selected %q, want all of %q", text[s:e], text)
	}
}

// paintedColumns returns the columns that differ in row y between the
// window as base and as it is now.
func paintedColumns(host *testHost, base []byte, y int) map[int]bool {
	out := map[int]bool{}
	now := host.Framebuffer().Pix
	for x := 0; x < host.w; x++ {
		i := (y*host.w + x) * 4
		if !slices.Equal(now[i:i+3], base[i:i+3]) {
			out[x] = true
		}
	}
	return out
}

// columns that lie well inside the spans [2]float64 in window coordinates
// must all be painted, those well outside none.
func checkColumns(t *testing.T, what string, got map[int]bool, w int, want ...[2]float64) {
	t.Helper()
	for x := range w {
		in, near := false, false
		for _, s := range want {
			in = in || float64(x) >= s[0]+1 && float64(x) < s[1]-2
			near = near || float64(x) >= s[0]-2 && float64(x) < s[1]+2
		}
		if in && !got[x] || !near && got[x] {
			t.Errorf("%s: column %d painted = %v, want the spans %.1f", what, x, got[x], want)
			return
		}
	}
}

// A CodeEditor's selection covers the selected characters where they are
// drawn, in right-to-left words and across the edge of one, also in a line
// long enough to be laid out in chunks.
func TestCodeSelectionBidi(t *testing.T) {
	pre := "ab \""
	for _, tail := range []string{"\" cd", "\" cd" + strings.Repeat(" ef", codeLongLine/3+10)} {
		r, host, c := codeWith(t, pre+shalom+tail+"\nx")
		c.HideCurrentLine = true
		c.NoBracketMatch = true
		row := c.row(0)
		if long := row.pieces != nil; long != (len(tail) > 10) {
			t.Fatalf("laid out in chunks: %v", long)
		}
		lay := row.lay
		if lay == nil {
			lay = row.pieces[0].layout()
		}
		y0 := 0
		box := func(i int) [2]float64 { // of the character at byte i
			ox, oy := c.origin()
			y0 = int(oy) + 2
			for _, run := range lay.Lines[0].Runs {
				for _, g := range run.Glyphs {
					if g.Cluster == i {
						return [2]float64{ox + run.X + g.X, ox + run.X + g.X + g.Advance}
					}
				}
			}
			t.Fatalf("no glyph at byte %d", i)
			return [2]float64{}
		}
		snap := func(a, b int) {
			c.Select(a, b)
			c.ScrollTo(gfx.Point{})
			c.blinkOn = false
			c.Invalidate()
			r.Frame()
		}
		snap(0, 0)
		base := slices.Clone(host.Framebuffer().Pix)
		n := len(pre)
		first, second, third := box(n), box(n+2), box(n+4)
		snap(n+2, n+6) // the two letters in the middle
		checkColumns(t, "inside the word", paintedColumns(host.testHost, base, y0), host.w, [2]float64{third[0], second[1]})
		snap(n-1, n+2) // the quote and the first letter, which is at the right
		checkColumns(t, "into the word", paintedColumns(host.testHost, base, y0), host.w, box(n-1), first)
		snap(n+6, n+9) // the last letter, at the left, and the closing quote
		checkColumns(t, "out of the word", paintedColumns(host.testHost, base, y0), host.w, box(n+6), box(n+8))
	}
}

// The boxes of a range of a RichText (its selection, find marks and
// links) are those of its characters.
func TestTextRectsBidi(t *testing.T) {
	const pre = "name: "
	l := text.LayoutRich([]text.Span{{Text: pre + shalom + " x", Style: text.Style{Face: testTheme(t, Light).Body()}}}, text.Options{})
	wide := func(a, b int) (w float64) {
		for _, r := range appendTextRects(nil, l, a, b, nil) {
			w += r.W
		}
		return w
	}
	sum := 0.0
	for i := range l.Text {
		n := len(string([]rune(l.Text[i:])[:1]))
		w := wide(i, i+n)
		sum += w
		if all := wide(0, i+n); all > sum+0.01 || all < sum-0.01 {
			t.Errorf("bytes 0..%d are %.2f wide, their characters %.2f", i+n, all, sum)
		}
	}
	if d := sum - l.Width; d > 0.01 || d < -0.01 {
		t.Errorf("the characters are %.2f wide, the line %.2f", sum, l.Width)
	}
	if n := len(appendTextRects(nil, l, 0, len(pre)+2, nil)); n != 2 {
		t.Errorf("%d boxes from the Latin word into the Hebrew one, want 2", n)
	}
}

// Left and Right go to the left and to the right in a right-to-left
// paragraph, in every form: by characters and words, selecting, and
// collapsing a selection.
func TestArrowsRightToLeft(t *testing.T) {
	text := shalom + " " + shalom
	for _, area := range []bool{false, true} {
		host := newTestHost(400, 200)
		r := NewRoot(host, testTheme(t, Light))
		var sel func() (int, int)
		var set func(a, c int)
		if area {
			a := NewTextArea()
			a.SetText("abc\n" + text)
			r.SetContent(a)
			r.Frame()
			a.Focus()
			sel = func() (int, int) { return a.ed.anchor - 4, a.ed.caret - 4 }
			set = func(x, y int) { a.Select(x+4, y+4) }
		} else {
			f := NewTextField("")
			f.SetText(text)
			r.SetContent(f)
			r.Frame()
			f.Focus()
			sel = func() (int, int) { return f.ed.anchor, f.ed.caret }
			set = f.Select
		}
		n := len(text)
		for _, c := range []struct {
			what          string
			anchor, caret int
			key           window.Key
			mods          window.Mods
			wantA, wantC  int
		}{
			{"Left at the start", 0, 0, window.KeyLeft, 0, 2, 2},
			{"Right", 4, 4, window.KeyRight, 0, 2, 2},
			{"Shift+Left", 2, 2, window.KeyLeft, window.ModShift, 2, 4},
			{"Shift+Right", 4, 4, window.KeyRight, window.ModShift, 4, 2},
			{"Left with a selection", 2, 6, window.KeyLeft, 0, 6, 6},
			{"Right with a selection", 2, 6, window.KeyRight, 0, 2, 2},
			{"word Left", 0, 0, window.KeyLeft, ModWord, 8, 8},
			{"word Right", n, n, window.KeyRight, ModWord, 9, 9},
			{"Shift+word Left", 0, 0, window.KeyLeft, ModWord | window.ModShift, 0, 8},
		} {
			set(c.anchor, c.caret)
			press(r, c.key, c.mods)
			if a, x := sel(); a != c.wantA || x != c.wantC {
				t.Errorf("area %v, %s: selection %d..%d, want %d..%d", area, c.what, a, x, c.wantA, c.wantC)
			}
		}
		if area { // the line above runs left to right
			set(-4, -4)
			press(r, window.KeyRight, 0)
			if _, x := sel(); x != -3 {
				t.Errorf("Right in the Latin line: caret %d, want -3", x)
			}
		}
	}
}

// The caret stays next to the character just typed or clicked where the
// text changes direction.
func TestCaretNextToTypedCharacter(t *testing.T) {
	near := func(what string, f *TextField, i int) {
		t.Helper()
		l := f.ed.layout(Inf)
		lo, hi := charBox(t, l, i)
		if x, _, _ := f.ed.caretIn(l); absf(x-lo) > 1 && absf(x-hi) > 1 {
			t.Errorf("%s: caret at x %.1f, the character is at %.1f..%.1f", what, x, lo, hi)
		}
	}
	r, _, f := fieldWith(t, "")
	for _, s := range strings.Split(shalom+" 123", "") {
		typeText(r, s)
	}
	near("typed digits after Hebrew", f, len(f.Text())-1)
	press(r, window.KeyBackspace, 0)
	near("Backspace", f, len(f.Text())-1)
	press(r, window.KeyRight, 0)
	press(r, window.KeyLeft, 0)
	near("Right, Left", f, len(f.Text())-1)
	press(r, window.KeyEnd, 0)
	l := f.ed.layout(Inf)
	if x, _, _ := f.ed.caretIn(l); x != 0 {
		t.Errorf("End: caret at x %.1f, want the left end of the line", x)
	}

	r, _, f = fieldWith(t, "name: ")
	for _, s := range strings.Split(shalom, "") {
		typeText(r, s)
		near("typed Hebrew after Latin", f, len(f.Text())-len(s))
	}

	// A click on the left half of the last letter.
	f.Select(0, 0)
	last := len(f.Text()) - 2
	lo, hi := charBox(t, f.ed.layout(Inf), last)
	ox, _ := f.textOrigin()
	click(r, f.WindowRect().X+ox+lo+1, caretPoint(f, 0).Y)
	if _, e := f.Selection(); e != last+2 {
		t.Errorf("click on the end of the last letter: caret %d, want %d", e, last+2)
	}
	near("click", f, last)
	click(r, f.WindowRect().X+ox+hi-1, caretPoint(f, 0).Y)
	if _, e := f.Selection(); e != last {
		t.Errorf("click on the start of the last letter: caret %d, want %d", e, last)
	}

	r, _, c := codeWith(t, "// ")
	c.Select(3, 3)
	typeText(r, shalom)
	lo, hi = Inf, -Inf
	row := c.row(0)
	for x := 0.0; x < 390; x += 0.25 {
		if s, ok := row.clusterAt(x, c.lineH()/2); ok && s == 3+6 {
			lo, hi = min(lo, x), max(hi, x)
		}
	}
	if x := c.caretLineX(0); absf(x-lo) > 1 {
		t.Errorf("CodeEditor: caret at x %.1f, the letter just typed is at %.1f..%.1f", x, lo, hi)
	}
}

// Spaces typed after right-to-left text in a left-to-right layout keep the
// caret in the view, and so do those after a text as wide as the field.
func TestTrailingSpacesKeepCaretInView(t *testing.T) {
	spaces := strings.Repeat(" ", 6)
	for _, s := range []string{shalom, strings.Repeat(shalom+" ", 20) + shalom, strings.Repeat("name ", 30) + "x"} {
		r, _, f := fieldWith(t, s)
		typeText(r, spaces)
		r.Frame()
		in := f.inner()
		if x := f.CaretRect().X - f.WindowRect().X; x < in.X-1 || x > in.X+in.W+1 {
			t.Errorf("TextField %.12q: caret at x %.1f, text area %.1f..%.1f", s, x, in.X, in.X+in.W)
		}
		a := NewTextArea()
		a.SetWrap(false)
		a.SetText("abc\n" + s)
		r.SetContent(a)
		r.Frame()
		a.Focus()
		press(r, window.KeyEnd, window.ModPrimary)
		typeText(r, spaces)
		r.Frame()
		if x := a.CaretRect().X - a.WindowRect().X; x < 0 || x > a.rect.W {
			t.Errorf("TextArea %.12q: caret at x %.1f, the area is %.1f wide", s, x, a.rect.W)
		}
	}
}

// The mark of a selected line break is at the end of the line: at the left
// of a right-to-left one.
func TestSelectedLineBreakRightToLeft(t *testing.T) {
	host := newTestHost(400, 200)
	r := NewRoot(host, testTheme(t, Light))
	a := NewTextArea()
	a.SetText(shalom + "\n" + shalom)
	r.SetContent(a)
	r.Frame()
	a.Focus()
	snap := func(s, e int) {
		a.Select(s, e)
		a.ed.blinkOn = false
		a.Invalidate()
		r.Frame()
	}
	snap(0, 0)
	base := slices.Clone(host.Framebuffer().Pix)
	snap(0, len(shalom)+1)
	ln := a.ed.current().lineAt(0)
	ox, oy := a.textOrigin()
	x := ox + ln.X
	checkColumns(t, "line", paintedColumns(host, base, int(oy+ln.Y-ln.Ascent)+2), host.w, [2]float64{x - 5, x + ln.Width})
}
