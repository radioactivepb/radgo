package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// compose sends the preedit s, with the input method's cursor at byte cur.
func compose(r *Root, s string, cur int) {
	r.Handle(window.IMEEvent{Preedit: s, CursorBegin: cur, CursorEnd: cur})
	r.Frame()
}

// The view follows the input method's cursor, not the start of the text
// being composed.
func TestComposedTextStaysInView(t *testing.T) {
	pre := strings.Repeat("にほんご", 20)
	for _, cur := range []int{len(pre), len(pre) / 2, 0} {
		r, _, f := fieldWith(t, "")
		compose(r, pre, cur)
		x, _, _ := f.ed.cursorIn(f.ed.layout(Inf))
		ox, _ := f.textOrigin()
		in := f.inner()
		if x += ox; x < in.X-1 || x > in.X+in.W+1 {
			t.Errorf("TextField, cursor %d: at x %.0f, the text area is %.0f..%.0f", cur, x, in.X, in.X+in.W)
		}

		r, _, c := codeWith(t, "a\nb")
		compose(r, pre, cur)
		cx, _ := c.origin()
		if x := cx + c.cursorX(0); x < c.gutterW() || x > c.rect.W {
			t.Errorf("CodeEditor, cursor %d: at x %.0f, the text is at %.0f..%.0f", cur, x, c.gutterW(), c.rect.W)
		}
		compose(r, "", -1)
		if c.s.off.X != 0 {
			t.Errorf("CodeEditor: still scrolled by %.0f after the composition was cancelled", c.s.off.X)
		}
	}

	host := &imeLogHost{testHost: newTestHost(300, 150)}
	r := NewRoot(host, testTheme(t, Light))
	a := NewTextArea()
	a.SetText(strings.Repeat("line\n", 30))
	r.SetContent(a)
	r.Frame()
	a.Focus()
	r.Frame()
	press(r, window.KeyEnd, window.ModPrimary)
	pre = strings.Repeat("にほんご", 30) // wraps
	compose(r, pre, len(pre))
	_, top, bot := a.ed.cursorIn(a.ed.current())
	if _, oy := a.textOrigin(); oy+top < 0 || oy+bot > a.rect.H {
		t.Errorf("TextArea: cursor at y %.0f..%.0f, the area is %.0f high", oy+top, oy+bot, a.rect.H)
	}
}

// The window losing the focus commits what is being composed: input
// methods drop it then, and the field would show text that is not there.
func TestWindowFocusLossCommitsComposition(t *testing.T) {
	r, host, f := fieldWith(t, "go ")
	var submitted []string
	f.OnSubmit = func(s string) { submitted = append(submitted, s) }
	compose(r, "にほん", 9)
	r.Handle(window.FocusEvent{Focused: false})
	if f.Text() != "go にほん" || f.ed.preedit != "" {
		t.Fatalf("text %q, composing %q", f.Text(), f.ed.preedit)
	}
	// An input method that commits by itself is too late.
	r.Handle(window.IMEEvent{Commit: "にほん", CursorBegin: -1, CursorEnd: -1})
	r.Frame()
	r.Handle(window.FocusEvent{Focused: true})
	r.Frame()
	if n := len(host.log); n < 2 || host.log[n-2] != "disable" || host.log[n-1] != `enable "go にほん"` {
		t.Errorf("the input method was told %q", host.log)
	}
	typeText(r, "x")
	press(r, window.KeyEnter, 0)
	if len(submitted) != 1 || submitted[0] != "go にほんx" {
		t.Errorf("submitted %q", submitted)
	}
}

