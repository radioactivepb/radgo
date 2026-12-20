package syntax

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/highlight"
	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// A tiny grammar: "#" comments, double-quoted strings and the keyword
// "let", with block comments "/* */" that span lines.
const grammarJSON = `{
  "scopeName": "source.toy",
  "fileTypes": ["toy"],
  "patterns": [
    {"match": "#.*$", "name": "comment.line.toy"},
    {"begin": "/\\*", "end": "\\*/", "name": "comment.block.toy"},
    {"match": "\"[^\"]*\"", "name": "string.quoted.toy"},
    {"match": "\\blet\\b", "name": "keyword.toy"}
  ]
}`

const themeJSON = `{
  "type": "light",
  "colors": {"editor.foreground": "#000000"},
  "tokenColors": [
    {"settings": {"foreground": "#000000"}},
    {"scope": "comment", "settings": {"foreground": "#008000", "fontStyle": "italic"}},
    {"scope": "string", "settings": {"foreground": "#a31515"}},
    {"scope": "keyword", "settings": {"foreground": "#0000ff", "fontStyle": "bold"}}
  ]
}`

func setup(t *testing.T) (*highlight.Registry, *highlight.Theme) {
	t.Helper()
	reg := highlight.NewRegistry()
	if _, err := reg.Add([]byte(grammarJSON)); err != nil {
		t.Fatal(err)
	}
	th, err := highlight.ParseTheme([]byte(themeJSON))
	if err != nil {
		t.Fatal(err)
	}
	return reg, th
}

func styleOf(styles []widget.TextStyle, line string, word string) (widget.TextStyle, bool) {
	at := strings.Index(line, word)
	for _, s := range styles {
		if at >= s.Start && at < s.End {
			return s, true
		}
	}
	return widget.TextStyle{}, false
}

func TestHighlighter(t *testing.T) {
	reg, th := setup(t)
	g, _ := reg.Grammar("source.toy")
	h := New(g, th)
	h.TextChanged(0, 0, "let x = \"hi\" # note\nplain /* open\nstill */ let\n")
	line0 := "let x = \"hi\" # note"
	st := h.StyleLine(0, line0)
	if s, ok := styleOf(st, line0, "let"); !ok || s.Color != gfx.RGB(0, 0, 255) || !s.Bold {
		t.Errorf("keyword: %+v %v", s, ok)
	}
	if s, ok := styleOf(st, line0, `"hi"`); !ok || s.Color != gfx.RGB(0xa3, 0x15, 0x15) {
		t.Errorf("string: %+v", s)
	}
	if s, ok := styleOf(st, line0, "# note"); !ok || !s.Italic {
		t.Errorf("comment: %+v", s)
	}
	if _, ok := styleOf(st, line0, " x "); ok {
		t.Errorf("plain text got a style (should keep the UI text colour): %+v", st)
	}
	// The block comment carries to the next line.
	if s, ok := styleOf(h.StyleLine(2, "still */ let"), "still */ let", "still"); !ok || !s.Italic {
		t.Errorf("multi-line comment: %+v %v", s, ok)
	}
	// Closing the comment early changes the next line after an edit.
	h.TextChanged(len(line0)+1+len("plain /* open"), len(line0)+1+len("plain /* open"), " */")
	if s, ok := styleOf(h.StyleLine(2, "still */ let"), "still */ let", "still"); ok && s.Italic {
		t.Error("edit did not re-tokenize the following line")
	}
}

func TestTextAreaStyled(t *testing.T) {
	reg, th := setup(t)
	g, _ := reg.Grammar("source.toy")
	ta := widget.NewTextArea()
	ta.SetText("let a = \"b\"\n# c\n")
	ta.SetStyler(New(g, th))
	theme, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	h := &host{fb: gfx.NewSurface(300, 200)}
	r := widget.NewRoot(h, theme)
	r.SetContent(ta)
	r.Layout()
	r.Paint(h.fb)
	// Somewhere on the first line there are blue keyword pixels.
	blue := false
	for y := 0; y < 40 && !blue; y++ {
		for x := 0; x < 120; x++ {
			c := h.fb.At(x, y)
			if r, g, b, _ := c.RGBA(); b>>8 > 180 && r>>8 < 90 && g>>8 < 90 {
				blue = true
				break
			}
		}
	}
	if !blue {
		t.Error("no keyword colour drawn")
	}
	ta.Replace(0, 3, "var") // no longer a keyword
	if ta.Text() != "var a = \"b\"\n# c\n" {
		t.Fatal(ta.Text())
	}
}

func TestCodeBlocks(t *testing.T) {
	reg, th := setup(t)
	hl := CodeBlocks(reg, th)
	spans := hl("let s = \"x\"\n# done", "toy")
	var text strings.Builder
	keyword := false
	for _, s := range spans {
		text.WriteString(s.Text)
		if s.Text == "let" && s.Color == gfx.RGB(0, 0, 255) {
			keyword = true
		}
	}
	if text.String() != "let s = \"x\"\n# done" || !keyword {
		t.Errorf("spans %q keyword %v", text.String(), keyword)
	}
	if hl("x", "cobol") != nil {
		t.Error("unknown language highlighted")
	}
}

// host is an offscreen window.
type host struct{ fb *gfx.Surface }

