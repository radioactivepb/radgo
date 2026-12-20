package widget

import (
	"math"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radui/window"
)

// Regression tests for the 0.2.0 bug hunt: #179, #180, #181 and #184.

var spinRoundTripLocales = []string{"en-US", "en-IN", "de-DE", "de-CH", "fr-FR", "sv-SE", "ar-EG", "fa-IR", "hi-IN", "bn-BD", "he-IL", "ja-JP", "tok"}

// TestSpinBoxLocaleRoundTripAllGroupings (#181): what a locale SpinBox shows must read back
// as the same value when the field is committed unchanged.
func TestSpinBoxLocaleRoundTripAllGroupings(t *testing.T) {
	vals := []float64{0, 1, -1, 7.5, -7.5, 12, 123, 1234, -1234, 12345, 123456, 1234567, -1234567.25, 0.5, -0.5, 0.25, 999.999, 1000, 1000000, 12345678.125, 1e9, 1.5e12, 0.001, -0.001, 3.14, 100, 1e15, 65535}
	bad := 0
	for _, tag := range spinRoundTripLocales {
		for _, dec := range []int{0, 1, 2, 3} {
			sf := newSpinFmt(tag, dec)
			if sf == nil {
				continue
			}
			p := math.Pow(10, float64(dec))
			for _, v := range vals {
				want := math.Round(v*p) / p
				text := sf.format(want)
				got, ok := sf.parse(text)
				if !ok || got != want {
					bad++
					if bad <= 40 {
						t.Errorf("%s decimals %d: %v shows as %q, reads back as %v (ok=%v)", tag, dec, want, text, got, ok)
					}
				}
			}
		}
	}
	if bad > 0 {
		t.Logf("%d failures", bad)
	}
}

// TestPasswordFieldPreeditPaint (#179): an input method's preedit in a password
// field whose caret is at the end of the text must not crash Paint.
func TestPasswordFieldPreeditPaint(t *testing.T) {
	f := NewPasswordField("password")
	r, host := newTestRoot(t, 200, 40, f)
	r.SetFocus(f)
	typeText(r, "abc")
	r.Handle(window.IMEEvent{Preedit: "x", CursorBegin: 1, CursorEnd: 1})
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("Paint panicked with a preedit in a password field: %v", p)
		}
	}()
	r.Layout()
	r.Paint(host.Framebuffer())
	// The same in an empty field, with the caret inside the text, and
	// with a preedit of several runes whose cursor is not at its end.
	for _, c := range []struct {
		text    string
		caret   int
		preedit string
		cursor  int
	}{
		{"", 0, "x", 1},
		{"abc", 1, "に", 3},
		{"abc", 3, "にほん", 3},
		{"é", 2, "日本", 0},
		{"abc", 0, "x", -1},
	} {
		f.SetText(c.text)
		f.Select(c.caret, c.caret)
		r.Handle(window.IMEEvent{Preedit: c.preedit, CursorBegin: c.cursor, CursorEnd: c.cursor})
		r.Layout()
		r.Paint(host.Framebuffer())
		// The caret is drawn after one bullet for each rune before it.
		ed := &f.ed
		runes := len([]rune(c.text[:c.caret])) + len([]rune(c.preedit[:ed.preeditCursor]))
		if got, want := ed.toDisplay(ed.caret)+ed.preeditDisplay(ed.preeditCursor), runes*len("•"); got != want {
			t.Errorf("%q caret %d preedit %q cursor %d: caret drawn at display offset %d, want %d", c.text, c.caret, c.preedit, c.cursor, got, want)
		}
	}
}

// TestWordDragAfterTextChange (#180): a double-click that is still held selects by
// words; when the text changes under it (a key press, or the program's
// SetText) the next pointer move must not put the selection past the text.
func TestWordDragAfterTextChange(t *testing.T) {
	f := NewTextField("")
	r, host := newTestRoot(t, 300, 40, f)
	f.SetText("hello wonderful world")
	r.Layout()
	x, y := 120.0, 20.0
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y}) // double-click, held
	a, b := f.Selection()
	if a == b {
		t.Skipf("double-click selected nothing (%d,%d)", a, b)
	}
	press(r, window.KeyA, window.ModPrimary) // select all (Cmd on macOS)
	press(r, window.KeyBackspace, 0)         // and delete: the text is now empty
	if f.Text() != "" {
		t.Fatalf("text %q, want empty", f.Text())
	}
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("panic after the text changed during a word drag: %v", p)
		}
	}()
	move(r, 5, y) // drag left of the word that was double-clicked
	if s, e := f.Selection(); e > len(f.Text()) {
		t.Errorf("selection %d,%d is past the end of the %d-byte text", s, e, len(f.Text()))
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 5, Y: y})
	r.Layout()
	r.Paint(host.Framebuffer())
}

