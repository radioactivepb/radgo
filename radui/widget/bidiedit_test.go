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
			lo, hi := Inf, -Inf
			for x := 0.0; x < 390; x += 0.125 {
				if s, _, ok := lay.ClusterAt(x, lay.Height/2); ok && s == i {
					lo, hi = min(lo, ox+x), max(hi, ox+x)
				}
			}
			return [2]float64{lo, hi}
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
	if n := len(appendTextRects(nil, l, 0, len(pre)+2, nil)); n != 2 {
		t.Errorf("%d boxes from the Latin word into the Hebrew one, want 2", n)
	}
}
