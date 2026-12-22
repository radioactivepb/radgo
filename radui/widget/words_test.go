//go:build !radui_nodict

package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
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

// A double click selects the word of the character under the pointer, also
// on its right half, where the nearest caret position is after it (#145).
func TestDoubleClickHalves(t *testing.T) {
	const src = "ab cd\nภาษาไทย"
	a1, a2 := len("ab cd\n"), len("ab cd\nภาษา")
	type editor interface {
		Widget
		Selection() (int, int)
		WindowRect() gfx.Rect
	}
	for _, name := range []string{"TextArea", "RichEditor", "CodeEditor", "RichText", "narrow TextArea"} {
		// Each click gets a new widget, so clicks do not add up.
		for _, c := range []struct{ k, i, a, b int }{ // the character clicked and its word
			{0, 1, 0, 2},
			{1, 2, 0, 2},
			{3, 4, 3, 5},
			{4, 5, 3, 5},
			{a1, a1 + 3, a1, a2},
			{a2 - 3, a2, a1, a2},
			{a2, a2 + 3, a2, len(src)},
			{len(src) - 3, len(src), a2, len(src)},
		} {
			for _, half := range []float64{0.2, 0.8} {
				var w editor
				var pos func(off int) (x, y float64)
				width := 400
				var area *TextArea
				switch name {
				case "narrow TextArea":
					width = 70 // the two Thai words wrap
					fallthrough
				case "TextArea":
					area = NewTextArea()
					area.SetText(src)
					w = area
				case "RichEditor":
					e := NewRichEditor(nil)
					e.SetMarkdown("ab cd\n\nภาษาไทย")
					w, area = e, e.area
				case "CodeEditor":
					e := NewCodeEditor()
					e.SetText(src)
					w = e
					pos = func(off int) (float64, float64) {
						ln := e.buf.LineOf(off)
						ox, oy := e.origin()
						return ox + e.caretX(ln, off), oy + (float64(ln)+0.5)*e.lineH()
					}
				case "RichText":
					e := NewRichText(Span{Text: src})
					e.Selectable = true
					w = e
					pos = func(off int) (float64, float64) {
						x, top, bottom := e.lay.Caret(off)
						return x, (top + bottom) / 2
					}
				}
				if area != nil {
					pos = func(off int) (float64, float64) {
						x, top, bottom := area.ed.lay.Caret(off)
						ox, oy := area.textOrigin()
						return ox + x, oy + (top+bottom)/2
					}
				}
				r, _ := newTestRoot(t, width, 200, w)
				if err := r.Frame(); err != nil {
					t.Fatal(err)
				}
				x0, y := pos(c.k)
				x1, y1 := pos(c.i)
				if y1 != y { // wrapped after k
					x1 = x0 + 6
				}
				wr := w.WindowRect()
				x := wr.X + x0 + half*(x1-x0)
				click(r, x, wr.Y+y)
				click(r, x, wr.Y+y)
				if a, b := w.Selection(); a != c.a || b != c.b {
					t.Errorf("%s: %v into character %d: selected %d to %d, want %d to %d", name, half, c.k, a, b, c.a, c.b)
				}
			}
		}
	}
}
