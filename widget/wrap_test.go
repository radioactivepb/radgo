package widget

import (
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radui-go/window"
)

func TestTextAreaNoWrap(t *testing.T) {
	a := NewTextArea()
	long := strings.Repeat("word ", 80)
	a.SetText(long + "\nshort")
	r, h := newTestRoot(t, 300, 160, a)
	if !a.Wrap() {
		t.Fatal("wrapping should be on by default")
	}
	wrapped := a.TextRect(len(long) - 1)
	if wrapped.Y < 20 {
		t.Fatalf("long line did not wrap: %v", wrapped)
	}
	a.SetWrap(false)
	if a.Wrap() {
		t.Fatal("Wrap after SetWrap(false)")
	}
	first := a.TextRect(0)
	if end := a.TextRect(len(long) - 1); end.Y != first.Y {
		t.Fatalf("line wrapped with wrapping off: %v vs %v", end, first)
	}
	// Moving the caret to the end of the long line scrolls sideways.
	a.Focus()
	a.Select(0, 0)
	press(r, window.KeyEnd, 0)
	if a.Offset().X <= 0 {
		t.Fatalf("no horizontal scroll to the caret: %v", a.Offset())
	}
	if cr := a.CaretRect(); cr.X < 0 || cr.X > 300 {
		t.Errorf("caret out of view: %v", cr)
	}
	r.Paint(h.Framebuffer())
	snapshot(t, r, "textarea-nowrap")
	a.SetWrap(true)
	if a.Offset().X != 0 {
		t.Errorf("offset %v after wrapping again", a.Offset())
	}
}

func TestTextAreaEditMethods(t *testing.T) {
	a := NewTextArea()
	a.SetText("one two")
	newTestRoot(t, 300, 120, a)
	if a.CanUndo() {
		t.Fatal("CanUndo after SetText")
	}
	a.Select(4, 7)
	a.Cut()
	if a.Text() != "one " || !a.CanUndo() {
		t.Fatalf("after Cut: %q undo %v", a.Text(), a.CanUndo())
	}
	a.Paste()
	a.Paste()
	if a.Text() != "one twotwo" {
		t.Fatalf("after Paste: %q", a.Text())
	}
	a.Undo()
	a.Undo()
	if a.Text() != "one " || !a.CanRedo() {
		t.Fatalf("after Undo: %q", a.Text())
	}
	a.Redo()
	if a.Text() != "one two" {
		t.Fatalf("after Redo: %q", a.Text())
	}
	a.SelectAll()
	a.Copy()
	if s, e := a.Selection(); s != 0 || e != len(a.Text()) || a.Root().Clipboard() != "one two" {
		t.Errorf("SelectAll/Copy: %d-%d %q", s, e, a.Root().Clipboard())
	}
}

func TestTextAreaOnSelect(t *testing.T) {
	a := NewTextArea()
	a.SetText("ab\ncd")
	var got [][2]int
	a.OnSelect = func(s, e int) { got = append(got, [2]int{s, e}) }
	r, _ := newTestRoot(t, 300, 120, a)
	a.Focus()
	a.Select(1, 1)
	press(r, window.KeyDown, 0)
	press(r, window.KeyRight, window.ModShift)
	typeText(r, "x")
	want := [][2]int{{1, 1}, {4, 4}, {4, 5}, {5, 5}}
	if len(got) != len(want) {
		t.Fatalf("OnSelect calls %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("OnSelect calls %v, want %v", got, want)
		}
	}
}

// Text set before the first layout (a field in a bar that was hidden)
// must not leave the field scrolled past its text.
func TestTextFieldSetTextBeforeLayout(t *testing.T) {
	f := NewTextField("Find")
	box := Column(f)
	box.SetHidden(true)
	r, _ := newTestRoot(t, 300, 60, Column(box))
	box.SetHidden(false)
	f.SetText("cat")
	r.Frame()
	if x, _ := f.textOrigin(); x < 0 {
		t.Errorf("text scrolled out of view: origin %v", x)
	}
}

func TestMatchStyler(t *testing.T) {
	m := &MatchStyler{Pattern: regexp.MustCompile("(?i)at")}
	got := m.StyleLine(0, "cat AT x")
	if len(got) != 2 || got[0].Start != 1 || got[1].Start != 4 || got[0].Background != DarkPalette.Highlight {
		t.Fatalf("styles %+v", got)
	}
	th, err := NewTheme(Light)
	if err != nil {
		t.Skip(err)
	}
	m.Theme = th
	if bg := m.StyleLine(0, "at")[0].Background; bg != LightPalette.Highlight {
		t.Errorf("light background %v", bg)
	}
	m.Pattern = regexp.MustCompile("x*")
	if st := m.StyleLine(0, "ab"); len(st) != 0 {
		t.Errorf("empty matches styled: %+v", st)
	}
}
