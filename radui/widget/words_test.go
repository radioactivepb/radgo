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

// Past the end of a line wrapped without a space, a double click selects
// the last word of that line, not the first of the next one, and a drag by
// words to there takes in no more. A drag to the left takes in the word it
// reaches also from the far half of its last letter.
func TestDoubleClickWrappedEnd(t *testing.T) {
	const w1, w2 = "ภาษา", "ไทย"
	area := NewTextArea()
	area.SetText(w1 + w2)
	rich := NewRichText(Span{Text: w1 + w2})
	rich.Selectable = true
	for _, w := range []interface {
		Widget
		Selection() (int, int)
		WindowRect() gfx.Rect
	}{area, rich} {
		width := 70
		if w == Widget(rich) {
			width = 55 // it has no padding
		}
		r, _ := newTestRoot(t, width, 200, w)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		var ox, oy, end, top, bottom, top2 float64
		if w == Widget(area) {
			ox, oy = area.textOrigin()
			end, top, bottom = area.ed.lay.Caret(len(w1) - len("า"))
			_, top2, _ = area.ed.lay.Caret(len(w1))
		} else {
			end, top, bottom = rich.lay.Caret(len(w1) - len("า"))
			_, top2, _ = rich.lay.Caret(len(w1))
		}
		if top2 <= top {
			t.Fatalf("%T: the text did not wrap", w)
		}
		wr := w.WindowRect()
		x, y := wr.X+wr.W-2, wr.Y+oy+(top+bottom)/2
		if x < wr.X+ox+end+8 {
			t.Fatalf("%T: no room past the end of the line", w)
		}
		click(r, x, y)
		click(r, x, y)
		if a, b := w.Selection(); a != 0 || b != len(w1) {
			t.Errorf("%T: past the end of line 1: selected %d to %d, want %q", w, a, b, w1)
		}
	}

	r, _ := newTestRoot(t, 70, 200, area)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	wr := area.WindowRect()
	ox, oy := area.textOrigin()
	at := func(off int, dx float64) (float64, float64) {
		x, top, bottom := area.ed.lay.Caret(off)
		return wr.X + ox + x + dx, wr.Y + oy + (top+bottom)/2
	}
	x, y := at(0, 3)
	click(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	move(r, wr.X+wr.W-2, y)
	if a, b := area.Selection(); a != 0 || b != len(w1) {
		t.Errorf("drag past the end of line 1: selected %d to %d, want %q", a, b, w1)
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: x, Y: y})
}

// A word drag to the left takes in the word it reaches, also from the far
// half of its last letter, where the nearest caret is that of the word the
// drag began in.
func TestDoubleClickDragLeft(t *testing.T) {
	const w1, w2 = "ภาษา", "ไทย"
	area := NewTextArea()
	area.SetText(w1 + w2)
	code := NewCodeEditor()
	code.SetText(w1 + w2)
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
		click(r, x(len(w1))+3, y)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x(len(w1)) + 3, Y: y})
		if a, b := w.Selection(); a != len(w1) || b != len(w1+w2) {
			t.Fatalf("%T: double click: selected %d to %d", w, a, b)
		}
		move(r, x(len(w1))-1, y)
		if a, b := w.Selection(); a != 0 || b != len(w1+w2) {
			t.Errorf("%T: drag to the left: selected %d to %d, want all", w, a, b)
		}
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: x(len(w1)) - 1, Y: y})
	}
}