func (h *host) Size() (int, int) {
	b := h.fb.Bounds()
	return b.Dx(), b.Dy()
}
func (h *host) Scale() float64            { return 1 }
func (h *host) Framebuffer() *gfx.Surface { return h.fb }
func (h *host) Present() error            { return nil }
func (h *host) FramePending() bool        { return false }
func (h *host) SetCursor(window.Cursor)   {}

func TestCodeBlocksBundled(t *testing.T) {
	_, th := setup(t)
	hl := CodeBlocks(nil, th)
	for _, lang := range []string{"go", "golang", "Go", "go title=main.go"} {
		if spans := hl("package main\n", lang); len(spans) < 2 {
			t.Errorf("%q: %d spans", lang, len(spans))
		}
	}
	if hl("x", "cobol") != nil {
		t.Error("unknown language highlighted")
	}
}

func TestScopesAt(t *testing.T) {
	g := grammars.Grammar("markdown")
	if g == nil {
		t.Fatal("no markdown grammar")
	}
	h := New(g, themes.LightPlus())
	text := "Some `code` and [a link](http://x.y) here\n\n```go\nfunc f() {}\n```\n"
	h.TextChanged(0, 0, text)
	code := strings.Index(text, "code")
	if !h.HasScope(0, code, "markup.inline.raw") {
		t.Errorf("inline code scopes %q", h.ScopesAt(0, code))
	}
	if h.HasScope(0, 1, "markup.inline.raw", "markup.underline.link") {
		t.Errorf("prose scopes %q", h.ScopesAt(0, 1))
	}
	url := strings.Index(text, "http")
	if !h.HasScope(0, url, "markup.underline.link") {
		t.Errorf("link scopes %q", h.ScopesAt(0, url))
	}
	if !h.HasScope(3, 1, "markup.fenced_code", "markup.raw") {
		t.Errorf("fenced code scopes %q", h.ScopesAt(3, 1))
	}
	if h.HasScope(0, 1, "text.html.mark") {
		t.Error("prefix matched a partial dotted part")
	}
	if h.ScopesAt(0, 1000) != nil || h.ScopesAt(99, 0) != nil {
		t.Error("scopes past the text")
	}
}

func TestReattach(t *testing.T) {
	reg, th := setup(t)
	g, _ := reg.Grammar("source.toy")
	ta := widget.NewTextArea()
	ta.SetText("# one\nlet x\n")
	h := New(g, th)
	ta.SetStyler(h)
	ta.SetStyler(nil)
	ta.SetText("let y\n")
	ta.SetStyler(widget.CombineStylers(h)) // through a combination too
	if got := h.buf.String(); got != "let y\n" {
		t.Fatalf("highlighter text %q after re-attach", got)
	}
	if !h.HasScope(0, 0, "keyword") {
		t.Errorf("line 0 scopes %q", h.ScopesAt(0, 0))
	}
}

// TestCodeEditorHighlight edits a CodeEditor with a Highlighter on it:
// the highlighter's copy follows typing, undo and direct buffer edits,
// a block comment opened by typing colours the lines after it, and
// lazy styling reaches the end of a large file.
func TestCodeEditorHighlight(t *testing.T) {
	reg, th := setup(t)
	g, _ := reg.Grammar("source.toy")
	theme, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	c := widget.NewCodeEditor()
	c.SetText("let a\nplain\nlet b\n")
	hl := New(g, th)
	c.SetStyler(hl)
	h := &host{fb: gfx.NewSurface(400, 300)}
	r := widget.NewRoot(h, theme)
	r.SetContent(c)
	r.Layout()
	c.Focus()
	r.Paint(h.fb)

	if s, ok := styleOf(hl.StyleLine(2, "let b"), "let b", "let"); !ok || s.Color != gfx.RGB(0, 0, 255) {
		t.Fatalf("keyword before the edit: %+v %v", s, ok)
	}
	c.Select(6, 6) // start of "plain"
	r.Handle(window.TextEvent{Text: "/"})
	r.Handle(window.TextEvent{Text: "*"})
	r.Paint(h.fb)
	if got := hl.buf.String(); got != c.Text() {
		t.Fatalf("highlighter has %q, editor %q", got, c.Text())
	}
	if s, ok := styleOf(hl.StyleLine(2, "let b"), "let b", "let"); !ok || !s.Italic {
		t.Errorf("line after an opened block comment: %+v %v", s, ok)
	}
	c.Undo()
	if got := hl.buf.String(); got != "let a\nplain\nlet b\n" {
		t.Fatalf("highlighter after undo: %q", got)
	}
	if s, ok := styleOf(hl.StyleLine(2, "let b"), "let b", "let"); !ok || s.Italic {
		t.Errorf("keyword after undo: %+v %v", s, ok)
	}
	c.Buffer().InsertString(0, "# ")
	r.Paint(h.fb)
	if got := hl.buf.String(); got != c.Text() {
		t.Fatalf("highlighter after a buffer edit: %q", got)
	}

	// A large file: only about the lines in view are tokenized at
	// first, and Advance reaches the end.
	var b strings.Builder
	for i := 0; i < 5000; i++ {
		b.WriteString("let x = \"s\" # c\n")
	}
	c.SetText(b.String())
	r.Paint(h.fb)
	if n := hl.StyledLines(); n == 0 || n > 400 {
		t.Errorf("styled %d lines after opening, want about the lines in view", n)
	}
	for !hl.Advance(1000) {
	}
	if hl.StyledLines() != 5001 {
		t.Errorf("styled %d lines after Advance", hl.StyledLines())
	}
	var _ widget.LazyStyler = hl
}
