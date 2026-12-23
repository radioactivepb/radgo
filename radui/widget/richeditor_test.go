package widget

import (
	"image"
	"image/color"
	"math/rand"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// richEditorRoot returns a focused RichEditor holding Markdown src in a
// test root.
func richEditorRoot(t testing.TB, src string) (*RichEditor, *Root) {
	t.Helper()
	e := NewRichEditor(nil)
	r, _ := newTestRoot(t, 400, 400, e)
	e.Lines = 20
	if err := e.SetMarkdown(src); err != nil {
		t.Fatal(err)
	}
	e.Focus()
	r.Layout()
	r.Frame()
	return e, r
}

func richCheck(t testing.TB, e *RichEditor) {
	t.Helper()
	checkRich(t, e.Text(), e.doc)
	if e.last != e.Text() {
		t.Fatalf("model's text %q, editor's %q", e.last, e.Text())
	}
}

func TestRichEditorMarkdown(t *testing.T) {
	src := "# Title\n\nSome **bold** and *italic* text with [a link](https://example.com).\n\n- one\n- two\n  - deeper\n\n1. first\n2. second\n\n- [x] done\n- [ ] todo\n\n> quoted\n\n```go\nfunc f() {}\n```\n\n| a | b |\n| --- | --- |\n| 1 | 2 |\n"
	e, r := richEditorRoot(t, src)
	richCheck(t, e)
	md := e.Markdown()
	e2, _ := richEditorRoot(t, md)
	if got := e2.Markdown(); got != md {
		t.Errorf("second round trip differs:\n%s\n---\n%s", md, got)
	}
	if !strings.Contains(md, "**bold**") || !strings.Contains(md, "[a link](https://example.com)") || !strings.Contains(md, "| a | b |") {
		t.Errorf("Markdown lost content:\n%s", md)
	}
	if h := e.HTML(); !strings.Contains(h, "<strong>bold</strong>") || !strings.Contains(h, "<table>") {
		t.Errorf("HTML: %s", h)
	}
	bs := e.Blocks()
	if len(bs) == 0 || bs[0].Kind != BlockHeading || bs[0].Source != 0 {
		t.Errorf("Blocks: %+v", bs)
	}
	r.Frame() // paints every kind of paragraph
	snapshot(t, r, "richeditor")
}

func TestRichEditorTypingFormat(t *testing.T) {
	e, r := richEditorRoot(t, "a **bold** [link](x) end")
	t0 := e.Text()
	// After "bold": typing continues the bold.
	i := strings.Index(t0, "bold") + 4
	e.Select(i, i)
	typeText(r, "er")
	richCheck(t, e)
	if got := e.Markdown(); got != "a **bolder** [link](x) end\n" {
		t.Errorf("typing after bold: %q", got)
	}
	// After the link: not linked.
	i = strings.Index(e.Text(), "link") + 4
	e.Select(i, i)
	typeText(r, "s")
	if got := e.Markdown(); got != "a **bolder** [link](x)s end\n" {
		t.Errorf("typing after a link: %q", got)
	}
	// Inside the link: linked.
	e.Select(i-1, i-1)
	typeText(r, "k")
	if got := e.Markdown(); got != "a **bolder** [linkk](x)s end\n" {
		t.Errorf("typing inside a link: %q", got)
	}
	// ToggleFormat at a bare caret sets the typing format.
	e.Select(len(e.Text()), len(e.Text()))
	e.ToggleFormat(FormatItalic)
	if e.Format() != FormatItalic {
		t.Errorf("Format after toggle at a caret: %v", e.Format())
	}
	typeText(r, "x")
	if got := e.Markdown(); got != "a **bolder** [linkk](x)s end*x*\n" {
		t.Errorf("typing in the typing format: %q", got)
	}
	richCheck(t, e)
}

func TestRichEditorToggleUndo(t *testing.T) {
	e, r := richEditorRoot(t, "one two three")
	changes := 0
	e.OnChange = func() { changes++ }
	e.Select(4, 7)
	press(r, window.KeyB, window.ModPrimary)
	if got := e.Markdown(); got != "one **two** three\n" {
		t.Fatalf("Primary+B: %q", got)
	}
	if changes != 1 {
		t.Errorf("OnChange called %d times", changes)
	}
	if e.Format() != FormatBold || !e.FormatActions()[0].Checked() {
		t.Errorf("Format %v, bold checked %v", e.Format(), e.FormatActions()[0].Checked())
	}
	e.ToggleFormat(FormatBold)
	if got := e.Markdown(); got != "one two three\n" {
		t.Errorf("toggle off: %q", got)
	}
	e.Undo()
	if got := e.Markdown(); got != "one **two** three\n" {
		t.Errorf("undo: %q", got)
	}
	e.Undo()
	if got := e.Markdown(); got != "one two three\n" {
		t.Errorf("undo twice: %q", got)
	}
	e.Redo()
	if got := e.Markdown(); got != "one **two** three\n" {
		t.Errorf("redo: %q", got)
	}
	// Code takes no inline formats.
	e.SetMarkdown("```\ncode\n```\n")
	e.SelectAll()
	e.ToggleFormat(FormatBold)
	if got := e.Markdown(); got != "```\ncode\n```\n" {
		t.Errorf("bold in code: %q", got)
	}
	richCheck(t, e)
}

func TestRichEditorEnter(t *testing.T) {
	e, r := richEditorRoot(t, "- one\n- [x] two\n")
	end := len(e.Text())
	e.Select(end, end)
	press(r, window.KeyEnter, 0)
	typeText(r, "three")
	if got := e.Markdown(); got != "- one\n- [x] two\n- [ ] three\n" {
		t.Errorf("Enter in a list: %q", got)
	}
	press(r, window.KeyEnter, 0)
	press(r, window.KeyEnter, 0) // empty item: ends the list
	typeText(r, "after")
	if got := e.Markdown(); got != "- one\n- [x] two\n- [ ] three\n\nafter\n" {
		t.Errorf("Enter on an empty item: %q", got)
	}
	richCheck(t, e)

	e.SetMarkdown("# Head")
	e.Select(len(e.Text()), len(e.Text()))
	press(r, window.KeyEnter, 0)
	typeText(r, "body")
	if got := e.Markdown(); got != "# Head\n\nbody\n" {
		t.Errorf("Enter after a heading: %q", got)
	}
	press(r, window.KeyEnter, window.ModShift)
	typeText(r, "x")
	if !strings.Contains(e.Text(), "body\u2028x") {
		t.Errorf("Shift+Enter: %q", e.Text())
	}
	e.Undo()
	e.Undo()
	richCheck(t, e)
}

func TestRichEditorBackspaceTab(t *testing.T) {
	e, r := richEditorRoot(t, "- one\n- two\n")
	i := strings.Index(e.Text(), "two")
	e.Select(i, i)
	press(r, window.KeyTab, 0)
	if got := e.Markdown(); got != "- one\n  - two\n" {
		t.Errorf("Tab: %q", got)
	}
	press(r, window.KeyTab, window.ModShift)
	if got := e.Markdown(); got != "- one\n- two\n" {
		t.Errorf("Shift+Tab: %q", got)
	}
	press(r, window.KeyBackspace, 0)
	if got := e.Markdown(); got != "- one\n\n  two\n" {
		t.Errorf("Backspace on an item: %q", got)
	}
	press(r, window.KeyBackspace, 0)
	press(r, window.KeyBackspace, 0)
	if got := e.Markdown(); got != "- onetwo\n" {
		t.Errorf("Backspace joining: %q", got)
	}
	richCheck(t, e)
	// Tab outside a list leaves the editor alone (focus moves).
	e.SetMarkdown("plain")
	before := e.Text()
	press(r, window.KeyTab, 0)
	if e.Text() != before {
		t.Errorf("Tab in a paragraph edited: %q", e.Text())
	}
}

func TestRichEditorSubmit(t *testing.T) {
	e, r := richEditorRoot(t, "hello")
	n := 0
	e.OnSubmit = func() { n++ }
	e.Select(5, 5)
	press(r, window.KeyEnter, 0)
	if n != 1 || e.Text() != "hello" {
		t.Errorf("Enter with OnSubmit: %d, %q", n, e.Text())
	}
	press(r, window.KeyEnter, window.ModShift)
	if n != 1 || e.Text() != "hello\n" {
		t.Errorf("Shift+Enter with OnSubmit: %d, %q", n, e.Text())
	}
	press(r, window.KeyEnter, window.ModPrimary)
	if n != 2 {
		t.Errorf("Primary+Enter: %d", n)
	}
}

func TestRichEditorClipboard(t *testing.T) {
	src, r := richEditorRoot(t, "Some **bold** [link](https://x.org)\n\n- item\n")
	src.SelectAll()
	press(r, window.KeyC, window.ModPrimary)
	if got, _ := r.ClipboardData(mimeMarkdown); string(got) != src.Markdown() {
		t.Errorf("copied Markdown %q, want %q", got, src.Markdown())
	}
	if got := r.Clipboard(); got != "Some bold link\nitem" {
		t.Errorf("copied text %q", got)
	}
	dst := NewRichEditor(nil)
	r.SetContent(dst)
	r.Layout()
	dst.Focus()
	press(r, window.KeyV, window.ModPrimary)
	if got := dst.Markdown(); got != src.Markdown() {
		t.Errorf("pasted %q, want %q", got, src.Markdown())
	}
	richCheck(t, dst)
	// Primary+Shift+V pastes plain text.
	dst.SetMarkdown("")
	press(r, window.KeyV, window.ModPrimary|window.ModShift)
	if got := dst.Text(); got != "Some bold link\nitem" {
		t.Errorf("plain paste %q", got)
	}
	// HTML: formats kept, unsafe links dropped, no script.
	dst.SetMarkdown("")
	r.SetClipboardData(map[string][]byte{
		window.MimeText: []byte("x"),
		"text/html":     []byte(`<p><b>bold</b> <a href="javascript:alert(1)">bad</a> <a href="https://ok.org">ok</a><script>x()</script></p>`),
	})
	press(r, window.KeyV, window.ModPrimary)
	if got := dst.Markdown(); got != "**bold** bad [ok](https://ok.org)\n" {
		t.Errorf("HTML paste: %q", got)
	}
	richCheck(t, dst)
	// A partial paragraph copies inline.
	dst.SetMarkdown("# Heading")
	dst.Select(2, 5)
	dst.Copy()
	if got, _ := r.ClipboardData(mimeMarkdown); string(got) != "ad\n" && string(got) != "adi\n" {
		t.Errorf("partial copy %q", got)
	}
	// Into code: plain text.
	dst.SetMarkdown("```\n\n```\n")
	r.SetClipboardData(map[string][]byte{window.MimeText: []byte("*a*"), mimeMarkdown: []byte("*a*")})
	dst.Select(0, 0)
	dst.Paste()
	if got := dst.Markdown(); got != "```\n*a*\n```\n" {
		t.Errorf("paste into code: %q", got)
	}
}

func TestRichEditorPictures(t *testing.T) {
	loaded := 0
	e := NewRichEditor(nil)
	e.LoadImage = func(src any) image.Image {
		loaded++
		im := image.NewRGBA(image.Rect(0, 0, 20, 10))
		im.Set(1, 1, color.RGBA{255, 0, 0, 255})
		return im
	}
	r, _ := newTestRoot(t, 400, 300, e)
	e.SetMarkdown("a ![cat](cat.png) b")
	r.Frame()
	if loaded != 1 {
		t.Errorf("LoadImage called %d times", loaded)
	}
	if got := e.PlainText(); got != "a cat b" {
		t.Errorf("PlainText %q", got)
	}
	e.Select(len(e.Text()), len(e.Text()))
	e.InsertImage("dog", InlineImage{Src: "dog.png"})
	if got := e.Markdown(); got != "a ![cat](cat.png) b![dog](dog.png)\n" {
		t.Errorf("InsertImage: %q", got)
	}
	richCheck(t, e)
	r.Frame()
	// Typed and pasted U+FFFC never makes a picture.
	typeText(r, "\uFFFC")
	richCheck(t, e)
	pasted := false
	e.OnPasteImage = func(mime string, data []byte) (InlineImage, bool) {
		pasted = mime == "image/png" && string(data) == "PNG"
		return InlineImage{Src: "p.png"}, true
	}
	r.SetClipboardData(map[string][]byte{"image/png": []byte("PNG")})
	e.Paste()
	if !pasted || !strings.HasSuffix(e.Markdown(), "![](p.png)\n") {
		t.Errorf("image paste %v: %q", pasted, e.Markdown())
	}
}

func TestRichEditorBlocks(t *testing.T) {
	src := "# T\n\n**b** *i* ~~s~~ `c` [l](u)\n\n- a\n  - b\n\n3. x\n4. y\n\n> q\n\n```py\np\n```\n\n---\n\n| h |\n| --- |\n| v |\n"
	e, _ := richEditorRoot(t, src)
	want := e.Markdown()
	f := NewRichEditor(nil)
	f.SetBlocks(e.Blocks())
	richCheck(t, f)
	if got := f.Markdown(); got != want {
		t.Errorf("SetBlocks(Blocks()):\n%s\nwant\n%s", got, want)
	}
	f.SetBlocks([]Block{{Kind: BlockParagraph, Spans: []Span{{Text: "go", Link: 42}, {Text: "\nx", Style: Bold}}}})
	if tg, _, _, ok := f.LinkAt(0); !ok || tg != 42 {
		t.Errorf("non-string link lost: %v %v", tg, ok)
	}
	if f.Text() != "go\u2028x" {
		t.Errorf("SetBlocks text %q", f.Text())
	}
}

func TestRichEditorParagraphActions(t *testing.T) {
	e, r := richEditorRoot(t, "a\nb\n\nc")
	e.Select(0, 1)
	press(r, window.Key8, window.ModPrimary|window.ModShift)
	if got := e.Markdown(); got != "- a b\n\nc\n" {
		t.Errorf("bulleted: %q", got)
	}
	e.SetMarkdown("one\n\ntwo")
	e.SelectAll()
	press(r, window.Key7, window.ModPrimary|window.ModShift)
	if got := e.Markdown(); got != "1. one\n2. two\n" {
		t.Errorf("numbered list: %q", got)
	}
	press(r, window.Key7, window.ModPrimary|window.ModShift)
	if got := e.Markdown(); got != "one\n\ntwo\n" {
		t.Errorf("numbered list off: %q", got)
	}
	press(r, window.Key2, window.ModPrimary|window.ModAlt)
	if runtime.GOOS == "windows" {
		// Ctrl+Alt is AltGr there and types (see FormatActions): the key
		// does nothing, the action itself works.
		if got := e.Markdown(); got != "one\n\ntwo\n" {
			t.Errorf("Ctrl+Alt+2 on Windows: %q", got)
		}
		e.actFor["heading2"].Run()
	}
	if got := e.Markdown(); got != "## one\n\n## two\n" {
		t.Errorf("heading 2: %q", got)
	}
	e.SetParagraphFormat(ParagraphFormat{Kind: BlockItem, Task: true, Checked: true})
	if got := e.Markdown(); got != "- [x] one\n- [x] two\n" {
		t.Errorf("SetParagraphFormat: %q", got)
	}
	if f := e.ParagraphFormat(); !f.Task || f.src != 0 {
		t.Errorf("ParagraphFormat %+v", f)
	}
	// A task box click ticks it.
	r.Frame()
	l := e.area.ed.layout(e.area.textWidth())
	x, y := e.area.textOrigin()
	box := e.taskBox(e.doc.paras[0], l.paras[0], x, y, e.area.textWidth())
	click(r, box.X+box.W/2, box.Y+box.H/2)
	if got := e.Markdown(); got != "- [ ] one\n- [x] two\n" {
		t.Errorf("task click: %q", got)
	}
	richCheck(t, e)
	r.Frame()
}

func TestRichEditorLinks(t *testing.T) {
	e, r := richEditorRoot(t, "see [docs](https://d.org) now")
	var got any
	e.OnLink = func(t any) { got = t }
	i := strings.Index(e.Text(), "docs") + 1
	e.Select(i, i)
	e.SetLink("https://e.org")
	if md := e.Markdown(); md != "see [docs](https://e.org) now\n" {
		t.Errorf("SetLink: %q", md)
	}
	items := e.EditMenu()
	var open *MenuItem
	for _, it := range items {
		if it.Label == "Open Link" {
			open = it
		}
	}
	if open == nil {
		t.Fatal("no Open Link item")
	}
	open.Action()
	if got != "https://e.org" {
		t.Errorf("OnLink got %v", got)
	}
	e.SetLink(nil)
	if md := e.Markdown(); md != "see docs now\n" {
		t.Errorf("SetLink(nil): %q", md)
	}
	e.Select(0, 0)
	e.InsertLink("", "https://a.b")
	if md := e.Markdown(); md != "<https://a.b>see docs now\n" && md != "[https://a.b](https://a.b)see docs now\n" {
		t.Errorf("InsertLink: %q", md)
	}
	e.applyLink(0, 0, "", "here", "https://h.i", false)
	if md := e.Markdown(); !strings.HasPrefix(md, "[here](https://h.i)") {
		t.Errorf("applyLink: %q", md)
	}
	press(r, window.KeyK, window.ModPrimary) // opens the editor without panicking
	r.Frame()
	richCheck(t, e)
}

func TestRichEditorAnnounce(t *testing.T) {
	ad := &announceFake{fakeAdapter: &fakeAdapter{active: true}}
	r := announceRoot(t, ad)
	e := NewRichEditor(nil)
	r.SetContent(e)
	r.Layout()
	e.SetMarkdown("x")
	e.SelectAll()
	e.ToggleFormat(FormatBold)
	e.ToggleFormat(FormatBold)
	r.Step(nil)
	said := strings.Join(ad.take(), "|")
	if !strings.Contains(said, ":Bold:") || !strings.Contains(said, ":Not bold:") {
		t.Errorf("announced %q", said)
	}
}

func TestRichEditorReadOnlyMaxLength(t *testing.T) {
	e, r := richEditorRoot(t, "abc")
	e.SetReadOnly(true)
	typeText(r, "x")
	e.SelectAll()
	press(r, window.KeyB, window.ModPrimary)
	if e.Markdown() != "abc\n" {
		t.Errorf("read-only edited: %q", e.Markdown())
	}
	e.SetReadOnly(false)
	e.SetMaxLength(5)
	e.Select(3, 3)
	r.SetClipboardData(map[string][]byte{window.MimeText: []byte("**defgh**"), mimeMarkdown: []byte("**defgh**")})
	e.Paste()
	if e.Text() != "abcde" {
		t.Errorf("max length: %q", e.Text())
	}
	richCheck(t, e)
}

// TestRichEditorRandom types, deletes, formats and undoes at random and
// checks the model after every step.
func TestRichEditorRandom(t *testing.T) {
	e, r := richEditorRoot(t, "# A\n\n- b **c**\n- d\n\n> e\n\n```\nf\n```\n\n| t |\n| - |\n")
	rng := rand.New(rand.NewSource(7))
	keys := []window.Key{window.KeyEnter, window.KeyBackspace, window.KeyDelete, window.KeyTab, window.KeyLeft, window.KeyRight, window.KeyUp, window.KeyDown}
	n := 3000
	if testing.Short() {
		n = 500
	}
	for i := 0; i < n; i++ {
		l := len(e.Text())
		a, b := rng.Intn(l+1), rng.Intn(l+1)
		e.Select(e.area.ed.snap(a), e.area.ed.snap(b))
		switch rng.Intn(9) {
		case 0, 1:
			typeText(r, []string{"x", "y z", "é", "\u2028"}[rng.Intn(4)])
		case 2:
			press(r, keys[rng.Intn(len(keys))], []window.Mods{0, window.ModShift}[rng.Intn(2)])
		case 3:
			e.ToggleFormat(TextFormat(1 << rng.Intn(4)))
		case 4:
			e.FormatActions()[5+rng.Intn(9)].Run()
		case 5:
			e.Undo()
		case 6:
			e.Redo()
		case 7:
			e.SetLink([]any{nil, "u" + strconv.Itoa(i)}[rng.Intn(2)])
		case 8:
			e.InsertImage("p", InlineImage{Src: "p"})
		}
		richCheck(t, e)
		if i%100 == 0 {
			md := e.Markdown()
			f := NewRichEditor(nil)
			f.SetMarkdown(md)
			if got := f.Markdown(); got != md {
				t.Fatalf("step %d: round trip of %q gives %q", i, md, got)
			}
			r.Frame()
		}
	}
}

// TestRichEditorReviewS4 covers the slice 4 review's findings.
func TestRichEditorReviewS4(t *testing.T) {
	e, r := richEditorRoot(t, "")
	paste := func(md string) {
		r.SetClipboardData(map[string][]byte{window.MimeText: []byte(md), mimeMarkdown: []byte(md)})
		e.Paste()
		richCheck(t, e)
	}
	// Unsafe addresses go, in kept source and raw HTML too.
	paste("| a |\n| - |\n| [x](javascript:alert(1)) |\n\n<a href=\"javascript:y\">z</a> <b>w</b>\n\n![i](file:///etc/passwd) [ok](https://ok.org) <javascript:q>\n")
	md := e.Markdown()
	if strings.Contains(md, "](javascript") || strings.Contains(md, "file:") || strings.Contains(md, "<") || !strings.Contains(md, "[ok](https://ok.org)") {
		t.Errorf("unsafe paste kept: %q", md)
	}
	// A table pasted inside a paragraph stands on its own.
	e.SetMarkdown("abcd")
	e.Select(2, 2)
	paste("| h |\n| - |\n| 1 |\n")
	if got := e.Markdown(); got != "ab\n\n| h |\n| --- |\n| 1 |\n\ncd\n" && got != "ab\n\n| h |\n| - |\n| 1 |\n\ncd\n" {
		t.Errorf("table pasted inside a paragraph: %q", got)
	}
	// Plain paragraphs pasted inside a list item keep the item around them.
	e.SetMarkdown("- abcd")
	e.Select(2, 2)
	paste("x\n\ny")
	if got := e.Markdown(); got != "- abx\n\nycd\n" && got != "- abx\n- ycd\n" {
		t.Errorf("paragraphs into an item: %q", got)
	}
	if f := e.doc.paras[len(e.doc.paras)-1]; f.Kind != BlockItem {
		t.Errorf("text after the paste lost its item: %+v", f)
	}
	// A word pasted into an empty item keeps the bullet.
	e.SetMarkdown("- a\n-")
	e.Select(len(e.Text()), len(e.Text()))
	paste("word")
	if got := e.Markdown(); got != "- a\n- word\n" {
		t.Errorf("paste into an empty item: %q", got)
	}
	// No formats typed into code.
	e.SetMarkdown("```\nx\n```")
	e.Select(1, 1)
	e.ToggleFormat(FormatBold)
	typeText(r, "y")
	if got := e.Markdown(); got != "```\nxy\n```\n" {
		t.Errorf("bold typed into code: %q", got)
	}
	// Enter cut by the max length keeps the heading.
	e.SetMarkdown("a\n\n# head")
	e.SetMaxLength(3) // shorter than the text: nothing can go in
	e.Select(len(e.Text())-1, len(e.Text()))
	press(r, window.KeyEnter, 0)
	if f := e.doc.paras[len(e.doc.paras)-1]; f.Kind != BlockHeading {
		t.Errorf("Enter at the max length dropped the heading: %q", e.Markdown())
	}
	e.SetMaxLength(0)
	// Read-only: no format changes from the program's commands either.
	e.SetMarkdown("abc")
	e.SetReadOnly(true)
	e.SelectAll()
	e.ToggleFormat(FormatBold)
	e.SetParagraphFormat(ParagraphFormat{Kind: BlockHeading, Level: 1})
	if got := e.Markdown(); got != "abc\n" {
		t.Errorf("read-only changed: %q", got)
	}
	if e.FormatActions()[0].Enabled() {
		t.Errorf("actions enabled while read-only")
	}
	e.SetReadOnly(false)
	if !e.FormatActions()[0].Enabled() {
		t.Errorf("actions disabled after read-only ends")
	}
	// HTML that converts to nothing falls through to the picture.
	got := false
	e.OnPasteImage = func(string, []byte) (InlineImage, bool) { got = true; return InlineImage{Src: "p"}, true }
	r.SetClipboardData(map[string][]byte{"text/html": []byte("<svg><circle/></svg>"), "image/png": []byte("x")})
	e.Paste()
	if !got {
		t.Errorf("empty HTML did not fall through to the picture")
	}
	// The link editor does nothing once the text changed under it.
	e.SetMarkdown("some words here")
	e.Select(5, 10)
	e.ShowLinkEditor()
	e.SetMarkdown("hi")
	r.Handle(window.KeyEvent{Key: window.KeyEnter, Pressed: true})
	if got := e.Markdown(); got != "hi\n" {
		t.Errorf("stale link editor edited: %q", got)
	}
	// A growing editor grows when a format alone changes the height.
	g := NewRichEditor(nil)
	g.Lines, g.MaxLines = 1, 8
	r.SetContent(Column(g))
	r.Layout()
	g.SetMarkdown("a\n\nb")
	r.Layout()
	h0 := g.Bounds().H
	g.SelectAll()
	g.SetParagraphFormat(ParagraphFormat{Kind: BlockHeading, Level: 1})
	r.Layout()
	if g.Bounds().H <= h0 {
		t.Errorf("height %v after headings, %v before", g.Bounds().H, h0)
	}
}

// TestRichEditorReviewS4b covers the second slice 4 review's findings.
func TestRichEditorReviewS4b(t *testing.T) {
	e, r := richEditorRoot(t, "<details>x</details>\n\nPress <kbd>K</kbd> [doc](myapp://doc/1)\n")
	want := e.Markdown()
	e.SelectAll()
	e.Cut()
	e.Paste()
	if got := e.Markdown(); got != want {
		t.Errorf("cut and paste in one editor: %q, want %q", got, want)
	}
	// HTML that sanitizing empties falls through to the picture.
	got := false
	e.OnPasteImage = func(string, []byte) (InlineImage, bool) { got = true; return InlineImage{Src: "p"}, true }
	r.SetClipboardData(map[string][]byte{"text/html": []byte(`<img src="file:///C:/clip.png">`), "image/png": []byte("x")})
	e.Paste()
	if !got {
		t.Errorf("sanitized-empty HTML did not fall through")
	}
	// An empty clipboard with PasteMarkdown deletes nothing.
	e.SetMarkdown("word")
	e.PasteMarkdown = true
	r.SetClipboardData(map[string][]byte{window.MimeText: []byte("")})
	e.SelectAll()
	e.Paste()
	if e.Text() != "word" {
		t.Errorf("empty paste deleted: %q", e.Text())
	}
	// Splitting a numbered item: the tail does not restart the list.
	e.SetMarkdown("3. foo bar\n4. baz")
	i := strings.Index(e.Text(), " bar")
	e.Select(i, i)
	r.SetClipboardData(map[string][]byte{window.MimeText: []byte("x\n\ny"), mimeMarkdown: []byte("x\n\ny")})
	e.Paste()
	if got := e.Markdown(); got != "3. foox\n4. y bar\n5. baz\n" || strings.Count(got, "3.") != 1 {
		t.Errorf("split numbered item: %q", got)
	}
	// Formats come off a selection holding a picture.
	e.SetMarkdown("a")
	e.Select(1, 1)
	e.InsertImage("p", InlineImage{Src: "p"})
	e.InsertText("b")
	e.SelectAll()
	e.ToggleFormat(FormatBold)
	if e.Format() != FormatBold {
		t.Errorf("Format with a picture: %v (%q)", e.Format(), e.Markdown())
	}
	e.ToggleFormat(FormatBold)
	if got := e.Markdown(); strings.Contains(got, "**") {
		t.Errorf("bold not cleared: %q", got)
	}
	// Tab over code lines indents them.
	e.SetMarkdown("```\na\nb\n```")
	e.SelectAll()
	press(r, window.KeyTab, 0)
	if got := e.Markdown(); got != "```\n\ta\n\tb\n```\n" {
		t.Errorf("Tab over code lines: %q", got)
	}
	richCheck(t, e)
}

// TestRichEditorFeatureReview covers the whole-feature review's findings.
func TestRichEditorFeatureReview(t *testing.T) {
	e, r := richEditorRoot(t, "")
	rt := func(md string) {
		t.Helper()
		e.SetMarkdown(md)
		out := e.Markdown()
		f := NewRichEditor(nil)
		f.SetMarkdown(out)
		if got := f.Markdown(); got != out {
			t.Errorf("%q: %q reads back as %q", md, out, got)
		}
	}
	// Nested lists that cannot follow a tight item's line.
	e.SetMarkdown("- a")
	e.Select(len(e.Text()), len(e.Text()))
	press(r, window.KeyEnter, 0)
	press(r, window.KeyTab, 0)
	out := e.Markdown()
	if f := NewRichEditor(nil); f.SetMarkdown(out) == nil && f.doc.paras[0].Kind != BlockItem {
		t.Errorf("empty nested item: %q reads back as %q", out, f.Markdown())
	}
	rt("- a\n\n  5. b\n")
	// An empty task item keeps its box over a nested list.
	e.SetMarkdown("- [x] \n  - y")
	e.SetParagraphFormat(ParagraphFormat{Kind: BlockItem, Task: true, Checked: true})
	out = e.Markdown()
	f := NewRichEditor(nil)
	f.SetMarkdown(out)
	if !f.doc.paras[0].Task || f.doc.paras[len(f.doc.paras)-1].Task {
		t.Errorf("empty task item: %q reads back with %+v", out, f.doc.paras)
	}
	// Pasted picture sources.
	for src, ok := range map[string]bool{"https://x.org/a.png": true, "a/b.png": true, "/etc/passwd": false,
		"//host/x.png": false, `\\host\s\a.png`: false, "../a.png": false, "C:/a.png": false, "mailto:x": false} {
		if safeImageSrc(src) != ok {
			t.Errorf("safeImageSrc(%q) = %v", src, !ok)
		}
	}
	// A copy from a viewer holding unsafe links loses them on paste.
	v := NewRichEditor(nil)
	r.SetContent(v)
	r.Layout()
	v.SetMarkdown("[open](file:///C:/x.exe) [js](javascript:x) [app](myapp://1) <b>b</b>")
	v.SelectAll()
	v.Copy()
	v.SetMarkdown("")
	v.Paste()
	if got := v.Markdown(); strings.Contains(got, "file:") || strings.Contains(got, "javascript:") || !strings.Contains(got, "myapp://1") {
		t.Errorf("own copy kept unsafe links or lost the app's: %q", got)
	}
	// A big selection formats in one pass.
	big := strings.Repeat("para\n\n```\ncode\n```\n\n", 5000)
	v.SetMarkdown(big)
	v.SelectAll()
	v.ToggleFormat(FormatBold)
	v.SetLink("https://x.org")
	v.SetParagraphFormat(ParagraphFormat{Kind: BlockItem})
	richCheck(t, v)
}
