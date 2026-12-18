package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/window"
)

// radui-go issue #216: an edit that joins a lone "\r" and a "\n" into
// one "\r\n" line break must not leave the caret between them, or an
// IME preedit there panics in row.
func TestIssue216CaretNotInsideCRLF(t *testing.T) {
	const src = "a\rb\nnext" // deleting "b" joins "\r" and "\n"
	cases := []struct {
		name string
		edit func(c *CodeEditor, r *Root)
	}{
		{"Backspace", func(c *CodeEditor, r *Root) {
			c.Select(3, 3)
			press(r, window.KeyBackspace, 0)
		}},
		{"Delete", func(c *CodeEditor, r *Root) {
			c.Select(2, 2)
			press(r, window.KeyDelete, 0)
		}},
		{"Replace", func(c *CodeEditor, r *Root) {
			c.Select(3, 3)
			c.Replace(2, 3, "")
		}},
		{"IMEDeleteBefore", func(c *CodeEditor, r *Root) {
			c.Select(3, 3)
			r.Handle(window.IMEEvent{DeleteBefore: 1, CursorBegin: -1, CursorEnd: -1})
		}},
		{"Redo", func(c *CodeEditor, r *Root) {
			c.Select(3, 3)
			c.Replace(2, 3, "")
			c.Undo()
			c.Redo()
		}},
		{"BufferEdit", func(c *CodeEditor, r *Root) {
			c.Select(3, 3)
			c.Buffer().Delete(2, 1)
		}},
		{"SelectionAnchor", func(c *CodeEditor, r *Root) {
			c.Select(3, 7)
			c.Replace(2, 3, "")
		}},
	}
	// An assistive technology setting the selection inside "\r\n".
	t.Run("A11ySetSelection", func(t *testing.T) {
		c, r, _ := newTestCode(t, "a\r\nnext")
		c.AccessRequest(-1, a11y.Request{Kind: a11y.SetSelection, Start: 2, End: 2})
		r.Handle(window.IMEEvent{Preedit: "か", CursorBegin: -1, CursorEnd: -1})
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		if a, b := c.Selection(); a != 1 || b != 1 {
			t.Errorf("selection %d,%d, want 1,1", a, b)
		}
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, r, _ := newTestCode(t, src)
			tc.edit(c, r)
			if got := c.Text(); got != "a\r\nnext" {
				t.Fatalf("text %q, want %q", got, "a\r\nnext")
			}
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("IME preedit after the edit: panic: %v", p)
				}
			}()
			r.Handle(window.IMEEvent{Preedit: "か", CursorBegin: -1, CursorEnd: -1})
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			for _, o := range []int{c.anchor.Offset(), c.caret.Offset()} {
				if o == 2 {
					t.Errorf("offset %d is inside \"\\r\\n\"", o)
				}
			}
		})
	}
}
