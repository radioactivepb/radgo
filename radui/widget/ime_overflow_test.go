package widget

import (
	"math"
	"testing"

	"git.radon.win/radon/radui-go/v2/window"
)

// Radui-go issue #176: an input method delete count near the int limit
// (delete_surrounding_text lengths are uint32, so near MaxInt32 on
// 32-bit) overflowed b+DeleteAfter and panicked; a negative count
// overflowed a-DeleteBefore and deleted from the start of the text.
func TestIMEDeleteCountOverflow(t *testing.T) {
	cases := []struct {
		before, after int
		want          string
	}{
		{0, math.MaxInt, "a"},
		{0, math.MaxInt32, "a"},
		{math.MaxInt, 0, "bc"},
		{math.MinInt, 1, "ac"},
		{1, math.MinInt, "bc"},
	}
	for _, k := range cases {
		e := window.IMEEvent{DeleteBefore: k.before, DeleteAfter: k.after, CursorBegin: -1, CursorEnd: -1}

		f := NewTextField("")
		newTestRoot(t, 300, 60, f)
		f.SetText("abc")
		f.Select(1, 1)
		f.IME(e)
		if f.Text() != k.want {
			t.Errorf("TextField delete %d,%d: text %q, want %q", k.before, k.after, f.Text(), k.want)
		}

		a := NewTextArea()
		newTestRoot(t, 300, 100, a)
		a.SetText("abc")
		a.Select(1, 1)
		a.IME(e)
		if a.Text() != k.want {
			t.Errorf("TextArea delete %d,%d: text %q, want %q", k.before, k.after, a.Text(), k.want)
		}

		c := NewCodeEditor()
		newTestRoot(t, 300, 100, c)
		c.SetText("abc")
		c.Select(1, 1)
		c.IME(e)
		if c.Text() != k.want {
			t.Errorf("CodeEditor delete %d,%d: text %q, want %q", k.before, k.after, c.Text(), k.want)
		}
	}
}
