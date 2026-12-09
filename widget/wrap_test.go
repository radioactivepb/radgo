package widget

import (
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
