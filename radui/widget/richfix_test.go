package widget

import (
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Tab on selected code lines goes in whole or, over the max length, not
// at all.
func TestRichEditorTabMaxLength(t *testing.T) {
	for _, room := range []int{0, 1, 2} {
		e, r := richEditorRoot(t, "```\nab\ncd\n```\n")
		e.SetMaxLength(len(e.Text()) + room)
		e.SelectAll()
		press(r, window.KeyTab, 0)
		want := "ab\ncd"
		if room == 2 {
			want = "\tab\n\tcd"
		}
		if e.Text() != want {
			t.Errorf("room %d: text %q, want %q", room, e.Text(), want)
		}
		if a, b := e.Selection(); a != 0 || b != len(want) {
			t.Errorf("room %d: selection %d,%d, want all of %d", room, a, b, len(want))
		}
		richCheck(t, e)
	}
}

// OnChange may replace the text while Tab indents code lines.
func TestRichEditorTabOnChange(t *testing.T) {
	e, r := richEditorRoot(t, "```\nab\ncd\n```\n")
	e.OnChange = func() { e.OnChange = nil; e.SetMarkdown("x") }
	e.SelectAll()
	press(r, window.KeyTab, 0)
	if a, b := e.Selection(); e.Text() != "x" || b > 1 {
		t.Errorf("text %q, selection %d,%d", e.Text(), a, b)
	}
}

// Formats Markdown's delimiters cannot express survive Markdown.
func TestRichMarkdownEmphasisEdges(t *testing.T) {
	for _, c := range []struct {
		text, sel string
		f         TextFormat
		md        string // "" for any
	}{
		{"hello world", "hello ", FormatBold, "**hello** world\n"},
		{"hello world", " world", FormatItalic, "hello *world*\n"},
		{"a b c", " b ", FormatStrikethrough, "a ~~b~~ c\n"},
		{"a   b", "   ", FormatBold, "a   b\n"},
		{"a b", "a b", FormatBold, "**a b**\n"},
		{"a\u2028b c", "a\u2028", FormatBold, "**a**\\\nb c\n"},
		{"foo(bar) baz", "(bar)", FormatBold, ""},
		{"foo(bar) baz", "(bar)", FormatItalic, ""},
		{"see x.y now", ".y", FormatStrikethrough, ""},
		{"snake_case_name", "_case_", FormatItalic, ""},
		{"foo(bar) baz", "(bar)", FormatBold | FormatItalic | FormatStrikethrough, ""},
	} {
		e, _ := richEditorRoot(t, "")
		e.InsertText(c.text)
		i := strings.Index(c.text, c.sel)
		e.Select(i, i+len(c.sel))
		for f := FormatBold; f < FormatCode; f <<= 1 {
			if c.f&f != 0 {
				e.ToggleFormat(f)
			}
		}
		md := e.Markdown()
		if c.md != "" && md != c.md {
			t.Errorf("%q with %q formatted: %q, want %q", c.text, c.sel, md, c.md)
		}
		f, r := richEditorRoot(t, md)
		if f.Text() != c.text {
			t.Errorf("%q read back as %q", md, f.Text())
			continue
		}
		if s := strings.TrimSpace(c.sel); s != "" {
			i := strings.Index(c.text, s)
			f.Select(i, i+len(s))
			if f.Format() != c.f {
				t.Errorf("%q: %q has format %v, want %v", md, s, f.Format(), c.f)
			}
		}
		if again := f.Markdown(); again != md {
			t.Errorf("%q written again as %q", md, again)
		}
		// Pasted from another app, it keeps the formats too.
		g, r := richEditorRoot(t, "")
		r.SetClipboardData(map[string][]byte{mimeMarkdown: []byte("p " + md)})
		g.Paste()
		if got := g.Markdown(); got != "p "+md {
			t.Errorf("%q pasted: %q", "p "+md, got)
		}
	}
}

func TestRichMarkdownTags(t *testing.T) {
	for _, c := range [][2]string{
		{"<strong>x</strong> <EM>y</EM> <del>z</del>", "**x** *y* ~~z~~\n"},
		{"<b>x</b> <i>y</i> <s>z</s>", "<b>x</b> <i>y</i> <s>z</s>\n"},
		{"<strong>a <em>b</em></strong>", "**a _b_**\n"},
		{"<strong>a <em>b</strong></em>", "<strong>a <em>b</strong></em>\n"},
		{"<strong>a", "<strong>a\n"},
		{"a</em> <em>c</em>", "a</em> *c*\n"},
		{`<em class="k">x</em>`, `<em class="k">x</em>` + "\n"},
		{"<kbd>x</kbd><em></em>", "<kbd>x</kbd>\n"},
	} {
		e, _ := richEditorRoot(t, c[0])
		if got := e.Markdown(); got != c[1] {
			t.Errorf("%q: %q, want %q", c[0], got, c[1])
		}
		richCheck(t, e)
	}
	// Pasted from outside, where raw HTML is dropped, <b> is bold.
	p, r := richEditorRoot(t, "")
	r.SetClipboardData(map[string][]byte{mimeMarkdown: []byte("<b>x</b> <kbd>y</kbd> <s>z</s>")})
	p.Paste()
	if got := p.Markdown(); got != "**x** y ~~z~~\n" {
		t.Errorf("pasted tags: %q", got)
	}
	// A deep nest of tags does not nest the tree as deep.
	n := 20000
	e, _ := richEditorRoot(t, strings.Repeat("<em>", n)+"x"+strings.Repeat("</em>", n))
	if !strings.Contains(e.Text(), "x") {
		t.Error("the text is gone")
	}
}

// A paste cut at the max length holds no pictures without a model.
func TestRichEditorPastePictureMaxLength(t *testing.T) {
	e, r := richEditorRoot(t, "abc")
	e.SetMaxLength(5)
	e.Select(3, 3)
	r.SetClipboardData(map[string][]byte{mimeMarkdown: []byte("![pic](http://x.example/y.png) defgh")})
	e.Paste()
	richCheck(t, e)
	if e.Text() != "abcpi" {
		t.Errorf("text %q, want the picture's text, cut", e.Text())
	}
}

// A picture joined onto kept source is written as Markdown.
func TestRichEditorPictureInSource(t *testing.T) {
	e, r := richEditorRoot(t, "| a |\n| - |\n| b |\n\nx")
	i := len(e.Text())
	e.Select(i, i)
	e.InsertImage("al|t", InlineImage{Src: "http://e.example/p.png"})
	j := strings.LastIndex(e.Text(), "\n")
	e.Select(j+1, j+1)
	press(r, window.KeyBackspace, 0)
	press(r, window.KeyBackspace, 0)
	richCheck(t, e)
	want := "| a |\n| --- |\n| b x![al\\|t](http://e.example/p.png) |\n"
	if got := e.Markdown(); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// What an edit leaves of a tag is text, not HTML.
func TestRichEditorRawFragment(t *testing.T) {
	reload := func(e *RichEditor) *RichEditor {
		f, _ := richEditorRoot(t, e.Markdown())
		return f
	}
	e, r := richEditorRoot(t, "<kbd>x</kbd> y")
	e.Select(0, 4)
	press(r, window.KeyDelete, 0)
	richCheck(t, e)
	if f := reload(e); f.Text() != ">x</kbd> y" || f.ParagraphFormat().Quote {
		t.Errorf("%q read back as %q, %+v", e.Markdown(), f.Text(), f.ParagraphFormat())
	}
	// Two tags beside each other: only the one cut is text.
	e, r = richEditorRoot(t, "a<kbd></kbd>")
	e.Select(5, 6)
	press(r, window.KeyDelete, 0)
	if got := e.Markdown(); got != "a\\<kbd</kbd>\n" {
		t.Errorf("cut one of two tags: %q", got)
	}
	// A tag pasted over a tag is text.
	e, r = richEditorRoot(t, "a<kbd>b")
	e.Select(1, 6)
	r.SetClipboardData(map[string][]byte{"text/html": []byte("<p>&lt;img src=\"x\"&gt;</p>")})
	e.Paste()
	if got := e.Markdown(); got != "a\\<img src=\"x\">b\n" {
		t.Errorf("escaped tag pasted over a tag: %q", got)
	}
	// An edit of a footnote reference's label keeps it one; a renamed
	// tag is text.
	e, r = richEditorRoot(t, "<kbd>q</kbd> [^1]\n\n[^1]: a\n\n[^2]: b\n")
	i := strings.Index(e.Text(), "1]")
	e.Select(i+1, i+1)
	press(r, window.KeyBackspace, 0)
	richCheck(t, e)
	if got := e.Markdown(); !strings.Contains(got, "\\[^\\]") {
		t.Errorf("reference without a label: %q", got)
	}
	typeText(r, "2")
	e.Select(1, 4)
	typeText(r, "u")
	richCheck(t, e)
	if got := e.Markdown(); got != "\\<u>q</kbd> [^2]\n\n[^1]: a\n\n[^2]: b\n" {
		t.Errorf("edited inside a tag and a reference: %q", got)
	}
	// Copying part of a tag copies text.
	e, r = richEditorRoot(t, "<kbd>x</kbd>")
	e.Select(4, 6)
	e.Copy()
	f, _ := richEditorRoot(t, r.clip(t))
	if f.Text() != ">x" || f.ParagraphFormat().Quote {
		t.Errorf("copied part read back as %q, %+v", f.Text(), f.ParagraphFormat())
	}
	// A link over part of a tag leaves the tag alone.
	e, _ = richEditorRoot(t, "<kbd>q</kbd>")
	e.Select(2, 6)
	e.SetLink("u")
	richCheck(t, e)
	if got := e.Markdown(); got != "<kbd>[q](u)</kbd>\n" {
		t.Errorf("link over part of a tag: %q", got)
	}
	e, _ = richEditorRoot(t, "hello <kbd>x</kbd>")
	e.Select(0, 9)
	e.ToggleFormat(FormatBold)
	richCheck(t, e)
	if got := e.Markdown(); got != "**hello** <kbd>x</kbd>\n" {
		t.Errorf("bold up to part of a tag: %q", got)
	}
}

func (r *Root) clip(t *testing.T) string {
	t.Helper()
	b, ok := r.ClipboardData(mimeMarkdown)
	if !ok {
		t.Fatal("no Markdown on the clipboard")
	}
	return string(b)
}

func TestInsertTextRefusedOdd(t *testing.T) {
	e, _ := richEditorRoot(t, "abc")
	e.SelectAll()
	if InsertText(e, "\uFFFC") || e.Text() != "abc" {
		t.Errorf("U+FFFC over a selection: text %q, want it refused", e.Text())
	}
	f, a, c := NewTextField(""), NewTextArea(), NewCodeEditor()
	box := Column(f, a, c, e)
	newTestRoot(t, 200, 400, box)
	for _, on := range []bool{true, false} {
		if on {
			box.SetDisabled(true)
		} else {
			box.SetDisabled(false)
		}
		for _, w := range []Widget{f, a, c, e} {
			if InsertText(w, "z") == on {
				t.Errorf("%T disabled %v: InsertText reports %v", w, on, !on)
			}
		}
	}
	if f.Text() != "z" || a.Text() != "z" {
		t.Errorf("texts %q, %q, want one insert each", f.Text(), a.Text())
	}
}

// An edit that turns a footnote definition into a link reference
// definition nothing refers to keeps the text the user sees.
func TestRichEditorNoteToLinkDefinition(t *testing.T) {
	e, _ := richEditorRoot(t, "x[^note]\n\n[^note]: b\n")
	i := strings.Index(e.Text(), "[^note]: b") + 1
	e.Select(i, i+1)
	e.InsertText("")
	if !strings.Contains(e.Text(), "[note]: b") {
		t.Fatalf("text %q", e.Text())
	}
	md := e.Markdown()
	if md != "x[^note]\n\n\\[note\\]: b\n" {
		t.Errorf("Markdown %q lost the line", md)
	}
	if h := e.HTML(); !strings.Contains(h, "[note]: b") {
		t.Errorf("HTML %q lost the line", h)
	}
	f, _ := richEditorRoot(t, md)
	if !strings.Contains(f.Text(), "[note]: b") {
		t.Errorf("read back as %q", f.Text())
	}
	richCheck(t, e)
}

// A definition nothing refers to stays as text wherever an edit of kept
// source makes one, not only alone on its line.
func TestRichEditorEditedDefinitions(t *testing.T) {
	for _, c := range []struct{ src, old, new, want string }{
		// Text in the same paragraph.
		{"a\n\n[^n]: https://x.org\n    more\n", "[^n", "[n", "a\n\n\\[n\\]: <https://x.org>\nmore\n"},
		{"a\n\n[^n]: b\n    'c'\n    d\n", "[^n", "[n", "a\n\n\\[n\\]: b\n'c'\nd\n"},
		// In a quote, in a footnote, and over two lines.
		{"> > a b\n", "a b", "[a]: b", "> > \\[a\\]: b\n"},
		{"a\n\n[^n]: b\n", "]: b", "]: [c]: d", "a\n\n[^n]: \\[c\\]: d\n"},
		{"> > a\n> > b]: c\n", "a", "[a", "> > \\[a\n> > b\\]: c\n"},
		// Two with one label, and one that is used.
		{"a\n\n[^n]: b\n    [n]: c\n", "[^n", "[n", "a\n\n\\[n\\]: b\n\\[n\\]: c\n"},
		{"a\n\n[^n]: b\n    [n] c\n", "[^n", "[n", "a\n\n[n](b) c\n"},
		// A footnote label no reference can have.
		{"a\n\n[^n]: b\n", "[^n", "[^x\\]n", "a\n\n\\[^x\\]n\\]: b\n"},
		// The document's definition above text, for a link in a table.
		{"[x]: /u\ntext\n\n| [a][x] |\n| --- |\n", "| [a", "| [ab", "text\n\n| [ab](/u) |\n| --- |\n"},
		// One that is used does not keep the unused ones (#150).
		{"a [m]\n\n[^n]: b\n\n[m]: /u\n", "[^n", "[n", "a [m](/u)\n\n\\[n\\]: b\n"},
		{"> > x\n", "x", "see [m]\n> > \n> > [m]: /u\n> > [n]: b", "> > see [m](/u)\n> >\n> > \\[n\\]: b\n"},
		// A label in a code span or a title is no use of it.
		{"a `[n]`\n\n[^n]: b\n", "[^n", "[n", "a `[n]`\n\n\\[n\\]: b\n"},
		{"a\n\n[^n]: b '[n]'\n", "[^n", "[n", "a\n\n\\[n\\]: b '\\[n\\]'\n"},
	} {
		e, _ := richEditorRoot(t, c.src)
		i := strings.Index(e.Text(), c.old)
		if i < 0 {
			t.Fatalf("%q not in %q", c.old, e.Text())
		}
		e.Select(i, i+len(c.old))
		e.InsertText(c.new)
		if got := e.Markdown(); got != c.want {
			t.Errorf("%q: %q, want %q", e.Text(), got, c.want)
		}
		richCheck(t, e)
		f, _ := richEditorRoot(t, e.Markdown())
		// A line break in a paragraph is read back as a space.
		words := func(s string) string { return strings.Join(strings.Fields(s), " ") }
		if got := f.Markdown(); words(got) != words(c.want) {
			t.Errorf("%q read back and written as %q", c.want, got)
		}
	}
}

// A definition that is used stays one, however its label is written.
func TestRichEditorEditedDefinitionsInUse(t *testing.T) {
	plain := markdown.GFM
	plain.Footnotes = false
	for _, c := range []struct {
		opt  *markdown.Options
		new  string
		want string
	}{
		{nil, "a [t][foo  bar]\n> > \n> > [foo bar]: /u", "[t](/u)"},
		{nil, "a [t][foo\n> > bar]\n> > \n> > [Foo bar]: /u", "[t](/u)"},
		{nil, "a [t][STRASSE]\n> > \n> > [straße]: /u", "[t](/u)"},
		{nil, "a [t][ΑΣ]\n> > \n> > [ας]: /u", "[t](/u)"},
		// Escaping [n] would make [m]'s definition its text.
		{nil, "a [m]\n> > \n> > [n]: b\n> > [m]: c", "[m](c)"},
		// The same, with another definition of [m] to take over.
		{nil, "[a]: /1\n> > [m]: /right\n> > see [m]\n> > \n> > [m]: /wrong", "see [m](/right)"},
		{&plain, "a [t][^n]\n> > \n> > [^n]: /u", "[t](/u)"},
	} {
		e := NewRichEditor(&RichEditorOptions{Markdown: c.opt})
		newTestRoot(t, 400, 400, e)
		if err := e.SetMarkdown("> > a b\n"); err != nil {
			t.Fatal(err)
		}
		i := strings.Index(e.Text(), "a b")
		e.Select(i, i+3)
		e.InsertText(c.new)
		if got := e.Markdown(); !strings.Contains(got, c.want) {
			t.Errorf("%q written as %q, without %q", e.Text(), got, c.want)
		}
	}
}

// Footnote definitions stay when they are edited, when nothing refers to
// them, and through a copy and paste.
func TestRichEditorFootnotes(t *testing.T) {
	edit := func(e *RichEditor, at, with string) {
		t.Helper()
		i := strings.Index(e.Text(), at)
		if i < 0 {
			t.Fatalf("no %q in %q", at, e.Text())
		}
		e.Select(i, i+len(at))
		e.InsertText(with)
	}
	e, _ := richEditorRoot(t, "| a[^1] |\n| --- |\n\n[^1]: note\n\n    more\n\n[^2]: nobody\n\nend[^3] [^4]\n\n[^3]: three\n")
	edit(e, "note", "changed")
	edit(e, "nobody", "still here")
	edit(e, "a[", "b[")
	want := "| b[^1] |\n| --- |\n\nend[^3] \\[^4\\]\n\n[^1]: changed\n\n    more\n\n[^3]: three\n\n[^2]: still here\n"
	if got := e.Markdown(); got != want {
		t.Errorf("edited:\n%q, want\n%q", got, want)
	}
	// Again: nothing is lost on the way in either.
	f, r := richEditorRoot(t, want)
	edit(f, "end", "End")
	if got := f.Markdown(); got != strings.Replace(want, "end", "End", 1) {
		t.Errorf("read back:\n%q", got)
	}
	r.SetClipboardData(map[string][]byte{mimeMarkdown: []byte("[^9]: pasted\n")})
	i := strings.Index(f.Text(), "End")
	f.Select(i, i)
	f.Paste()
	if got := f.Markdown(); !strings.Contains(got, "\n[^9]: pasted\n") {
		t.Errorf("pasted definition: %q", got)
	}
	richCheck(t, f)
	// Labels compare without case, and an indented block stays.
	c, _ := richEditorRoot(t, "| a[^Note] |\n| --- |\n\n[^note]: n\n")
	edit(c, "a[", "b[")
	if got := c.Markdown(); got != "| b[^Note] |\n| --- |\n\n[^note]: n\n" {
		t.Errorf("label case: %q", got)
	}
	if got := c.HTML(); !strings.Contains(got, `href="#fn-note" id="fnref-note"`) {
		t.Errorf("label case in HTML: %q", got)
	}
	c.Select(0, 0)
	c.InsertText("    ")
	if got := c.Markdown(); !strings.Contains(got, "| b[^Note] |") {
		t.Errorf("indented: %q", got)
	}
	// HTML numbers them by first reference, with links that lead there,
	// and leaves out those nothing refers to.
	const src = "| t[^b] | [^a] |\n| --- | --- |\n\nx[^b]\n\n[^a]: A\n\n[^b]: B\n"
	c, _ = richEditorRoot(t, src+"\n[^c]: C\n")
	var html strings.Builder
	o := markdown.GFM
	o.SafeHTML = true
	markdown.RenderHTML(&html, markdown.Parse([]byte(src), &o), &o)
	if got := c.HTML(); got != html.String() {
		t.Errorf("HTML:\n%s, want\n%s", got, html.String())
	}
	// Blocks go back into an editor with the reference as text.
	c, _ = richEditorRoot(t, "x[^1] y\n\n[^1]: one\n")
	d, _ := richEditorRoot(t, "")
	d.SetBlocks(c.Blocks())
	if !strings.HasPrefix(d.Text(), "x[^1] y\n") {
		t.Errorf("Blocks to SetBlocks: %q", d.Text())
	}
	// A copied definition is on the clipboard as HTML too.
	c, r = richEditorRoot(t, "x[^1]\n\n[^1]: note\n\npara\n")
	k := strings.Index(c.Text(), "[^1]: note")
	c.Select(k, k+len("[^1]: note"))
	c.Copy()
	if b, _ := r.ClipboardData("text/html"); !strings.Contains(string(b), "note") {
		t.Errorf("definition copied as HTML %q", b)
	}
	// A definition in a code block defines nothing.
	c, _ = richEditorRoot(t, "| a[^1] |\n| --- |\n\n```\n[^1]: c\n```\n")
	edit(c, "a[", "b[")
	if got := c.HTML(); !strings.Contains(got, "b[^1]") || strings.Contains(got, "<sup") {
		t.Errorf("reference without a definition: %q", got)
	}
	// Without the syntax they are plain text.
	o = markdown.CommonMark
	g := NewRichEditor(&RichEditorOptions{Markdown: &o})
	g.SetMarkdown("a\n\n[^1]: x y\n")
	if g.Text() != "a\n[^1]: x y" {
		t.Errorf("CommonMark text %q", g.Text())
	}
}

// The undo history of a big document keeps fewer steps.
func TestUndoMemory(t *testing.T) {
	e, _ := richEditorRoot(t, strings.Repeat("**x** y\n\n", 20000))
	for i := 0; i < 40; i++ {
		e.Select(0, 0)
		e.InsertText("a")
	}
	n, bytes := len(e.area.ed.undo), 0
	for _, u := range e.area.ed.undo {
		bytes += e.doc.stateSize(u.sBefore) + e.doc.stateSize(u.sAfter)
	}
	if n == 0 || n == 40 || bytes > maxUndoBytes {
		t.Errorf("%d steps of 40 kept, %d bytes", n, bytes)
	}
	before := e.Text()
	for e.CanUndo() {
		e.Undo()
	}
	if len(before)-len(e.Text()) != n {
		t.Errorf("%d steps undid %d bytes", n, len(before)-len(e.Text()))
	}
	richCheck(t, e)
	// Steps over the limit alone: the last one stays.
	a := NewTextArea()
	newTestRoot(t, 200, 200, a)
	big := strings.Repeat("0123456789abcde\n", maxUndoBytes/16+1)
	a.ed.undo = []edit{{ins: "x"}}
	a.ed.pushUndo(edit{ins: big})
	if len(a.ed.undo) != 1 || a.ed.undo[0].ins != big {
		t.Errorf("%d steps after one over the limit", len(a.ed.undo))
	}
	a.ed.undo = nil
	for i := 0; i < maxUndo+5; i++ {
		a.ed.pushUndo(edit{pos: i})
	}
	if u := a.ed.undo; len(u) != maxUndo || u[0].pos != 5 || u[len(u)-1].pos != maxUndo+4 {
		t.Errorf("%d steps, first %d", len(u), u[0].pos)
	}
}

// Random edits keep the model's invariants, a selection inside the text
// and the text itself through Markdown.
func TestRichEditorRandomEdits(t *testing.T) {
	const doc = "# A\n\n- b **c**\n- d\n\n> e\n\n```\nf\ng\n```\n\n| t |\n| - |\n\n1. x\n   y\n\n   z\n2. [l](u) <kbd>q</kbd>\n"
	keys := []window.Key{window.KeyEnter, window.KeyBackspace, window.KeyDelete, window.KeyTab}
	clips := []string{"**x** y", "# h\n\n- a\n- b\n", "> q\n\n```\nc\n```\n", "![a](http://e.example/p.png) t", "| a |\n|---|\n| b |\n", "p1\n\np2", "1. o\n   - n\n"}
	for seed := int64(1); seed <= 4; seed++ {
		t.Run(strconv.Itoa(int(seed)), func(t *testing.T) {
			e, r := richEditorRoot(t, doc)
			if seed%2 == 0 {
				e.SetMaxLength(60)
			}
			rng := rand.New(rand.NewSource(seed))
			for i := 0; i < 300; i++ {
				l := len(e.Text())
				a, b := rng.Intn(l+1), rng.Intn(l+1)
				if rng.Intn(3) == 0 {
					b = a
				}
				e.Select(e.area.ed.snap(a), e.area.ed.snap(b))
				op := rng.Intn(9)
				switch op {
				case 0:
					typeText(r, []string{"x", "y z", "é", "\u2028", "\t"}[rng.Intn(5)])
				case 1, 2:
					press(r, keys[rng.Intn(len(keys))], 0)
				case 3:
					e.ToggleFormat(TextFormat(1 << rng.Intn(4)))
				case 4:
					e.Undo()
				case 5:
					e.SetLink([]any{nil, "u"}[rng.Intn(2)])
				case 6:
					e.InsertImage("p", InlineImage{Src: "p"})
				case 7:
					r.SetClipboardData(map[string][]byte{mimeMarkdown: []byte(clips[rng.Intn(len(clips))])})
					e.Paste()
				case 8:
					e.area.Drop(mimeMarkdown, []byte(clips[rng.Intn(len(clips))]), gfx.Point{X: float64(rng.Intn(380)), Y: float64(rng.Intn(380))})
				}
				richCheck(t, e)
				if a, b := e.Selection(); a < 0 || b > len(e.Text()) {
					t.Fatalf("step %d op %d: selection %d,%d of %d", i, op, a, b, len(e.Text()))
				}
				if md := e.Markdown(); strings.Contains(md, "\uFFFC") {
					t.Fatalf("step %d op %d: U+FFFC in %q", i, op, md)
				}
			}
		})
	}
}

func TestRichListNumbers(t *testing.T) {
	numbers := func(e *RichEditor) (ns []int) {
		for k, f := range e.doc.paras {
			if f.Kind == BlockItem && f.Ordered {
				ns = append(ns, e.number(k))
			}
		}
		return ns
	}
	for _, src := range []string{
		"1. a\n\n7) x\n8) y\n",
		"1. a\n2. b\n\n7) x\n8) y\n",
		"1. a\n\n3) x\n",
		"3. a\n\n3) b\n",
		"3. a\n\n3) b\n\n3. c\n",
		"1. a\n   1. b\n\n   5) c\n2. d\n",
		"- z\n\n  4. a\n\n  9) b\n",
		"> 2. a\n>\n> 2) b\n",
		"1. a\n\n0) b\n",
		"1. [ ] a\n\n4) [x] b\n",
	} {
		e := NewRichEditor(nil)
		e.SetMarkdown(src)
		want := numbers(e)
		out := e.Markdown()
		f := NewRichEditor(nil)
		f.SetMarkdown(out)
		if got := numbers(f); !slices.Equal(got, want) || f.Markdown() != out {
			t.Errorf("%q: shows %v, wrote %q, which shows %v (%q)", src, want, out, got, f.Markdown())
		}
	}
}

// Redo of Tab over several code lines selects them again (#143).
func TestRichEditorRedoTabSelection(t *testing.T) {
	e, r := richEditorRoot(t, "```\nab\ncd\n```\n")
	e.SelectAll()
	press(r, window.KeyTab, 0)
	want := e.Text()
	a, b := e.Selection()
	if a == b {
		t.Fatalf("Tab left no selection (%q)", want)
	}
	e.Undo()
	e.Redo()
	if x, y := e.Selection(); e.Text() != want || x != a || y != b {
		t.Errorf("redo gives %q with %d,%d; want %q with %d,%d", e.Text(), x, y, want, a, b)
	}
}

// A second footnote definition of a label is not read, so an edit that
// makes one keeps it as text (#150).
func TestRichEditorSecondNoteDefinition(t *testing.T) {
	e, _ := richEditorRoot(t, "a[^n]\n\n[^n]: b\n[^m]: c\n")
	i := strings.Index(e.Text(), "[^m")
	e.Select(i, i+3)
	e.InsertText("[^n")
	for range 2 { // as written, and read and written again
		md := e.Markdown()
		if !strings.Contains(md, "[^n]: b") || !strings.Contains(md, "\\[^n\\]: c") {
			t.Fatalf("Markdown %q", md)
		}
		e, _ = richEditorRoot(t, md)
	}
}

// What is left of unused definitions among used and second ones (#150).
func TestRichEditorDefinitionsStacked(t *testing.T) {
	many := "see [d0]"
	for i := range 70 {
		many += "\n> > \n> > [d" + strconv.Itoa(i) + "]: /u" + strconv.Itoa(i)
	}
	for _, c := range []struct {
		src, new string
		want     []string
	}{
		{"> > x\n", "see [b]\n> > \n> > [a]: /1\n> > [b]: /2", []string{"see [b](/2)", "\\[a\\]: "}},
		{"> > x\n", "[^m]: b\n> > [^m]: c", []string{"[^m]: b", "\\[^m\\]: c"}},
		{"p[^n]\n\n> > x\n\n[^n]: b\n", "[^n]: c", []string{"[^n]: b", "\\[^n\\]: c"}},
		{"> > x\n", many, []string{"see [d0](/u0)", "\\[d1\\]: ", "\\[d69\\]: "}},
	} {
		e, _ := richEditorRoot(t, c.src)
		i := strings.Index(e.Text(), "x")
		e.Select(i, i+1)
		e.InsertText(c.new)
		md := e.Markdown()
		for _, w := range c.want {
			if !strings.Contains(md, w) {
				t.Errorf("Markdown %q lacks %q", md, w)
			}
		}
		if f, _ := richEditorRoot(t, md); f.Markdown() != md {
			t.Errorf("%q read back and written as %q", md, f.Markdown())
		}
	}
}

// The footnote definition that is read stays the one that is when it is
// edited, wherever unchanged source has a second one (#150).
func TestRichEditorEditedNoteWithSecond(t *testing.T) {
	for _, c := range []struct{ src, old, new, want string }{
		{"a[^n]\n\n[^n]: one\n\n[^m]: see\n\n    [^n]: two\n", "one", "uno", "uno"},
		// The second one is written first.
		{"b[^m] a[^n]\n\n[^n]: one\n\n[^m]: see\n\n    [^n]: two\n", "one", "uno", "uno"},
		// The nested one is read, and the edited one is another's.
		{"b[^m] a[^n]\n\n[^m]: see\n\n    [^n]: two\n\n[^k]: one\n", "[^k", "[^n", "two"},
	} {
		e, _ := richEditorRoot(t, c.src)
		i := strings.Index(e.Text(), c.old)
		e.Select(i, i+len(c.old))
		e.InsertText(c.new)
		md := e.Markdown()
		read := ""
		tree := markdown.Parse([]byte(md), nil)
		for b := tree.FirstChild; b != nil; b = b.Next {
			if b.Kind == markdown.FootnoteDefinition && b.Label == "n" {
				read = strings.TrimSpace(b.Text())
			}
		}
		if read != c.want {
			t.Errorf("%q: [^n] reads %q, want %q", md, read, c.want)
		}
		for _, w := range []string{"see", "two", strings.TrimPrefix(c.new, "[^n")} {
			if !strings.Contains(md, w) {
				t.Errorf("%q lacks %q", md, w)
			}
		}
		// Footnotes are read back behind the text.
		sorted := func(s string) []string { return slices.Sorted(strings.SplitSeq(s, "\n")) }
		if f, _ := richEditorRoot(t, md); !slices.Equal(sorted(f.Markdown()), sorted(md)) {
			t.Errorf("%q read back and written as %q", md, f.Markdown())
		}
	}
}

// Definitions nothing refers to stay as text next to used ones, however
// many there are and whatever their lines start with (#150).
func TestRichEditorDefinitionsMixed(t *testing.T) {
	many, wantMany := "", []string{}
	for i := range 100 {
		n := strconv.Itoa(i)
		many += "[t" + n + "][u" + n + "] "
		wantMany = append(wantMany, "[t"+n+"](/u"+n+")", "\\[x"+n+"\\]: /x"+n)
	}
	for i := range 100 {
		n := strconv.Itoa(i)
		many += "\n> > \n> > [x" + n + "]: /x" + n + "\n> > [u" + n + "]: /u" + n
	}
	for _, c := range []struct {
		new  string
		want []string
	}{
		{many, wantMany},
		{"see [b]\n> > \n> > [a]: /1\n> >     [b]: /2", []string{"see [b](/2)", "\\[a\\]: /1"}},
		{"see [b]\n> > \n> > [a]: /1\n> > > [b]: /2", []string{"see [b](/2)", "\\[a\\]: /1"}},
		{"see [b]\n> > \n> > > [a]: /1\n> > [b]: /2", []string{"see [b](/2)", "\\[a\\]: /1"}},
		{"see [b]\n> > \n> > - [a]: /1\n> >   [b]: /2", []string{"see [b](/2)", "\\[a\\]: /1"}},
		// Destinations, titles and labels that need escapes.
		{"see [b]\n> > \n> > [a]: /1\n> > [b]: <a b\\>&amp;amp;> 'q\"\\\\'", []string{"see [b](<a b\\>\\&amp;> \"q\\\"\\\\\")", "\\[a\\]: /1"}},
		{"see ![p][b\n> > c] [d][]\n> > \n> > [a]: /1\n> > [b c]: /2\n> > [d]: /3", []string{"![p](/2)", "[d](/3)", "\\[a\\]: /1"}},
		{"| [t][b\\|c] |\n> > | - |\n> > \n> > [a]: /1\n> > [b\\|c]: /2", []string{"\\[a\\]: /1"}},
		// Escaping [a] would make a code span that takes in the link.
		{"[a]: `\n> > [t][b] `\n> > \n> > [b]: /2\n> > [c]: /3", []string{"[t](/2)", "\\[c\\]: /3"}},
	} {
		e, _ := richEditorRoot(t, "> > x\n")
		i := strings.Index(e.Text(), "x")
		e.Select(i, i+1)
		e.InsertText(c.new)
		md := e.Markdown()
		for _, w := range c.want {
			if !strings.Contains(md, w) {
				t.Errorf("%.200q written as %.200q, without %q", c.new, md, w)
			}
		}
		if f, _ := richEditorRoot(t, md); f.Markdown() != md {
			t.Errorf("%.200q read back and written as %.200q", md, f.Markdown())
		}
	}
}

// Random definitions and references lose no text (#150).
func TestRichEditorRandomDefinitions(t *testing.T) {
	n := 600
	if smallRuns() {
		n = 100
	}
	for _, c := range []struct{ src, br string }{
		{"p[^b] [m]\n\n> > x\n\n[m]: /doc\n\n[^b]: bee\n", "\n> > "},
		{"p[^b]\n\n[^k]: x\n\n[^b]: bee\n\n    [^c]: cee\n", "\n    "},
		{"a[^c] z[^b]\n\n[^b]: one\n\n[^c]: see\n\n    [^b]: two\n\n> > x\n", "\n> > "},
	} {
		rng := rand.New(rand.NewSource(150))
		for range n {
			words := 0
			word := func() string { words++; return "w" + strconv.Itoa(words) + "q" }
			var lines []string
			for range 1 + rng.Intn(6) {
				l := []string{"", "", "", " ", "    ", "> ", "- "}[rng.Intn(7)]
				label := "[" + []string{"a", "b", "d e", "^b", "^c", "m"}[rng.Intn(6)] + "]"
				switch rng.Intn(6) {
				case 0, 1:
					l += label + ": /" + word()
				case 2:
					l += label + ": /" + word() + " '" + word() + "'"
				case 3:
					l += "[" + word() + "]" + label
				case 4:
					l += "`" + label + "` " + word() + " " + label
				}
				lines = append(lines, l)
			}
			e, _ := richEditorRoot(t, c.src)
			i := strings.LastIndex(e.Text(), "x")
			e.Select(i, i+1)
			e.InsertText(strings.Join(lines, c.br))
			md := e.Markdown()
			for k := range words {
				if w := "w" + strconv.Itoa(k+1) + "q"; !strings.Contains(md, w) {
					t.Fatalf("%q written as %q, without %q", e.Text(), md, w)
				}
			}
		}
	}
}

func BenchmarkRichMarkdownDefinitions(b *testing.B) {
	s, defs := "see", ""
	for i := range 63 {
		n := strconv.Itoa(i)
		if i > 0 {
			s += " [link number " + n + "][d" + n + "]"
		}
		defs += "\n> > \n> > [d" + n + "]: https://example.com/a/longer/path/to/page/" + n + " 'the title of page " + n + "'"
	}
	e, _ := richEditorRoot(b, "> > x\n")
	i := strings.Index(e.Text(), "x")
	e.Select(i, i+1)
	e.InsertText(s + defs)
	for b.Loop() {
		e.doc.markdown(e.Text())
	}
}

// Editing a footnote that has a second definition keeps it working.
func TestRichEditorEditNoteDefinedTwice(t *testing.T) {
	e, _ := richEditorRoot(t, "p[^a]\n\n[^a]: ay\n\n[^a]: two\n")
	i := strings.Index(e.Text(), "ay")
	e.Select(i+2, i+2)
	e.InsertText(" more")
	if md := e.Markdown(); md != "p[^a]\n\n[^a]: ay more\n" {
		t.Errorf("Markdown %q", md)
	}
}

// Tab, Shift+Tab, IndentList and OutdentList over a list and the table
// after it change the items and leave the table kept as source.
func TestRichEditorListCommandsKeepTable(t *testing.T) {
	const table = "\n| a | b |\n| --- | --- |\n| 1 | 2 |"
	src := "- one\n- two\n" + table + "\n"
	for _, c := range []struct {
		name string
		do   func(e *RichEditor, r *Root)
		want string
	}{
		{"Tab", func(e *RichEditor, r *Root) { press(r, window.KeyTab, 0) }, "- one\n  - two\n" + table},
		{"Shift+Tab", func(e *RichEditor, r *Root) { press(r, window.KeyTab, window.ModShift) }, "- one\n\ntwo\n" + table},
		{"IndentList", func(e *RichEditor, r *Root) { e.IndentList() }, "- one\n  - two\n" + table},
		{"OutdentList", func(e *RichEditor, r *Root) { e.OutdentList() }, "- one\n\ntwo\n" + table},
	} {
		e, r := richEditorRoot(t, src)
		e.Select(len(e.Text()), strings.Index(e.Text(), "two")) // caret on the item
		c.do(e, r)
		if got := e.Markdown(); got != c.want+"\n" {
			t.Errorf("%s: %q, want %q", c.name, got, c.want+"\n")
		}
		richCheck(t, e)
	}
}

// A format command that changes nothing makes no undo step: the redo
// steps stay, OnChange is not called and nothing is announced.
func TestRichEditorNoChangeNoUndoStep(t *testing.T) {
	for _, c := range []struct {
		name, src, sel string
		do             func(e *RichEditor, r *Root)
	}{
		{"Ctrl+B in code", "text\n\n```\ncode\n```\n", "code", func(e *RichEditor, r *Root) { press(r, window.KeyB, window.ModPrimary) }},
		{"SetLink(nil) without a link", "text\n\nplain\n", "plain", func(e *RichEditor, r *Root) { e.SetLink(nil) }},
		{"SetLink to the same address", "text\n\n[link](u \"Tip\")\n", "link", func(e *RichEditor, r *Root) { e.SetLink("u") }},
		{"SetLink to an uncomparable target again", "text\n\nlink\n", "link", func(e *RichEditor, r *Root) {}},
	} {
		e, r := richEditorRoot(t, c.src)
		if strings.Contains(c.name, "uncomparable") {
			i := strings.Index(e.Text(), c.sel)
			e.Select(i, i+len(c.sel))
			e.SetLink([]int{1})
			c.do = func(e *RichEditor, r *Root) { e.SetLink([]int{1}) }
		}
		e.Select(0, 0)
		typeText(r, "A")
		e.Undo()
		i := strings.Index(e.Text(), c.sel)
		e.Select(i, i+len(c.sel))
		changes := 0
		e.OnChange = func() { changes++ }
		md, undo := e.Markdown(), e.CanUndo()
		c.do(e, r)
		if e.Markdown() != md {
			t.Fatalf("%s: changed to %q", c.name, e.Markdown())
		}
		if !e.CanRedo() || e.CanUndo() != undo || changes != 0 {
			t.Errorf("%s: CanRedo=%v CanUndo=%v OnChange calls=%d", c.name, e.CanRedo(), e.CanUndo(), changes)
		}
	}
}

// Ctrl+B with the caret in code, where it does nothing, leaves the Bold
// action unchecked.
func TestRichEditorBoldInCodeStaysUnchecked(t *testing.T) {
	e, r := richEditorRoot(t, "```\ncode\n```\n")
	bold := e.FormatActions()[0]
	for _, sel := range [][2]int{{2, 2}, {0, 4}} {
		e.Select(sel[0], sel[1])
		press(r, window.KeyB, window.ModPrimary)
		if bold.Checked() {
			t.Errorf("selection %v: Bold is checked in a code block after Ctrl+B", sel)
		}
	}
}

// linkKeys opens the link editor with the caret or selection as given
// and presses Enter in it, after typing s.
func linkKeys(e *RichEditor, r *Root, start, end int, s string) {
	e.Select(start, end)
	press(r, window.KeyK, window.ModPrimary)
	r.Layout()
	r.Frame()
	if s != "" {
		press(r, window.KeyA, window.ModPrimary)
		typeText(r, s)
	}
	press(r, window.KeyEnter, 0)
}

// Apply with nothing edited keeps the link's title and an app's object
// target, and makes no undo step.
func TestRichEditorLinkEditorUnchanged(t *testing.T) {
	const src = "[link](u \"Tip\") x\n"
	e, r := richEditorRoot(t, src)
	linkKeys(e, r, 2, 2, "")
	if got := e.Markdown(); got != src || e.CanUndo() {
		t.Errorf("caret in the link: %q, CanUndo=%v", got, e.CanUndo())
	}
	linkKeys(e, r, 5, 6, "") // plain text: nothing to set
	if got := e.Markdown(); got != src || e.CanUndo() {
		t.Errorf("plain selection: %q, CanUndo=%v", got, e.CanUndo())
	}
	linkKeys(e, r, 0, 6, "") // the selection goes on past the link
	if got, want := e.Markdown(), "[link x](u \"Tip\")\n"; got != want {
		t.Errorf("link extended: %q, want %q", got, want)
	}

	e, r = richEditorRoot(t, "a link x")
	m := &struct{ id int }{42}
	e.Select(2, 6)
	e.SetLink(m)
	linkKeys(e, r, 4, 4, "")
	if target, _, _, _ := e.LinkAt(4); target != any(m) {
		t.Errorf("object target is now %#v", target)
	}
	// A new label keeps the object too.
	e.Select(4, 4)
	e.ShowLinkEditor()
	r.Layout()
	r.Frame()
	press(r, window.KeyTab, window.ModShift) // to the text field
	press(r, window.KeyA, window.ModPrimary)
	typeText(r, "ref")
	press(r, window.KeyEnter, 0)
	if target, a, b, _ := e.LinkAt(3); target != any(m) || e.Text()[a:b] != "ref" {
		t.Errorf("after a new label: target %#v on %q", target, e.Text()[a:b])
	}
}

// A new address drops the old destination's title.
func TestRichEditorLinkEditorNewAddress(t *testing.T) {
	e, r := richEditorRoot(t, "[link](u \"Tip\") x")
	linkKeys(e, r, 2, 2, "v")
	if got := e.Markdown(); got != "[link](v) x\n" {
		t.Errorf("%q", got)
	}
}

// A selection that starts where a link ends is not offered that link.
func TestRichEditorLinkEditorAfterLink(t *testing.T) {
	const src = "[docs](https://old)bc\n"
	e, r := richEditorRoot(t, src)
	linkKeys(e, r, 4, 6, "")
	if got := e.Markdown(); got != src {
		t.Errorf("Ctrl+K, Enter linked the text after a link: %q", got)
	}
}

// Link from a toolbar button: after Apply the keyboard is in the editor.
func TestRichEditorLinkFromToolbarKeepsKeyboard(t *testing.T) {
	v := NewRichEditor(nil)
	var link *Button
	var tools []Widget
	for _, a := range v.FormatActions() {
		if a.Icon() == nil {
			continue
		}
		b := a.ToolButton()
		if a.ID() == "format.link" {
			link = b
		}
		tools = append(tools, b)
	}
	r, _ := newTestRoot(t, 600, 400, Column(NewToolbar(tools...), v))
	v.SetMarkdown("word")
	v.Focus()
	v.Select(0, 4)
	r.Layout()
	r.Frame()
	p := link.WindowRect()
	click(r, p.X+p.W/2, p.Y+p.H/2)
	r.Layout()
	r.Frame()
	typeText(r, "u")
	press(r, window.KeyEnter, 0)
	if v.Markdown() != "[word](u)\n" {
		t.Fatalf("link not applied: %q", v.Markdown())
	}
	if r.Focus() != Widget(v.area) {
		t.Errorf("focus after Apply: %T, not the editor", r.Focus())
	}
}

// Code blocks and kept source are laid out left to right, in a
// right-to-left layout and with right-to-left text in them too.
func TestRichEditorCodeLeftToRight(t *testing.T) {
	for _, src := range []string{
		"```go\nfunc f() {\n\n}\n```\n",
		"| الاسم | العمر |\n| --- | --- |\n| علي | 5 |\n",
		"```\n// שלום\nx := 1\n```\n",
	} {
		for _, dir := range []Direction{DirLTR, DirRTL} {
			e := NewRichEditor(nil)
			r, _ := newTestRoot(t, 400, 400, e)
			r.SetDirection(dir)
			e.Lines = 20
			e.SetMarkdown(src)
			r.Layout()
			r.Frame()
			l := e.area.ed.layout(e.area.textWidth())
			for k, p := range l.paras {
				if p.lay.Lines[0].RTL || p.x != l.paras[0].x {
					t.Errorf("%q, direction %v: line %d is RTL=%v at x=%v, line 0 at %v",
						src, dir, k, p.lay.Lines[0].RTL, p.x, l.paras[0].x)
				}
			}
			if x := e.TextRect(0).X; strings.HasPrefix(src, "```go") && x > 100 {
				t.Errorf("direction %v: code starts at x=%v", dir, x)
			}
		}
	}
}

// Each level of heading has its own announcement.
func TestRichEditorAnnounceHeadingLevels(t *testing.T) {
	ad := &announceFake{fakeAdapter: &fakeAdapter{active: true}}
	r := announceRoot(t, ad)
	e := NewRichEditor(nil)
	r.SetContent(e)
	r.Layout()
	e.SetMarkdown("### three\n\n#### four\n\n##### five\n\n###### six\n\nplain\n")
	e.Focus()
	e.Select(len(e.Text()), len(e.Text()))
	r.Step(nil)
	ad.take()
	for i, w := range []string{"three", "four", "five", "six"} {
		at := strings.Index(e.Text(), w)
		e.Select(at, at)
		r.Step(nil)
		want := "Heading " + strconv.Itoa(3+i)
		if got := strings.Join(ad.take(), "|"); !strings.Contains(got, want) {
			t.Errorf("caret in %q: announced %q, want %q", w, got, want)
		}
	}
}

// Enter on a second empty last line of kept source leaves it for a
// paragraph, in one undo step.
func TestRichEditorEnterLeavesKeptSource(t *testing.T) {
	for _, src := range []string{"| a |\n| --- |\n| 1 |\n", "<div>\nx\n</div>\n"} {
		e, r := richEditorRoot(t, src)
		e.Select(len(e.Text()), len(e.Text()))
		press(r, window.KeyEnter, 0)
		press(r, window.KeyEnter, 0)
		if f := e.ParagraphFormat(); !f.Source {
			t.Fatalf("%q: left after two Enters", src)
		}
		before := e.Text()
		press(r, window.KeyEnter, 0)
		if f := e.ParagraphFormat(); f != (ParagraphFormat{}) {
			t.Errorf("%q: after three Enters in %+v", src, f)
		}
		richCheck(t, e)
		typeText(r, "Hi")
		if got, want := e.Markdown(), src+"\nHi\n"; got != want {
			t.Errorf("%q: saved %q, want %q", src, got, want)
		}
		e.Undo() // the typing
		e.Undo()
		if e.Text() != before || !e.ParagraphFormat().Source {
			t.Errorf("%q: undo gives %q, %+v", src, e.Text(), e.ParagraphFormat())
		}
	}
	// An empty line inside the block is only a line of it.
	e, r := richEditorRoot(t, "| a |\n| --- |\n| 1 |\n")
	e.Select(3, 3)
	for range 3 {
		press(r, window.KeyEnter, 0)
		if !e.ParagraphFormat().Source {
			t.Fatalf("Enter inside the table left it: %q", e.Text())
		}
	}
}
