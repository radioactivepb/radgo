package widget

import (
	"testing"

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
