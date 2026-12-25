package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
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
