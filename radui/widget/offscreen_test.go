package widget

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// A widget out of the tree (a dock's background tab) has no caret
// rectangle, and asking for it does not panic.
func TestCaretRectOutOfTree(t *testing.T) {
	for name, w := range map[string]interface {
		Widget
		CaretRect() gfx.Rect
	}{
		"TextField":  NewTextField("hello"),
		"TextArea":   NewTextArea(),
		"RichEditor": NewRichEditor(nil),
		"CodeEditor": NewCodeEditor(),
	} {
		r, _ := newTestRoot(t, 400, 300, w)
		r.Frame()
		r.SetContent(nil)
		if got := w.CaretRect(); got != (gfx.Rect{}) {
			t.Errorf("%s: CaretRect %v", name, got)
		}
	}
}

// Select before there is a layout scrolls to the caret at the first one; a
// ScrollTo after it wins.
func TestSelectScrollsAtFirstLayout(t *testing.T) {
	text := strings.Repeat("line of text\n", 500)
	code := func() (Widget, func(), func() float64, func()) {
		c := NewCodeEditor()
		c.SetText(text)
		return c, func() { c.Select(4000, 4000) }, func() float64 { return c.s.off.Y }, func() { c.ScrollTo(gfx.Point{}) }
	}
	area := func() (Widget, func(), func() float64, func()) {
		a := NewTextArea()
		a.SetText(text)
		return a, func() { a.Select(4000, 4000) }, func() float64 { return a.s.off.Y }, func() { a.ScrollTo(gfx.Point{}) }
	}
	for name, make := range map[string]func() (Widget, func(), func() float64, func()){"CodeEditor": code, "TextArea": area} {
		w, sel, off, _ := make()
		sel()
		r, _ := newTestRoot(t, 400, 300, w)
		r.Frame()
		if off() == 0 {
			t.Errorf("%s: did not scroll to the caret", name)
		}
		w, sel, off, top := make()
		sel()
		top()
		r, _ = newTestRoot(t, 400, 300, w)
		r.Frame()
		if off() != 0 {
			t.Errorf("%s: the Select undid the later ScrollTo: %v", name, off())
		}
	}
}

// stubLazy is a LazyStyler that only counts.
type stubLazy struct{ done, total int }

func (s *stubLazy) StyleLine(int, string) []TextStyle { return nil }
func (s *stubLazy) TextChanged(int, int, string)      {}
func (s *stubLazy) StyledLines() int                  { return s.done }
func (s *stubLazy) Advance(n int) bool {
	s.done = min(s.done+n, s.total)
	return s.done == s.total
}

// runFrames runs n frames of r, 16ms apart by a clock of its own.
func runFrames(r *Root, n int) {
	now := time.Now()
	r.clock = func() time.Time { return now }
	for range n {
		now = now.Add(16 * time.Millisecond)
		r.Invalidate()
		r.Frame()
	}
}

// Styling between frames that a closed window cut short (a dock float
// docked again) goes on in the next window.
func TestIdleStylingGoesOnInAnotherWindow(t *testing.T) {
	text := strings.Repeat("x\n", 5000)
	c := NewCodeEditor()
	c.SetText(text)
	cs := &stubLazy{total: 5001}
	c.SetStyler(cs)
	d := NewDiffView()
	if err := d.SetTexts("", text, nil); err != nil {
		t.Fatal(err)
	}
	ds := &stubLazy{total: 5001}
	d.SetStylers(nil, ds)
	for name, x := range map[string]struct {
		w       Widget
		st      *stubLazy
		toEnd   func()
		waiting func() bool
	}{
		"CodeEditor": {c, cs, func() { c.ScrollTo(gfx.Point{Y: 1e9}) }, func() bool { return c.idleStop != nil }},
		"DiffView":   {d, ds, func() { d.s.setOffset(gfx.Point{Y: 1e9}) }, func() bool { return d.idleStop != nil }},
	} {
		a, _ := newTestRoot(t, 400, 300, x.w)
		a.Frame()
		x.toEnd()
		a.Invalidate()
		a.Frame()
		if !x.waiting() {
			t.Fatalf("%s: no idle step waits (styled %d)", name, x.st.done)
		}
		a.SetContent(nil) // the window closes: its timers are dropped
		a.frameClosed()
		b, _ := newTestRoot(t, 400, 300, x.w)
		// Up to 500 frames; no more once the end is styled.
		for i := 0; i < 50 && x.st.done+lazyLookahead <= 4900; i++ {
			runFrames(b, 10)
		}
		if x.st.done+lazyLookahead <= 4900 {
			t.Errorf("%s: styled %d lines", name, x.st.done)
		}
	}
}

// A FindBar's count follows edits also after the window it was waiting on
// closed.
func TestFindBarCountsInAnotherWindow(t *testing.T) {
	c := NewCodeEditor()
	c.SetText("x\n")
	f := NewFindBar(c, c)
	a, _ := newTestRoot(t, 400, 300, f)
	f.Open()
	f.SetQuery("x")
	a.Frame()
	c.Replace(0, 0, "x\n") // a refresh waits
	a.SetContent(nil)
	a.frameClosed()
	b, _ := newTestRoot(t, 400, 300, f)
	c.Replace(0, 0, "x\n")
	runFrames(b, 100)
	if _, total := f.Matches(); total != 3 {
		t.Errorf("%d matches, want 3", total)
	}
}
