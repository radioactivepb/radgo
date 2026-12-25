package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// CaretRect of a text widget that is not in a Root is empty, as a
// CodeEditor's was; it panicked for the others.
func TestCaretRectOutsideRoot(t *testing.T) {
	for name, w := range map[string]interface{ CaretRect() gfx.Rect }{
		"TextField":  NewTextField("x"),
		"TextArea":   NewTextArea(),
		"RichEditor": NewRichEditor(nil),
		"CodeEditor": NewCodeEditor(),
	} {
		if r := w.CaretRect(); r != (gfx.Rect{}) {
			t.Errorf("%s: CaretRect() = %v, want an empty rectangle", name, r)
		}
	}
}