// TestWordDragAfterSetText (#180): the program replaces the text while a
// double-click is held; the drag goes on by characters in the new text.
func TestWordDragAfterSetText(t *testing.T) {
	for _, clicks := range []int{2, 3} {
		f := NewTextField("")
		r, host := newTestRoot(t, 300, 40, f)
		f.SetText("hello wonderful world")
		r.Layout()
		x, y := 120.0, 20.0
		move(r, x, y)
		for i := 0; i < clicks; i++ {
			if i > 0 {
				r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
			}
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
		}
		f.SetText("hi")
		r.Layout()
		move(r, 290, y)
		if s, e := f.Selection(); s < 0 || e > len(f.Text()) {
			t.Errorf("%d clicks: selection %d,%d is outside the %d-byte text", clicks, s, e, len(f.Text()))
		}
		move(r, 2, y)
		if s, e := f.Selection(); s < 0 || e > len(f.Text()) {
			t.Errorf("%d clicks: selection %d,%d is outside the %d-byte text", clicks, s, e, len(f.Text()))
		}
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 2, Y: y})
		r.Layout()
		r.Paint(host.Framebuffer())
	}
}

// TestSpinBoxLocaleGroupSizes (#181): the group sizes are the locale's
// own, and text that does not fit them is still refused.
func TestSpinBoxLocaleGroupSizes(t *testing.T) {
	for _, c := range []struct {
		tag       string
		last, mid int
	}{{"en-US", 3, 3}, {"en-IN", 3, 2}, {"de-DE", 3, 3}, {"tok", 2, 2}} {
		sf := newSpinFmt(c.tag, 0)
		if sf == nil {
			t.Fatalf("%s: no formatter", c.tag)
		}
		if sf.lastGroup != c.last || sf.midGroup != c.mid {
			t.Errorf("%s: groups of %d then %d digits, want %d then %d", c.tag, sf.midGroup, sf.lastGroup, c.mid, c.last)
		}
	}
	de := newSpinFmt("de-DE", 2)
	for _, text := range []string{"3.14", "0.50", "7.5", "1.2345", "1.2.345"} {
		if v, ok := de.parse(text); ok {
			t.Errorf("de-DE: %q read as %v with groups, want it refused", text, v)
		}
	}
	if v, ok := de.parse("1.234.567,25"); !ok || v != 1234567.25 {
		t.Errorf("de-DE: 1.234.567,25 read as %v, %v", v, ok)
	}
	tok := newSpinFmt("tok", 0)
	if v, ok := tok.parse(tok.format(100)); !ok || v != 100 {
		t.Errorf("tok: %q read as %v, %v", tok.format(100), v, ok)
	}
}

// TestCodeEditorWordDragAfterTextChange (#184): as #180, for CodeEditor.
// The word's old offsets may be inside a character of the new text, and
// a selection put there made the next edit cut a character in half.
func TestCodeEditorWordDragAfterTextChange(t *testing.T) {
	c := NewCodeEditor()
	r, _ := newTestRoot(t, 300, 100, c)
	r.SetFocus(c)
	c.SetText("ab cd")
	r.Layout()
	ox, oy := c.origin()
	x, y := c.Bounds().X+ox+c.cellW()*3.5, c.Bounds().Y+oy+c.lineH()/2
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y}) // double-click, held
	if a, b := c.Selection(); a != 3 || b != 5 {
		t.Fatalf("double-click on \"cd\" selected %d,%d, want 3,5", a, b)
	}
	c.Replace(0, 5, "😀😀") // offsets 3 and 5 are now inside the emoji
	move(r, x+c.cellW(), y)
	a, b := c.Selection()
	if txt := c.Text(); !utf8.ValidString(txt[:a]) || !utf8.ValidString(txt[:b]) {
		t.Errorf("selection %d,%d is inside a character of %q", a, b, txt)
	}
	typeText(r, "x")
	if txt := c.Text(); !utf8.ValidString(txt) {
		t.Errorf("text %q is not valid UTF-8", txt)
	}
}
