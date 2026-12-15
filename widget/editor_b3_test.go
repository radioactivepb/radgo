package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/a11y"
	"git.radon.win/radon/radui-go/window"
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
