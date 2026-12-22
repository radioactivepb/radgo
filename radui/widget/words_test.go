//go:build !radui_nodict

package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// Ctrl+Right, Ctrl+Left, Ctrl+Backspace and Ctrl+Delete move and delete by
// the words of Thai text, which has no spaces between them, in every
// editor (#90).
func TestThaiWordKeys(t *testing.T) {
	const w1, w2 = "ภาษา", "ไทย"
	area := NewTextArea()
	area.SetText(w1 + w2)
	code := NewCodeEditor()
	code.SetText(w1 + w2)
	rich := NewRichEditor(nil)
	rich.SetMarkdown(w1 + w2)
	for _, c := range []struct {
		name string
		w    interface {
			Widget
			Text() string
			Selection() (int, int)
			Select(anchor, caret int)
			Focus()
		}
	}{{"TextArea", area}, {"CodeEditor", code}, {"RichEditor", rich}} {
		r, _ := newTestRoot(t, 400, 200, c.w)
		c.w.Focus()
		caret := func(want int, what string) {
			t.Helper()
			if _, got := c.w.Selection(); got != want {
				t.Errorf("%s: %s: caret at %d, want %d", c.name, what, got, want)
			}
		}
		c.w.Select(0, 0)
		press(r, window.KeyRight, ModWord)
		caret(len(w1), "word right")
		press(r, window.KeyRight, ModWord)
		caret(len(w1+w2), "word right twice")
		press(r, window.KeyLeft, ModWord)
		caret(len(w1), "word left")
		c.w.Select(3, 3)
		press(r, window.KeyRight, ModWord)
		caret(len(w1), "word right inside a word")
		press(r, window.KeyDelete, ModWord)
		if got := c.w.Text(); got != w1 {
			t.Errorf("%s: after a word delete: %q", c.name, got)
		}
		press(r, window.KeyBackspace, ModWord)
		if got := c.w.Text(); got != "" {
			t.Errorf("%s: after a word backspace: %q", c.name, got)
		}
	}
}
