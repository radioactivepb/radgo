package widget

import (
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// What a screen reader asks of the text widgets, and hears from them.

// accTextNode returns the node of the tree's one text area or field.
func accTextNode(t *testing.T, r *Root) *a11y.Node {
	t.Helper()
	for _, n := range r.AccessTree("x").Nodes {
		if n.Role == a11y.RoleTextArea || n.Role == a11y.RoleTextField {
			return n
		}
	}
	t.Fatal("no text node")
	return nil
}

func accAsk(t *testing.T, r *Root, q a11y.Request) {
	t.Helper()
	q.Node = accTextNode(t, r).ID
	r.HandleAccess(q)
	r.Frame()
}

func accSelect(t *testing.T, r *Root, a, b int) {
	t.Helper()
	accAsk(t, r, a11y.Request{Kind: a11y.SetSelection, Start: a, End: b})
}

func TestAccessCaretMoveScrollsIntoView(t *testing.T) {
	src := strings.Repeat("line\n", 200) + "the end"
	a := NewTextArea()
	a.SetText(src)
	r, _ := newTestRoot(t, 400, 200, a)
	a.Focus()
	r.Frame()
	accSelect(t, r, len(src), len(src))
	if cr := a.CaretRect(); cr.Y < 0 || cr.Y+cr.H > 200 {
		t.Errorf("text area: caret at y=%.0f, out of view", cr.Y)
	}

	long := strings.Repeat("word ", 200)
	f := NewTextField("")
	f.SetText(long)
	r, _ = newTestRoot(t, 200, 80, f)
	f.Focus()
	f.Select(0, 0)
	r.Frame()
	accSelect(t, r, len(long), len(long))
	if cr := f.CaretRect(); cr.X < 0 || cr.X > 200 {
		t.Errorf("text field: caret at x=%.0f, out of view", cr.X)
	}
}

func TestAccessCaretMoveSetsGoalColumn(t *testing.T) {
	const src = "abcdefghijklmnop\nabcdefghijklmnop\nabcdefghijklmnop\nabcdefghijklmnop"
	down := func(r *Root) { press(r, window.KeyDown, 0); r.Frame() }
	for name, move := range map[string]func(*Root, *TextArea){
		"screen reader": func(r *Root, _ *TextArea) { accSelect(t, r, 2, 2) },
		"Select":        func(_ *Root, a *TextArea) { a.Select(2, 2) },
	} {
		a := NewTextArea()
		a.SetText(src)
		r, _ := newTestRoot(t, 400, 200, a)
		a.Focus()
		a.Select(12, 12)
		r.Frame()
		down(r) // remembers column 12
		move(r, a)
		down(r)
		if got, _ := a.Selection(); got != 17+2 {
			t.Errorf("TextArea, %s: Down went to column %d, want 2", name, got-17)
		}
	}
	c, r, _ := newTestCode(t, src)
	c.Select(12, 12)
	down(r)
	accSelect(t, r, 2, 2)
	down(r)
	if got, _ := c.Selection(); got != 17+2 {
		t.Errorf("CodeEditor: Down went to column %d, want 2", got-17)
	}
}

func TestAccessSelectionCallsOnSelect(t *testing.T) {
	a := NewTextArea()
	a.SetText("one\ntwo\nthree")
	r, _ := newTestRoot(t, 400, 200, a)
	a.Focus()
	var got [][2]int
	a.OnSelect = func(s, e int) { got = append(got, [2]int{s, e}) }
	r.Frame()
	accSelect(t, r, 4, 7)
	if len(got) == 0 || got[len(got)-1] != [2]int{4, 7} {
		t.Errorf("OnSelect calls %v, want the last to be [4 7]", got)
	}

	e := NewRichEditor(nil)
	e.SetMarkdown("plain **bold** plain")
	r, _ = newTestRoot(t, 400, 200, e)
	e.Focus()
	r.Frame()
	accSelect(t, r, 6, 10)
	for _, act := range e.FormatActions() {
		if act.ID() == "format.bold" && !act.Checked() {
			t.Errorf("bold text is selected, the Bold toggle reads not pressed")
		}
	}
}

// A TextArea describes the lines in view, not the whole text at every
// repaint; a link out of view still has its place.
func TestAccessTextLinesInView(t *testing.T) {
	a := NewTextArea()
	a.SetText(strings.Repeat("the quick brown fox\n", 2000))
	r, _ := newTestRoot(t, 600, 400, a)
	a.Focus()
	a.Select(20*1000, 20*1000)
	r.Frame()
	n := accTextNode(t, r)
	l := n.Text.Lines
	if len(l) < 5 || len(l) > 40 {
		t.Fatalf("%d lines described for a 400 high view", len(l))
	}
	view := a.WindowRect()
	for _, ln := range l {
		if ln.Bounds.Y+ln.Bounds.H < view.Y || ln.Bounds.Y > view.Y+view.H {
			t.Fatalf("line at %v is out of view %v", ln.Bounds, view)
		}
	}
	if !slices.ContainsFunc(l, func(ln a11y.TextLine) bool { return ln.Start == 20*1000 }) {
		t.Errorf("the caret's line is not described: %d to %d", l[0].Start, l[len(l)-1].End)
	}

	e := NewRichEditor(nil)
	e.SetMarkdown("[top](http://a.example)\n\n" + strings.Repeat("text\n\n", 200) + "[bottom](http://b.example)\n")
	r, _ = newTestRoot(t, 600, 400, e)
	e.Focus()
	r.Frame()
	var links []gfx.Rect
	for _, n := range r.AccessTree("x").Nodes {
		if n.Role == a11y.RoleLink {
			links = append(links, n.Bounds)
		}
	}
	slices.SortFunc(links, func(a, b gfx.Rect) int { return int(a.Y - b.Y) })
	if len(links) != 2 || links[0].Empty() || links[1].Empty() || links[1].Y < 400 {
		t.Errorf("links in and out of view at %v", links)
	}
}

// A tool that writes the whole value to change a word of it must not
// flatten the document.
func TestAccessRichSetTextKeepsFormat(t *testing.T) {
	e := NewRichEditor(nil)
	e.SetMarkdown("# Title\n\nsome **bold** and [link](http://x.y) ![cat](cat.png) here\n\n- one\n- two\n")
	r, _ := newTestRoot(t, 500, 400, e)
	e.Focus()
	r.Frame()
	calls := 0
	e.OnChange = func() { calls++ }
	md, val := e.Markdown(), e.Text()

	accAsk(t, r, a11y.Request{Kind: a11y.SetText, Str: val})
	if e.Markdown() != md || calls != 0 || e.CanUndo() {
		t.Fatalf("setting the same value: %q, %d changes", e.Markdown(), calls)
	}

	for _, c := range []struct {
		name, want string
		edit       func(string) string
	}{
		{"a word added", "# Title\n\nsome **bold** and [link](http://x.y) ![cat](cat.png) here\n\n- one\n- two more\n",
			func(s string) string { return s + " more" }},
		{"words changed in two paragraphs", "# Heading\n\nsome **brave** and [link](http://x.y) ![cat](cat.png) there\n\n- one\n- Two\n",
			func(s string) string {
				return strings.NewReplacer("Title", "Heading", "bold", "brave", "here", "there", "two", "Two").Replace(s)
			}},
		{"a list item added", "# Title\n\nsome **bold** and [link](http://x.y) ![cat](cat.png) here\n\n- one\n- two\n- three\n",
			func(s string) string { return s + "\nthree" }},
		{"a line removed", "# Title\n\nsome **bold** and [link](http://x.y) ![cat](cat.png) here\n\n- two\n",
			func(s string) string { return strings.Replace(s, "one\n", "", 1) }},
		{"text on both sides of the picture", "# Title\n\nsome **bold** and [link](http://x.y) x ![cat](cat.png) y\n\n- one\n- two\n",
			func(s string) string { return strings.Replace(s, " \uFFFC here", " x \uFFFC y", 1) }},
		{"CR LF and a stray picture character", "# Title\n\nsome **bold** and [link](http://x.y) ![cat](cat.png) here\n\n- one\n- two\n- three\n",
			func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") + "\r\nthr\uFFFCee" }},
	} {
		calls = 0
		accAsk(t, r, a11y.Request{Kind: a11y.SetText, Str: c.edit(val)})
		if got := e.Markdown(); got != c.want || calls != 1 {
			t.Errorf("%s: %d changes, got %q, want %q", c.name, calls, got, c.want)
		}
		e.Undo()
		if got := e.Markdown(); got != md {
			t.Fatalf("%s: undo gave %q", c.name, got)
		}
		e.Redo()
		if got := e.Markdown(); got != c.want {
			t.Errorf("%s: redo gave %q", c.name, got)
		}
		e.Undo()
	}
}

func TestAccessRichTextIsCleaned(t *testing.T) {
	e := NewRichEditor(nil)
	e.SetMarkdown("ab")
	r, _ := newTestRoot(t, 500, 400, e)
	e.Focus()
	r.Frame()
	accAsk(t, r, a11y.Request{Kind: a11y.InsertText, Start: 1, Str: "x\uFFFC\r\ny"})
	if got := e.Text(); got != "ax\nyb" {
		t.Errorf("InsertText: %q", got)
	}
	e.SetMaxLength(6)
	accAsk(t, r, a11y.Request{Kind: a11y.SetText, Str: "ax\nyb and much more"})
	if got := e.Text(); got != "ax\nyb " {
		t.Errorf("SetText past the max length: %q", got)
	}
}

// A whole value that joins a paragraph with a picture to a code block,
// which holds none, or one with a line break to a heading of one line, is
// changed to fit as typing is, the model with it.
func TestAccessRichSetTextJoins(t *testing.T) {
	for _, c := range []struct{ md, cut, want string }{
		{"```\ncc\n```\n\ntext ![alt](a.png) and [link](http://x)\n", "\ntext", "cc alt and link"},
		{"### head\n\none\\\ntwo **bold**\n", "\none", "head two bold"},
	} {
		e := NewRichEditor(nil)
		e.SetMarkdown(c.md)
		r, _ := newTestRoot(t, 300, 200, e)
		old, md := e.Text(), e.Markdown()
		accAsk(t, r, a11y.Request{Kind: a11y.SetText, Str: strings.Replace(old, c.cut, "", 1)})
		if err := r.Frame(); err != nil { // lays the runs out over the text
			t.Fatal(err)
		}
		if got := e.Text(); got != c.want {
			t.Errorf("%q: got %q, want %q", c.md, got, c.want)
		}
		e.Undo()
		if e.Text() != old || e.Markdown() != md {
			t.Errorf("%q: Undo gave %q", c.md, e.Markdown())
		}
	}
}
