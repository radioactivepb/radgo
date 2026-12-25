package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// richSaved checks that what the editor shows is what it saves: the
// Markdown opens with the same text, and no picture without its
// character or character without its picture.
func richSaved(t *testing.T, name string, e *RichEditor) {
	t.Helper()
	richCheck(t, e)
	f, _ := richEditorRoot(t, e.Markdown())
	if f.Text() != e.Text() {
		t.Errorf("%s: shows %q, saved as %q, opens as %q", name, e.Text(), e.Markdown(), f.Text())
	}
}

// A picture that would get into a code block, which holds none, becomes
// its alternative text in the same undo step.
func TestRichEditorPictureIntoCode(t *testing.T) {
	const src = "```\ncode\n```\n\n![cat](photo.png) **caption**\n"
	start := func(e *RichEditor) int { return strings.Index(e.Text(), "\n") + 1 }
	for _, c := range []struct {
		name, src, want string
		do              func(e *RichEditor, r *Root)
	}{
		{"Backspace", src, "```\ncodecat caption\n```\n", func(e *RichEditor, r *Root) {
			e.Select(start(e), start(e))
			press(r, window.KeyBackspace, 0)
		}},
		{"Delete", src, "```\ncodecat caption\n```\n", func(e *RichEditor, r *Root) {
			e.Select(start(e)-1, start(e)-1)
			press(r, window.KeyDelete, 0)
		}},
		{"typing over", src, "```\ncodXcat caption\n```\n", func(e *RichEditor, r *Root) {
			e.Select(3, start(e))
			typeText(r, "X")
			if a, b := e.Selection(); a != 4 || b != 4 {
				t.Errorf("caret at %d, %d after the typed text", a, b)
			}
		}},
		{"Replace", src, "```\ncodecat caption\n```\n", func(e *RichEditor, r *Root) {
			e.Replace(start(e)-1, start(e), "")
		}},
		{"no alternative text", "```\ncode\n```\n\n![](p.png) x\n", "```\ncode x\n```\n", func(e *RichEditor, r *Root) {
			e.Select(start(e), start(e))
			press(r, window.KeyBackspace, 0)
		}},
		{"code format", "![chart](photo.png) caption\n", "```\nchart caption\n```\n", func(e *RichEditor, r *Root) {
			e.SetParagraphFormat(ParagraphFormat{Kind: BlockCode})
		}},
		{"code action over two", "a ![one](1.png)\n\nb ![two](2.png)\n", "```\na one\nb two\n```\n", func(e *RichEditor, r *Root) {
			e.SelectAll()
			for _, a := range e.FormatActions() {
				if a.ID() == "format.codeBlock" {
					a.Run()
				}
			}
		}},
	} {
		e, r := richEditorRoot(t, c.src)
		text, md := e.Text(), e.Markdown()
		c.do(e, r)
		if got := e.Markdown(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		richSaved(t, c.name, e)
		after := e.Markdown()
		e.Undo()
		if e.Text() != text || e.Markdown() != md {
			t.Errorf("%s: one Undo gives %q", c.name, e.Markdown())
		}
		richCheck(t, e)
		e.Redo()
		if got := e.Markdown(); got != after {
			t.Errorf("%s: Redo gives %q", c.name, got)
		}
		richCheck(t, e)
	}
}

// Indenting code lines moves what they hold with the text.
func TestRichEditorCodeTabKeepsRuns(t *testing.T) {
	e, r := richEditorRoot(t, "| a |\n| --- |\n| 1 |\n\n![c](photo.png)\n")
	i := strings.LastIndex(e.Text(), "\n")
	e.Select(i+1, i+1)
	press(r, window.KeyBackspace, 0) // joins the picture onto the table's source
	e.Select(0, len(e.Text()))
	press(r, window.KeyTab, 0)
	richCheck(t, e)
	if !strings.Contains(e.Markdown(), "photo.png") {
		t.Errorf("Tab lost the picture: %q", e.Markdown())
	}
}

// A heading below level 2 is one line, as Markdown writes it.
func TestRichEditorOneLineHeading(t *testing.T) {
	for _, c := range []struct {
		name, src, want string
		do              func(e *RichEditor, r *Root)
	}{
		{"Shift+Enter", "### one\n", "### one\n\ntwo\n", func(e *RichEditor, r *Root) {
			e.Select(3, 3)
			press(r, window.KeyEnter, window.ModShift)
			typeText(r, "two")
		}},
		{"heading format", "one\\\ntwo\n", "### one two\n", func(e *RichEditor, r *Root) {
			e.SetParagraphFormat(ParagraphFormat{Kind: BlockHeading, Level: 3})
		}},
		{"join", "### head\n\none\\\ntwo\n", "### headone two\n", func(e *RichEditor, r *Root) {
			e.Select(4, 5)
			press(r, window.KeyDelete, 0)
		}},
		{"paste", "### head\n", "### head**one** two\n", func(e *RichEditor, r *Root) {
			e.Select(4, 4)
			r.SetClipboardData(map[string][]byte{mimeMarkdown: []byte("**one**\\\ntwo")})
			e.Paste()
		}},
		{"insert", "### head\n", "### heada b\n", func(e *RichEditor, r *Root) {
			e.Select(4, 4)
			e.InsertText("a\u2028b")
		}},
		{"blocks", "", "### a b\n", func(e *RichEditor, r *Root) {
			e.SetBlocks([]Block{{Kind: BlockHeading, Level: 3, Spans: []Span{{Text: "a\nb"}}}})
		}},
		{"autoformat leaves two lines", "one\\\ntwo\n", "\\### one\\\ntwo\n", func(e *RichEditor, r *Root) {
			e.Select(0, 0)
			typeText(r, "###")
			typeText(r, " ")
		}},
		{"level 2 keeps its break", "## one\n", "one\\\ntwo\n---\n", func(e *RichEditor, r *Root) {
			e.Select(3, 3)
			press(r, window.KeyEnter, window.ModShift)
			typeText(r, "two")
		}},
	} {
		e, r := richEditorRoot(t, c.src)
		c.do(e, r)
		if got := e.Markdown(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		richSaved(t, c.name, e)
	}
}

// The primary selection, which other programs paste with the middle
// button, holds what a copy does.
func TestRichEditorPrimarySelection(t *testing.T) {
	e, r := richEditorRoot(t, "one\\\ntwo ![cat](cat.png) end\n")
	e.SelectAll()
	if got := r.PrimarySelection(); got != "one\ntwo cat end" {
		t.Errorf("primary selection %q", got)
	}
}

// Indent goes at most one below the item before, the depth Markdown can
// save.
func TestRichEditorIndentFirstItem(t *testing.T) {
	for _, c := range []struct {
		src  string
		all  bool
		at   int
		want string
	}{
		{"- one\n- two\n", false, 0, "- one\n- two\n"},
		{"text\n\n- one\n", false, 5, "text\n\n- one\n"},
		{"- one\n- two\n", false, 4, "- one\n  - two\n"},
		{"- one\n  - two\n", false, 4, "- one\n  - two\n"},
		{"- one\n- two\n- three\n", true, 0, "- one\n  - two\n  - three\n"},
	} {
		e, r := richEditorRoot(t, c.src)
		if c.all {
			e.SelectAll()
		} else {
			e.Select(c.at, c.at)
		}
		press(r, window.KeyTab, 0)
		if got := e.Markdown(); got != c.want {
			t.Errorf("%q: %q, want %q", c.src, got, c.want)
		}
		richSaved(t, c.src, e)
		f, _ := richEditorRoot(t, c.want)
		for i := range f.doc.paras {
			if shown, saved := e.doc.paras[i].Indent, f.doc.paras[i].Indent; shown != saved {
				t.Errorf("%q: item %d shows at depth %d, saved at %d", c.src, i, shown, saved)
			}
		}
		if c.want == c.src && len(e.area.ed.undo) > 0 {
			t.Errorf("%q: an undo step for nothing", c.src)
		}
	}
}

// The rest of a paragraph that joins a heading or code keeps its formats
// and links where that can hold them, and the caret stays where the edit
// was, whatever makes the edit.
func TestRichEditorJoinKeepsFormats(t *testing.T) {
	const heading = "### one\n\na **bold** [l](u)\\\nx *it*\n"
	const code = "```\none\n```\n\na **b** ![cat](c.png) x\n"
	joined := func(e *RichEditor) string { return strings.Replace(e.Text(), "\n", "", 1) }
	for _, c := range []struct {
		name, src, want string
		do              func(e *RichEditor, r *Root)
		caret           int
	}{
		{"Delete", heading, "### onea **bold** [l](u) x *it*\n", func(e *RichEditor, r *Root) {
			e.Select(3, 3)
			press(r, window.KeyDelete, 0)
		}, 3},
		{"Enter", heading, "### on\n\n### **bold** [l](u) x *it*\n", func(e *RichEditor, r *Root) {
			e.Select(2, 6)
			press(r, window.KeyEnter, 0)
		}, 3},
		{"input method", heading, "### onp é **bold** [l](u) x *it*\n", func(e *RichEditor, r *Root) {
			e.Select(2, 5)
			r.Handle(window.IMEEvent{Commit: "p\u2028é", CursorBegin: -1, CursorEnd: -1})
		}, 6},
		{"screen reader", heading, "### onea **bold** [l](u) x *it*\n", func(e *RichEditor, r *Root) {
			e.accSetText(joined(e))
		}, 3},
		{"screen reader, code", code, "```\nonea b cat x\n```\n", func(e *RichEditor, r *Root) {
			e.accSetText(joined(e))
		}, 3},
	} {
		e, r := richEditorRoot(t, c.src)
		c.do(e, r)
		if got := e.Markdown(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if a, b := e.Selection(); a != c.caret || b != a {
			t.Errorf("%s: selection %d..%d, want the caret at %d", c.name, a, b, c.caret)
		}
		richSaved(t, c.name, e)
		e.Undo()
		if got := e.Markdown(); got != c.src {
			t.Errorf("%s, undone: %q", c.name, got)
		}
	}
}

// A paste over the end of one paragraph and the start of another fits what
// it joins, and leaves the breaks of a paragraph that stays one alone.
func TestRichEditorPasteFits(t *testing.T) {
	for _, c := range []struct {
		name, src string
		a, b      int
		md, want  string
	}{
		{"picture before code", "ab\n\n```\ncode\n```\n", 1, 5, "x\n\ny ![cat](c.png)\n", "ax\n\n```\ny catde\n```\n"},
		{"breaks in an empty heading", "### \n\nz\n", 0, 0, "x\\\ny\n", "### x y\n\nz\n"},
		{"breaks after the paste", "### ab\n\ncd\\\ne\n", 1, 4, "x\n\ny\n", "### ax\n\nyd\\\ne\n"},
	} {
		e, _ := richEditorRoot(t, c.src)
		e.Select(c.a, c.b)
		e.pasteMarkdown(c.md)
		if got := e.Markdown(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		richSaved(t, c.name, e)
	}
}
