//go:build !radui_nodict

package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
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

// A double click selects the word of the character under the pointer, on
// either half of it (#145): the nearest caret position is behind it on one,
// and somewhere else altogether where the direction of the text changes.
func TestDoubleClickHalves(t *testing.T) {
	const he, km = "שלום", "ភាសា\u200bភាសា"
	type word struct{ a, b int }
	type editor interface {
		Widget
		Selection() (int, int)
		WindowRect() gfx.Rect
	}
	for _, c := range []struct {
		text  string
		width int
		words []string
	}{
		{"ab cd", 400, []string{"ab", " ", "cd"}},
		{"ภาษาไทย", 400, []string{"ภาษา", "ไทย"}},
		{"ภาษาไทย", 70, []string{"ภาษา", "ไทย"}}, // wrapped between the words
		{"hello " + he + " abc", 400, []string{"hello", " ", he, " ", "abc"}},
		{he + " hello", 400, []string{he, " ", "hello"}},
		{"foo ابجد", 400, []string{"foo", " ", "ابجد"}},
		{km, 400, []string{"ភាសា", "\u200b", "ភាសា"}},
	} {
		at := map[int]word{} // by byte offset
		n := 0
		for _, w := range c.words {
			for i := range len(w) {
				at[n+i] = word{n, n + len(w)}
			}
			n += len(w)
		}
		for _, name := range []string{"TextArea", "RichEditor", "CodeEditor", "RichText"} {
			if name == "CodeEditor" && c.width < 400 {
				continue // it does not wrap
			}
			// Each click gets a new widget, so clicks do not add up.
			open := func() (*Root, editor, func(off int) (*text.Layout, float64, float64)) {
				var w editor
				var pos func(off int) (*text.Layout, float64, float64)
				var area *TextArea
				switch name {
				case "TextArea":
					area = NewTextArea()
					area.SetText(c.text)
					w = area
				case "RichEditor":
					e := NewRichEditor(nil)
					e.SetMarkdown(c.text)
					w, area = e, e.area
				case "CodeEditor":
					e := NewCodeEditor()
					e.SetText(c.text)
					w = e
					pos = func(int) (*text.Layout, float64, float64) {
						ox, oy := e.origin()
						return e.row(0).lay, ox, oy
					}
				case "RichText":
					e := NewRichText(Span{Text: c.text})
					e.Selectable = true
					w = e
					pos = func(int) (*text.Layout, float64, float64) { return e.lay.Layout, 0, 0 }
				}
				if area != nil {
					pos = func(int) (*text.Layout, float64, float64) {
						ox, oy := area.textOrigin()
						b := area.ed.lay.paras[0]
						return b.lay, ox + b.x, oy + b.y
					}
				}
				r, _ := newTestRoot(t, c.width, 200, w)
				if err := r.Frame(); err != nil {
					t.Fatal(err)
				}
				return r, w, pos
			}
			_, _, pos := open()
			lay, _, _ := pos(0)
			for li := range lay.Lines {
				for _, run := range lay.Lines[li].Runs {
					for _, g := range run.Glyphs {
						if g.Advance < 3 {
							continue
						}
						for _, half := range []float64{0.2, 0.8} {
							r, w, pos := open()
							_, ox, oy := pos(0)
							ln := &lay.Lines[li]
							wr := w.WindowRect()
							x := wr.X + ox + ln.X + run.X + g.X + half*g.Advance
							y := wr.Y + oy + ln.Y - ln.Ascent/3
							click(r, x, y)
							click(r, x, y)
							want := at[g.Cluster]
							if name == "CodeEditor" && c.text[g.Cluster] == ' ' {
								continue // it takes the word before a space
							}
							if a, b := w.Selection(); a != want.a || b != want.b {
								t.Errorf("%s %q: %v into the glyph of byte %d: selected %q, want %q", name, c.text, half, g.Cluster, c.text[a:b], c.text[want.a:want.b])
							}
						}
					}
				}
			}
		}
	}
}

// A double click past the end of a line selects its last word, and a drag
// by words takes in the word it reaches, on both sides.
func TestDoubleClickDrag(t *testing.T) {
	area := NewTextArea()
	area.SetText("ab cd ef\ngh")
	code := NewCodeEditor()
	code.SetText("ab cd ef\ngh")
	for _, w := range []interface {
		Widget
		Selection() (int, int)
		WindowRect() gfx.Rect
	}{area, code} {
		r, _ := newTestRoot(t, 400, 200, w)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		wr := w.WindowRect()
		x := func(off int) float64 {
			if w == Widget(code) {
				ox, _ := code.origin()
				return wr.X + ox + code.caretX(0, off)
			}
			ox, _ := area.textOrigin()
			cx, _, _ := area.ed.lay.Caret(off)
			return wr.X + ox + cx
		}
		y := wr.Y + 14
		check := func(what string, a, b int) {
			t.Helper()
			s, e := w.Selection()
			if s != a || e != b {
				t.Errorf("%T: %s: selected %d to %d, want %d to %d", w, what, s, e, a, b)
			}
		}
		mid := (x(4) + x(5)) / 2
		click(r, mid, y)
		move(r, mid, y)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: mid, Y: y})
		check("double click", 3, 5)
		move(r, x(1)+0.8*(x(2)-x(1)), y) // the right half of b
		check("drag to the word before", 0, 5)
		move(r, x(7)+1, y)
		check("drag to the word after", 3, 8)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: x(7) + 1, Y: y})
		click(r, wr.X+380, y+60) // another place, to end the clicks
		click(r, wr.X+200, y)
		click(r, wr.X+200, y)
		check("double click past the end", 6, 8)
	}
}