// A press in the text, or a key that the input method does not take, ends
// a composition where it is, not where the caret goes.
func TestCompositionStaysWhereComposed(t *testing.T) {
	const pre = "にほん"
	for _, c := range []struct {
		what string
		do   func(r *Root, f *TextField)
		want string // after an X typed next
	}{
		{"click", func(r *Root, f *TextField) {
			p := caretPoint(f, 0)
			click(r, p.X+1, p.Y)
		}, "Xhello world " + pre},
		{"double click", func(r *Root, f *TextField) {
			p := caretPoint(f, 1)
			click(r, p.X+1, p.Y)
			click(r, p.X+1, p.Y)
		}, "X world " + pre},
		{"Home", func(r *Root, _ *TextField) { press(r, window.KeyHome, 0) }, "Xhello world " + pre},
		{"Left", func(r *Root, _ *TextField) { press(r, window.KeyLeft, 0) }, "hello world にほXん"},
		{"Backspace", func(r *Root, _ *TextField) { press(r, window.KeyBackspace, 0) }, "hello world にほX"},
		{"Undo", func(r *Root, _ *TextField) { press(r, window.KeyZ, window.ModPrimary) }, "hello world X"},
	} {
		r, host, f := fieldWith(t, "hello world ")
		compose(r, pre, len(pre))
		host.log = nil
		c.do(r, f)
		// What the input method says of the old composition is dropped.
		r.Handle(window.IMEEvent{Commit: "日本", CursorBegin: -1, CursorEnd: -1})
		if len(host.log) != 1 || host.log[0] != "disable" {
			t.Errorf("%s: the input method was told %q, want it off", c.what, host.log)
		}
		r.Frame()
		if len(host.log) != 2 {
			t.Errorf("%s: the input method was told %q, want it on again", c.what, host.log)
		}
		typeText(r, "X")
		if f.Text() != c.want {
			t.Errorf("%s: %q, want %q", c.what, f.Text(), c.want)
		}
	}

	r, _, c := codeWith(t, "ab\ncd")
	c.Select(5, 5)
	compose(r, pre, len(pre))
	w := c.WindowRect()
	ox, oy := c.origin()
	click(r, w.X+ox+1, w.Y+oy+c.lineH()/2)
	r.Handle(window.IMEEvent{Commit: "日本", CursorBegin: -1, CursorEnd: -1})
	if s, e := c.Selection(); c.Text() != "ab\ncd"+pre || s != 0 || e != 0 {
		t.Errorf("CodeEditor, click: %q, caret %d", c.Text(), e)
	}
	r.Frame()
	c.Select(0, 0)
	compose(r, pre, len(pre))
	press(r, window.KeyZ, window.ModPrimary)
	if c.Text() != "ab\ncd"+pre {
		t.Errorf("CodeEditor, Undo: %q", c.Text())
	}
}

// OnChange may take the field away when a click commits its composition.
func TestFieldRemovedByCommitOnClick(t *testing.T) {
	r, _, f := fieldWith(t, "hello")
	compose(r, "にほん", 9)
	f.OnChange = func(string) { r.SetContent(NewLabel("done")) }
	p := caretPoint(f, 0)
	click(r, p.X+1, p.Y)
	r.Frame()
	if f.Text() != "helloにほん" {
		t.Errorf("text %q", f.Text())
	}
}

// One Undo takes back an input method's correction, which deletes and
// commits in one event.
func TestUndoInputMethodCorrection(t *testing.T) {
	correct := window.IMEEvent{DeleteBefore: 3, Commit: "the", CursorBegin: -1, CursorEnd: -1}
	r, _, f := fieldWith(t, "I saw teh")
	changes := 0
	f.OnChange = func(string) { changes++ }
	r.Handle(correct)
	if f.Text() != "I saw the" || changes != 1 {
		t.Errorf("TextField: %q after %d changes, want one", f.Text(), changes)
	}
	press(r, window.KeyZ, window.ModPrimary)
	if f.Text() != "I saw teh" {
		t.Errorf("TextField, Undo: %q", f.Text())
	}
	// A Filter that refuses what is committed leaves the deletion.
	f.Filter = func(c rune) bool { return c != 't' && c != 'h' && c != 'e' }
	r.Handle(correct)
	if f.Text() != "I saw " {
		t.Errorf("TextField with a Filter: %q", f.Text())
	}

	r, _, c := codeWith(t, "I saw teh")
	c.Select(9, 9)
	r.Handle(correct)
	if c.Text() != "I saw the" {
		t.Errorf("CodeEditor: %q", c.Text())
	}
	press(r, window.KeyZ, window.ModPrimary)
	if c.Text() != "I saw teh" {
		t.Errorf("CodeEditor, Undo: %q", c.Text())
	}
}

// A CodeEditor offers completions for what an input method commits as for
// what is typed, and narrows an open list by it, but offers none for a
// composition that a click or losing the focus ended.
func TestCodeCompletionInputMethod(t *testing.T) {
	r, _, c := codeWith(t, "")
	asked := 0
	c.CompleteOn = "."
	c.AutoComplete = true
	c.OnComplete = func(int) []CompletionItem {
		asked++
		return []CompletionItem{{Label: "Print"}, {Label: "Scan"}}
	}
	commit := func(s string) { r.Handle(window.IMEEvent{Commit: s, CursorBegin: -1, CursorEnd: -1}) }
	commit(".")
	if asked != 1 || c.comp == nil {
		t.Fatalf("asked %d times after a dot, list open: %v", asked, c.comp != nil)
	}
	commit("S")
	if c.comp == nil || len(c.comp.hits) != 1 {
		t.Errorf("the list was not narrowed")
	}
	commit(" ")
	if c.comp != nil {
		t.Errorf("a space left the list open")
	}
	asked = 0
	compose(r, "x", 1)
	r.Handle(window.FocusEvent{Focused: false})
	if asked != 0 || c.Text() != ".S x" {
		t.Errorf("window lost the focus: asked %d times, text %q", asked, c.Text())
	}
}
