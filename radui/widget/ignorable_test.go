package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// TestClickEndOfLineIgnorable: a click past the end of a line of
// text that starts with a zero-width character (U+200B, soft hyphen,
// U+FEFF, LRM/RLM) must put the caret at the end, not at offset 0.
func TestClickEndOfLineIgnorable(t *testing.T) {
	for _, s := range []string{"ab", "\u200bab", "\u00adab", "\ufeffab", "\u200eab"} {
		f := NewTextField("")
		r, _ := newTestRoot(t, 300, 40, f)
		f.SetText(s)
		r.Layout()
		x, y := 250.0, 20.0
		move(r, x, y)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
		typeText(r, "Z")
		if got, want := f.Text(), s+"Z"; got != want {
			t.Errorf("text %q: click at the end of the line, type Z: got %q, want %q", s, got, want)
		}
	}
}

// TestOneLineFieldVTFF: a one-line field must stay one line for
// every character text.Layout breaks lines at; #148 covered CR, LF, NEL,
// U+2028 and U+2029 but not VT (U+000B) and FF (U+000C).
func TestOneLineFieldVTFF(t *testing.T) {
	f := NewTextField("")
	r, _ := newTestRoot(t, 300, 60, f)
	f.SetText("a b")
	r.Layout()
	one := f.ed.layout(Inf).Height
	for _, s := range []string{"a\vb", "a\fb"} {
		f.SetText(s)
		r.Layout()
		if h := f.ed.layout(Inf).Height; h > one*1.5 {
			t.Errorf("one-line TextField with text %q is laid out %.1f high; one line is %.1f", f.Text(), h, one)
		}
	}
}
