package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// #142: DeleteAfter with the caret at the end of the text must not panic.
func TestIMEDeleteAfterAtEnd(t *testing.T) {
	f := NewTextField("")
	newTestRoot(t, 300, 60, f)
	f.SetText("abc")
	f.IME(window.IMEEvent{DeleteAfter: 1, CursorBegin: -1, CursorEnd: -1})
	if f.Text() != "abc" {
		t.Fatalf("got %q", f.Text())
	}
}

// #146: an a11y edit calls OnChange once.
func TestAccessRequestOnChangeOnce(t *testing.T) {
	f := NewTextField("")
	newTestRoot(t, 300, 60, f)
	n := 0
	f.OnChange = func(string) { n++ }
	f.AccessRequest(-1, a11y.Request{Kind: a11y.SetText, Str: "hi"})
	if n != 1 || f.Text() != "hi" {
		t.Fatalf("TextField: OnChange called %d times, text %q", n, f.Text())
	}
	a := NewTextArea()
	newTestRoot(t, 300, 100, a)
	m := 0
	a.OnChange = func(string) { m++ }
	a.AccessRequest(-1, a11y.Request{Kind: a11y.SetText, Str: "hi"})
	if m != 1 || a.Text() != "hi" {
		t.Fatalf("TextArea: OnChange called %d times, text %q", m, a.Text())
	}
}

// #147: Replace is a program's edit, so it applies when read-only; a
// Replace that changes nothing leaves the caret and undo alone.
func TestReplaceReadOnly(t *testing.T) {
	a := NewTextArea()
	newTestRoot(t, 300, 100, a)
	a.SetText("hello")
	a.SetReadOnly(true)
	a.Replace(0, 5, "world")
	if a.Text() != "world" {
		t.Fatalf("got %q", a.Text())
	}
	if !a.ed.readOnly {
		t.Fatal("read-only lost")
	}
	f := NewTextField("")
	newTestRoot(t, 300, 60, f)
	f.SetText("abc")
	f.SetReadOnly(true)
	f.Replace(0, 1, "xy")
	if f.Text() != "xybc" {
		t.Fatalf("field got %q", f.Text())
	}
}

func TestReplaceNoopKeepsCaretAndUndo(t *testing.T) {
	a := NewTextArea()
	newTestRoot(t, 300, 100, a)
	a.SetText("hello")
	a.ed.insert("!", kindType)
	caret, undo, after := a.ed.caret, len(a.ed.undo), a.ed.undo[len(a.ed.undo)-1].after
	a.Replace(0, 0, "")
	if a.ed.caret != caret || len(a.ed.undo) != undo || a.ed.undo[undo-1].after != after {
		t.Fatalf("no-op Replace changed state: caret %d->%d", caret, a.ed.caret)
	}
}

// #148: a one-line field never holds a line break, whichever way the
// text arrives.
func TestOneLineFieldRejectsLineBreaks(t *testing.T) {
	const in = "a\rb c d\u0085e\r\nf\ng"
	const want = "a b c d e f g"
	f := NewTextField("")
	newTestRoot(t, 300, 60, f)
	f.SetText(in)
	if f.Text() != want {
		t.Fatalf("SetText: %q", f.Text())
	}
	f.SetText("")
	f.IME(window.IMEEvent{Commit: in, CursorBegin: -1, CursorEnd: -1})
	if f.Text() != want {
		t.Fatalf("IME: %q", f.Text())
	}
	f.SetText("xy")
	f.Replace(1, 1, in)
	if f.Text() != "x"+want+"y" {
		t.Fatalf("Replace: %q", f.Text())
	}
	f.SetText("")
	f.AccessRequest(-1, a11y.Request{Kind: a11y.InsertText, Str: in})
	if f.Text() != want {
		t.Fatalf("a11y insert: %q", f.Text())
	}
	f.AccessRequest(-1, a11y.Request{Kind: a11y.SetText, Str: in})
	if f.Text() != want {
		t.Fatalf("a11y set: %q", f.Text())
	}
	// A text area keeps its breaks.
	a := NewTextArea()
	newTestRoot(t, 300, 100, a)
	a.SetText("a\nb")
	if a.Text() != "a\nb" {
		t.Fatalf("TextArea: %q", a.Text())
	}
}

// #149: a password is one word for double click and Ctrl+arrow.
func TestPasswordIsOneWord(t *testing.T) {
	f := NewPasswordField("")
	r, _ := newTestRoot(t, 300, 60, f)
	r.Frame()
	f.SetText("hunter2 is my pass")
	r.Frame()
	x, y := f.textOrigin()
	f.Event(&PointerEvent{Kind: PointerDown, Button: window.ButtonLeft, Clicks: 2, Pos: gfx.Point{X: x + 2, Y: y + 5}})
	if a, b := f.Selection(); a != 0 || b != len(f.Text()) {
		t.Fatalf("double click selected [%d,%d)", a, b)
	}
	f.Select(0, 0)
	f.ed.key(&KeyEvent{Pressed: true, Key: window.KeyRight, Mods: ModWord}, 0)
	if f.ed.caret != len(f.Text()) {
		t.Fatalf("Ctrl+Right moved to %d", f.ed.caret)
	}
	f.ed.key(&KeyEvent{Pressed: true, Key: window.KeyLeft, Mods: ModWord}, 0)
	if f.ed.caret != 0 {
		t.Fatalf("Ctrl+Left moved to %d", f.ed.caret)
	}
	// A plain field still has words.
	g := NewTextField("")
	newTestRoot(t, 300, 60, g)
	g.SetText("ab cd")
	if g.ed.nextWord(0) != 2 {
		t.Fatalf("plain nextWord %d", g.ed.nextWord(0))
	}
}
