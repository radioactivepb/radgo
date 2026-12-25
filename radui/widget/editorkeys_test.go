package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Up and Down keep the column they started from until the caret moves some
// other way.
func TestUpDownColumnAfterMove(t *testing.T) {
	const text = "0123456789\nab\n0123456789\nab\n0123456789"
	r, _, c := codeWith(t, text)
	a := NewTextArea()
	a.SetText(text)
	e := NewRichEditor(nil)
	for _, ed := range []struct {
		name  string
		w     Widget
		sel   func(anchor, caret int)
		caret func() int
	}{
		{"CodeEditor", c, c.Select, func() int { return c.caret.Offset() }},
		{"TextArea", a, a.Select, func() int { return a.ed.caret }},
		{"RichEditor", e, e.Select, func() int { return e.area.ed.caret }},
	} {
		if ed.w == Widget(e) {
			r, _ = newTestRoot(t, 400, 400, e)
			if err := e.SetMarkdown(strings.ReplaceAll(text, "\n", "\n\n")); err != nil {
				t.Fatal(err)
			}
			e.Focus()
		} else {
			r.SetContent(ed.w)
			ed.w.WidgetBase().Focus()
		}
		r.Frame()
		ed.sel(14, 14)
		cr := ed.w.(interface{ CaretRect() gfx.Rect }).CaretRect()
		third := gfx.Point{X: cr.X + 1, Y: cr.Y + cr.H/2} // the start of the third line
		for _, m := range []struct {
			name string
			do   func()
			want int // after one more Down
		}{
			{"nothing", func() {}, 22},
			{"Left", func() { press(r, window.KeyLeft, 0) }, 15},
			{"Right", func() { press(r, window.KeyRight, 0) }, 25},
			{"Home", func() { press(r, window.KeyHome, 0) }, 14},
			{"right click", func() {
				p := third
				r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: p.X, Y: p.Y})
				r.Handle(window.ButtonEvent{Button: window.ButtonRight, X: p.X, Y: p.Y})
				press(r, window.KeyEscape, 0)
			}, 25},
		} {
			ed.sel(8, 8)
			press(r, window.KeyDown, 0)
			if ed.caret() != 13 {
				t.Fatalf("%s: Down from 8 goes to %d", ed.name, ed.caret())
			}
			m.do()
			press(r, window.KeyDown, 0)
			if got := ed.caret(); got != m.want {
				t.Errorf("%s, %s: Down goes to %d, want %d", ed.name, m.name, got, m.want)
			}
		}
	}
}

// A key that ends a composition does what it does without one: Enter goes
// on with a list, leaves a heading, and takes no completion.
func TestKeyEndsCompositionFirst(t *testing.T) {
	const pre = "日本"
	for _, c := range []struct {
		src  string
		at   int
		key  window.Key
		want string
	}{
		{"# Title\n", 5, window.KeyEnter, "# Title日本\n\nx\n"},
		{"- a\n", 1, window.KeyEnter, "- a日本\n- x\n"},
		{"- a\n- b\n", 3, window.KeyTab, "- a\n  - b日本x\n"},
	} {
		e, r := richEditorRoot(t, c.src)
		e.Select(c.at, c.at)
		compose(r, pre, len(pre))
		press(r, c.key, 0)
		typeText(r, "x")
		if got := e.Markdown(); got != c.want {
			t.Errorf("%q: %q, want %q", c.src, got, c.want)
		}
	}

	a := NewTextArea()
	a.ContinueLists = true
	a.SetText("- a")
	r, _ := newTestRoot(t, 300, 200, a)
	a.Focus()
	a.Select(3, 3)
	r.Frame()
	compose(r, pre, len(pre))
	press(r, window.KeyEnter, 0)
	if want := "- a日本\n- "; a.Text() != want {
		t.Errorf("ContinueLists: %q, want %q", a.Text(), want)
	}

	r, _, c := codeWith(t, "")
	c.OnComplete = func(int) []CompletionItem { return []CompletionItem{{Label: "print"}} }
	typeText(r, "p")
	press(r, window.KeySpace, window.ModCtrl)
	r.Frame()
	if c.comp == nil {
		t.Fatal("no completions")
	}
	compose(r, pre, len(pre))
	press(r, window.KeyEnter, 0)
	if want := "p日本\n"; c.Text() != want || c.preedit != "" {
		t.Errorf("CodeEditor: %q composing %q, want %q", c.Text(), c.preedit, want)
	}

	r, _, f := fieldWith(t, "a")
	var got string
	f.OnKey = func(e *KeyEvent) bool {
		if e.Pressed && e.Key == window.KeyEnter {
			got = f.Text()
		}
		return false
	}
	compose(r, pre, len(pre))
	press(r, window.KeyEnter, 0)
	if want := "a日本"; got != want {
		t.Errorf("OnKey sees %q, want %q", got, want)
	}
}
