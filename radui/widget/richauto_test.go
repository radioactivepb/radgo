package widget

import (
	"math/rand"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// typeKeys types s one character at a time, as keys do. "\n" is Enter
// and "\v" is Shift+Enter.
func typeKeys(t testing.TB, r *Root, e *RichEditor, s string) {
	t.Helper()
	for _, c := range s {
		switch c {
		case '\n':
			press(r, window.KeyEnter, 0)
		case '\v':
			press(r, window.KeyEnter, window.ModShift)
		default:
			typeText(r, string(c))
		}
		richCheck(t, e)
	}
	r.Frame()
}

func TestRichAutoformat(t *testing.T) {
	for _, c := range []struct{ typed, want string }{
		// Inline.
		{"a *b* c", "a *b* c\n"},
		{"a _b_ c", "a *b* c\n"},
		{"a **b** c", "a **b** c\n"},
		{"a __b__ c", "a **b** c\n"},
		{"a ***b*** c", "a **_b_** c\n"},
		{"a ~~b~~ c", "a ~~b~~ c\n"},
		{"a `b` c", "a `b` c\n"},
		{"**a b *c* d** e", "**a b _c_ d** e\n"},
		{"*a **b** c* d", "*a __b__ c* d\n"},
		{"*a*b_c", "*a*b_c\n"},
		{"*a* *b*", "*a* *b*\n"},
		{"(**a**)", "(**a**)\n"},
		{"“*a*”", "“*a*”\n"},
		{"日本*語*です", "日本*語*です\n"},
		{"`a*b*c` d", "`a*b*c` d\n"},
		{"a\v**b** c", "a\\\n**b** c\n"},
		{"é **ü** ñ", "é **ü** ñ\n"},
		// Blocks.
		{"# A b", "# A b\n"},
		{"###### A", "###### A\n"},
		{"- a\nb", "- a\n- b\n"},
		{"* a", "- a\n"},
		{"+ a", "- a\n"},
		{"1. a\nb", "1. a\n2. b\n"},
		{"7. a\nb", "7. a\n8. b\n"},
		{"[ ] a", "- [ ] a\n"},
		{"[] a", "- [ ] a\n"},
		{"[x] a", "- [x] a\n"},
		{"- [ ] a\nb", "- [ ] a\n- [ ] b\n"},
		{"> a", "> a\n"},
		{"> - a", "> - a\n"},
		{"> # a", "> # a\n"},
		{"``` a\nb", "```\na\nb\n```\n"},
		{"```go a", "```go\na\n```\n"},
		{"```\na *b* # c", "```\na *b* # c\n```\n"},
		{"```go\n# a", "```go\n# a\n```\n"},
		{"# a **b**", "# a **b**\n"},
	} {
		e, r := richEditorRoot(t, "")
		typeKeys(t, r, e, c.typed)
		if got := e.Markdown(); got != c.want {
			t.Errorf("typed %q: %q, want %q", c.typed, got, c.want)
		}
		richReload(t, e)
	}
}

// What must stay as it is typed.
func TestRichAutoformatNot(t *testing.T) {
	for _, s := range []string{
		"2*3*4", "snake_case_name", "a * b * c", "a ** b **", `\*a*`, `*a\*`, "**a*", "*a **b*", "***a**",
		"http://_a_", "x.org://a/_b_", "~a~", "**", "****", "``", "a - b", "a # b", "####### a", "#a", "-a", "0. a", "01. a", "2024. a",
		"1) a", "[y] a", "`*a*", "`a **b**", "``x``", "a*b*", "_a_b_c", "x`y`z",
	} {
		e, r := richEditorRoot(t, "")
		typeKeys(t, r, e, s)
		if e.Text() != s || len(e.doc.runs) != 0 || e.doc.paras[0] != (ParagraphFormat{}) {
			t.Errorf("typed %q: text %q, Markdown %q", s, e.Text(), e.Markdown())
		}
		richReload(t, e)
	}
	// Where nothing is formatted, whatever is typed.
	for _, src := range []string{"```\n\n```\n", "# \n", "- \n", "<div>\n\n</div>\n"} {
		for _, typed := range []string{"# a", "- a", "1. a", "> a"} {
			e, r := richEditorRoot(t, src)
			e.Select(0, 0)
			was := e.ParagraphFormat()
			typeKeys(t, r, e, typed)
			if !strings.HasPrefix(e.Text(), typed) && !(src == "- \n" && typed == "> a") {
				t.Errorf("%q in %q: text %q", typed, src, e.Text())
			}
			if got := e.ParagraphFormat(); got.Kind != was.Kind || got.Level != was.Level {
				t.Errorf("%q in %q: %+v", typed, src, got)
			}
		}
	}
	for _, src := range []string{"```\n\n```\n", "`xy`\n"} {
		e, r := richEditorRoot(t, src)
		e.Select(len(e.Text())/2, len(e.Text())/2)
		typeKeys(t, r, e, "*a* **b** `c` ~~d~~")
		if !strings.Contains(e.Text(), "*a* **b** `c` ~~d~~") {
			t.Errorf("formatted in code %q: %q", src, e.Markdown())
		}
	}
	// Options of the Markdown it writes.
	e := NewRichEditor(&RichEditorOptions{Markdown: &markdown.Options{}})
	r, _ := newTestRoot(t, 400, 400, e)
	e.Focus()
	typeKeys(t, r, e, "[ ] ~~a~~")
	if e.Text() != "[ ] ~~a~~" {
		t.Errorf("formatted without the extension: %q", e.Markdown())
	}
	// Off.
	e, r = richEditorRoot(t, "")
	e.Autoformat = false
	typeKeys(t, r, e, "# **a** `b`\n```\nc")
	if e.Text() != "# **a** `b`\n```\nc" {
		t.Errorf("formatted when off: %q", e.Markdown())
	}
	richReload(t, e)
	// A paragraph that is a list already, a number that would change.
	e, r = richEditorRoot(t, "1. a\n\nb\n")
	e.Select(2, 2)
	typeKeys(t, r, e, "5. ")
	if e.Text() != "a\n5. b" {
		t.Errorf("number changed: %q", e.Markdown())
	}
	richReload(t, e)
	typeText(r, "x")
	e.SetMarkdown("1. a\n\nb\n")
	e.Select(2, 2)
	typeKeys(t, r, e, "2. ")
	if e.Markdown() != "1. a\n2. b\n" {
		t.Errorf("second item: %q", e.Markdown())
	}
}

// A closing mark that turns out to be inside a word or a sum is text
// again, and so is its opening mark. One in an address never closes.
func TestRichAutoformatTakeBack(t *testing.T) {
	for _, c := range []struct{ typed, text, md string }{
		{"_x and snake_case", "", ""},
		{"_see https://x.org/foo_bar", "", ""},
		{"_see https://x.org/foo_.html", "", ""},
		{"_see https://en.wikipedia.org/wiki/Go_(language)", "", ""},
		{"*see https://x.org/foo*/b", "", ""},
		{"_MyClass__attr", "", ""},
		{"*note 2*3", "", ""},
		{"*note 2**3", "", ""},
		{"__init and foo__bar", "", ""},
		{"_a_é", "", ""},
		{"*a**b", "", ""},
		{"_x and snake_case_ b", "x and snake_case b", "*x and snake_case* b\n"},
		{"_see https://x.org/a_ now_ b", "see https://x.org/a_ now b", ""},
		{"_a_ b", "a b", "*a* b\n"},
		{"_a_.", "a.", "*a*.\n"},
		{"**un**done", "undone", "**un**done\n"},
		{"~~10~~8", "108", "~~10~~8\n"},
		{"`a`b", "ab", "`a`b\n"},
		{"**_a_**", "a", "**_a_**\n"},
		{"**a *b***", "a b", "**a _b_**\n"},
		{"__a _b___", "a b", "**a _b_**\n"},
		{"**_see https://x.org/a_**", "", ""},
	} {
		if c.text == "" {
			c.text = c.typed
		}
		e, r := richEditorRoot(t, "")
		typeKeys(t, r, e, c.typed)
		if e.Text() != c.text {
			t.Errorf("typed %q: %q", c.typed, e.Text())
		}
		if c.md != "" && e.Markdown() != c.md {
			t.Errorf("typed %q: Markdown %q, want %q", c.typed, e.Markdown(), c.md)
		}
		if !strings.Contains(c.typed, "://") { // read back as a link
			richReload(t, e)
		}
		for e.CanUndo() {
			e.Undo()
			richCheck(t, e)
		}
		if e.Text() != "" {
			t.Errorf("typed %q, all undone: %q", c.typed, e.Text())
		}
	}
	e, r := richEditorRoot(t, "")
	typeKeys(t, r, e, "_a_b")
	e.Undo()
	if e.Text() != "_a_" {
		t.Errorf("undo after going back: %q", e.Text())
	}
	// Not when something came between: the format was meant.
	for name, between := range map[string]func(){
		"bold":    func() { press(r, window.KeyB, window.ModPrimary) },
		"arrows":  func() { press(r, window.KeyLeft, 0); press(r, window.KeyRight, 0) },
		"undone":  func() { e.Undo(); e.Redo() },
		"clicked": func() { e.Select(0, 0); r.Layout(); r.Frame(); e.Select(1, 1) },
	} {
		e.SetMarkdown("")
		typeKeys(t, r, e, "_a_")
		between()
		typeKeys(t, r, e, "b")
		if e.Text() != "ab" {
			t.Errorf("%s: %q", name, e.Markdown())
		}
		richReload(t, e)
	}
	// No room for the marks: it stays as it is.
	e.SetMarkdown("")
	e.SetMaxLength(3)
	typeKeys(t, r, e, "_a_b")
	if e.Text() != "ab" {
		t.Errorf("max length: %q", e.Text())
	}
	// OnChange sees the text before and after, not the steps between.
	e.SetMaxLength(0)
	e.SetMarkdown("")
	typeKeys(t, r, e, "_a_")
	var seen []string
	e.OnChange = func() { seen = append(seen, e.Text()) }
	typeKeys(t, r, e, "b")
	if got := strings.Join(seen, ","); got != "ab,_a_b" {
		t.Errorf("OnChange saw %q", got)
	}
	// One that stops the editing keeps the key.
	e.OnChange = nil
	e.SetMarkdown("")
	typeKeys(t, r, e, "_a_")
	e.OnChange = func() { e.SetReadOnly(true) }
	typeKeys(t, r, e, "b")
	if e.Text() != "ab" {
		t.Errorf("read-only in between: %q", e.Text())
	}
}

// Marks around nothing that takes a format stay.
func TestRichAutoformatPicture(t *testing.T) {
	for _, mark := range []string{"**", "_", "~~", "`"} {
		e, r := richEditorRoot(t, "![p](https://x.org/a.png)")
		e.Select(0, 0)
		typeKeys(t, r, e, mark)
		e.Select(len(e.Text()), len(e.Text()))
		typeKeys(t, r, e, mark)
		if e.Text() != mark+"\uFFFC"+mark {
			t.Errorf("%s around a picture: %q", mark, e.Text())
		}
		richReload(t, e)
	}
	e, r := richEditorRoot(t, "![p](https://x.org/a.png)b")
	e.Select(0, 0)
	typeKeys(t, r, e, "**")
	e.Select(len(e.Text()), len(e.Text()))
	typeKeys(t, r, e, "**")
	if e.Markdown() != "![p](https://x.org/a.png)**b**\n" && e.Markdown() != "**![p](https://x.org/a.png)b**\n" {
		t.Errorf("around a picture and text: %q", e.Markdown())
	}
	richReload(t, e)
}

// The search for an opening mark reaches back maxAutoSpan bytes.
func TestRichAutoformatFar(t *testing.T) {
	e, r := richEditorRoot(t, "")
	for _, c := range []struct {
		n    int
		want bool
	}{{maxAutoSpan / 2, true}, {maxAutoSpan * 2, false}} {
		e.SetMarkdown("")
		e.InsertText("*é" + strings.Repeat("é ", c.n/3) + "b")
		typeKeys(t, r, e, "*")
		if got := !strings.HasSuffix(e.Text(), "*"); got != c.want {
			t.Errorf("over %d bytes: formatted %v", c.n, got)
		}
	}
}

// The place where the search ends is no word's start.
func TestRichAutoformatWindow(t *testing.T) {
	for _, start := range []string{"2*3 ", `\*3 `, "2**3 "} {
		for off := range 6 {
			e, r := richEditorRoot(t, "")
			text := start + strings.Repeat("ab ", (maxAutoSpan+30)/3)
			text = text[:len(start)+maxAutoSpan-6+off]
			text = strings.TrimRight(text, " ") + "x"
			e.InsertText(text)
			typeKeys(t, r, e, "*")
			if e.Text() != text+"*" {
				t.Errorf("%q, %d: a mark in a word opened", start, off)
			}
		}
	}
}

func BenchmarkRichAutoformatMarks(b *testing.B) {
	e, r := richEditorRoot(b, "")
	e.InsertText(strings.Repeat("語_", 20000))
	for b.Loop() {
		e.Select(len(e.Text()), len(e.Text()))
		typeText(r, "_")
	}
}

func TestRichAutoformatUndo(t *testing.T) {
	for _, c := range []struct{ typed, text, after string }{
		{"a **b**", "a b", "a **b**"},
		{"a `b`", "a b", "a `b`"},
		{"# ", "", "# "},
		{"- ", "", "- "},
		{"3. ", "", "3. "},
		{"[x] ", "", "[x] "},
		{"> ", "", "> "},
		{"```go ", "", "```go "},
		{"```go\n", "", "```go\n"},
		{"*a **b** c*", "a b c", "*a b c*"},
	} {
		e, r := richEditorRoot(t, "")
		typeKeys(t, r, e, c.typed)
		if e.Text() != c.text {
			t.Errorf("%q: text %q, want %q", c.typed, e.Text(), c.text)
		}
		md, paras := e.Markdown(), e.doc.paras[0]
		press(r, window.KeyZ, window.ModPrimary)
		richCheck(t, e)
		if e.Text() != c.after || e.doc.paras[0] != (ParagraphFormat{}) {
			t.Errorf("%q: undo gives %q %+v", c.typed, e.Text(), e.doc.paras[0])
		}
		if a, b := e.Selection(); a != len(c.after) || b != a {
			t.Errorf("%q: caret %d,%d after undo", c.typed, a, b)
		}
		richReload(t, e)
		e.Redo()
		richCheck(t, e)
		if e.Markdown() != md || e.doc.paras[0] != paras {
			t.Errorf("%q: redo gives %q, want %q", c.typed, e.Markdown(), md)
		}
		e.Undo()
		// Typing goes on as text after the undo.
		typeKeys(t, r, e, "z")
		if e.Text() != c.after+"z" {
			t.Errorf("%q: typing after undo gives %q", c.typed, e.Text())
		}
		for e.CanUndo() {
			e.Undo()
			richCheck(t, e)
		}
		if e.Text() != "" {
			t.Errorf("%q: all undone gives %q", c.typed, e.Text())
		}
	}
}

// The format to type on in is the one before the marks.
func TestRichAutoformatTyping(t *testing.T) {
	e, r := richEditorRoot(t, "")
	typeKeys(t, r, e, "**b**")
	if f := e.Format(); f != 0 {
		t.Errorf("typing format %v after a bold word", f)
	}
	typeKeys(t, r, e, "c")
	if e.Markdown() != "**b**c\n" {
		t.Errorf("typed on: %q", e.Markdown())
	}
	press(r, window.KeyI, window.ModPrimary)
	typeKeys(t, r, e, " d **e** f")
	if e.Markdown() != "**b**c *d __e__ f*\n" {
		t.Errorf("in italics: %q", e.Markdown())
	}
	richReload(t, e)
	// Marks that cross: the bold text ended before the closing "_".
	for _, c := range []struct{ typed, want string }{
		{"**_a**_ b", "**_a_** b\n"},
		{"*~~a*~~ b", "~~*a*~~ b\n"},
		{"**_a** b_ c", "*__a__ b* c\n"},
	} {
		e.SetMarkdown("")
		typeKeys(t, r, e, c.typed)
		if e.Markdown() != c.want {
			t.Errorf("typed %q: %q, want %q", c.typed, e.Markdown(), c.want)
		}
	}
	// Bold typed after a heading's mark stays.
	e.SetMarkdown("")
	press(r, window.KeyB, window.ModPrimary)
	typeKeys(t, r, e, "- x")
	if e.Markdown() != "- **x**\n" {
		t.Errorf("bold item: %q", e.Markdown())
	}
	// In a link, and over one.
	e.SetMarkdown("see [the site](https://x.org) now")
	e.Select(7, 7)
	typeKeys(t, r, e, " *a*b")
	if e.Markdown() != "see [the *a*b site](https://x.org) now\n" {
		t.Errorf("in a link: %q", e.Markdown())
	}
	richReload(t, e)
	e.SetMarkdown("see [the site](https://x.org) now")
	e.Select(4, 4)
	typeKeys(t, r, e, "**")
	e.Select(14, 14)
	typeKeys(t, r, e, "**")
	if e.Markdown() != "see [**the site**](https://x.org) now\n" {
		t.Errorf("over a link: %q", e.Markdown())
	}
	richReload(t, e)
}

func TestRichAutoformatPasteAndIME(t *testing.T) {
	e, r := richEditorRoot(t, "")
	e.PasteMarkdown = false
	for _, s := range []string{"**a**", "# ", "*"} {
		e.SetMarkdown("")
		if s == "*" {
			typeKeys(t, r, e, "*a")
		}
		was := e.Text()
		r.SetClipboardData(map[string][]byte{window.MimeText: []byte(s)})
		press(r, window.KeyV, window.ModPrimary)
		if e.Text() != was+s {
			t.Errorf("pasted %q: %q", s, e.Markdown())
		}
		e.SetMarkdown("")
		e.InsertText(was + s)
		if e.Text() != was+s {
			t.Errorf("inserted %q: %q", s, e.Markdown())
		}
		richReload(t, e)
	}
	// Nothing while composing, and nothing for a word committed whole.
	e.SetMarkdown("")
	typeKeys(t, r, e, "*a")
	ime := func(ev window.IMEEvent) {
		ev.CursorBegin, ev.CursorEnd = -1, -1
		e.area.IME(ev)
		richCheck(t, e)
	}
	ime(window.IMEEvent{Preedit: "*"})
	if e.Text() != "*a" {
		t.Errorf("preedit in the text: %q", e.Text())
	}
	ime(window.IMEEvent{Commit: "*", Preedit: "x"})
	if e.Text() != "*a*" {
		t.Errorf("formatted while composing: %q", e.Markdown())
	}
	ime(window.IMEEvent{})
	if e.Text() != "*a*" {
		t.Errorf("formatted at the end of composing: %q", e.Markdown())
	}
	e.SetMarkdown("")
	ime(window.IMEEvent{Commit: "**語**"})
	if e.Text() != "**語**" {
		t.Errorf("commit formatted: %q", e.Markdown())
	}
	// A key an input method commits by itself counts as typed.
	e.SetMarkdown("")
	for _, c := range "*語*" {
		ime(window.IMEEvent{Commit: string(c)})
	}
	if e.Markdown() != "*語*\n" || e.Text() != "語" {
		t.Errorf("keys through an input method: %q", e.Markdown())
	}
	e.Undo()
	if e.Text() != "*語*" {
		t.Errorf("undone: %q", e.Text())
	}
}

func TestRichAutoformatLimits(t *testing.T) {
	e, r := richEditorRoot(t, "")
	e.SetMaxLength(4)
	typeKeys(t, r, e, "**b**")
	if e.Text() != "**b*" {
		t.Errorf("max length: %q", e.Text())
	}
	typeKeys(t, r, e, "*")
	if e.Text() != "**b*" {
		t.Errorf("refused key: %q", e.Text())
	}
	e.SetMaxLength(5)
	typeKeys(t, r, e, "*")
	if e.Markdown() != "**b**\n" {
		t.Errorf("max length 5: %q", e.Markdown())
	}
	// Text a listener changes is left alone.
	e, r = richEditorRoot(t, "")
	e.OnChange = func() {
		if e.Text() == "*a*" {
			e.SetMarkdown("reset")
		}
	}
	typeKeys(t, r, e, "*a*")
	if e.Text() != "reset" {
		t.Errorf("listener: %q", e.Text())
	}
	e, r = richEditorRoot(t, "")
	n := 0
	e.OnChange = func() {
		n++
		if e.Text() == "a" { // after the marks went out
			e.SetMarkdown("b\n\nc")
		}
	}
	typeText(r, "*")
	e.OnChange, n = nil, 0
	typeText(r, "a")
	e.OnChange = func() {
		n++
		if e.Text() == "a" {
			e.SetMarkdown("b\n\nc")
		}
	}
	typeText(r, "*")
	richCheck(t, e)
	if e.Text() != "b\nc" || n < 2 {
		t.Errorf("listener after formatting: %q (%d calls)", e.Text(), n)
	}
	// With OnSubmit, Enter submits and Shift+Enter makes the code block.
	e, r = richEditorRoot(t, "")
	sent := 0
	e.OnSubmit = func() { sent++ }
	typeKeys(t, r, e, "```go\vx")
	if e.Markdown() != "```go\nx\n```\n" && e.Markdown() != "\\`\\`\\`go\\\nx\n" || sent != 0 {
		t.Errorf("Shift+Enter: %q, sent %d", e.Markdown(), sent)
	}
	richReload(t, e)
	// The mark in front of text formats that text.
	e, r = richEditorRoot(t, "title\n\nnext")
	e.Select(0, 0)
	typeKeys(t, r, e, "## ")
	if e.Markdown() != "## title\n\nnext\n" {
		t.Errorf("mark before text: %q", e.Markdown())
	}
	if a, b := e.Selection(); a != 0 || b != 0 {
		t.Errorf("caret %d,%d", a, b)
	}
}

// TestRichAutoformatRandom types Markdown at random places: the model
// holds, no character but a mark is lost, and undo gives all of it back.
func TestRichAutoformatRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(66))
	keys := []string{"*", "*", "_", "~", "`", "`", " ", " ", "#", "-", ">", "1", ".", "[", "]", "x", "a", "é", "語", "\\", "|", "\n", "\v"}
	n := 40
	if testing.Short() {
		n = 10
	}
	letters := func(s string) int {
		return strings.Count(s, "a") + strings.Count(s, "é") + strings.Count(s, "語")
	}
	for i := 0; i < n; i++ {
		e, r := richEditorRoot(t, []string{"", "a [a](u) `a`\n\n- a\n", "| a | a |\n| - | - |\n| a | a |\n", "```\na\n```\n\na **a** ![a](p)\n"}[i%4])
		for step := 0; step < 120; step++ {
			if rng.Intn(12) == 0 {
				at := e.area.ed.snap(rng.Intn(len(e.Text()) + 1))
				e.Select(at, at)
			}
			was, count := e.Text(), letters(e.Text())
			k := keys[rng.Intn(len(keys))]
			typeKeys(t, r, e, k)
			if got, want := letters(e.Text()), count+letters(k); got != want {
				t.Fatalf("%q typed into %q gives %q", k, was, e.Text())
			}
			if step%20 == 0 {
				richReload(t, e)
			}
			if rng.Intn(20) == 0 {
				md := e.Markdown()
				if e.CanUndo() {
					e.Undo()
					richCheck(t, e)
					e.Redo()
					richCheck(t, e)
					if e.Markdown() != md {
						t.Fatalf("undo and redo change %q to %q", md, e.Markdown())
					}
				}
			}
		}
	}
}

// tehStyler underlines every "teh" and tints every "red".
type tehStyler struct{ told int }

func (w *tehStyler) TextChanged(int, int, string) { w.told++ }
func (w *tehStyler) StyleLine(i int, line string) []TextStyle {
	var st []TextStyle
	for at := 0; at < len(line); {
		k := strings.IndexAny(line[at:], "tr")
		if k < 0 {
			break
		}
		at += k
		switch {
		case strings.HasPrefix(line[at:], "teh"):
			st = append(st, TextStyle{Start: at, End: at + 3, Wavy: gfx.RGB(200, 0, 0), Bold: true})
			at += 3
		case strings.HasPrefix(line[at:], "red"):
			st = append(st, TextStyle{Start: at, End: at + 3, Color: gfx.RGB(200, 0, 0)})
			at += 3
		default:
			at++
		}
	}
	return st
}

func TestRichEditorStyler(t *testing.T) {
	e, r := richEditorRoot(t, "teh **teh** `teh` t**e**h t`eh` red r`ed`\n\n```\nteh\n```\n")
	w := &tehStyler{}
	e.SetStyler(w)
	if e.Styler() != TextStyler(w) || w.told == 0 {
		t.Error("styler not set or not told the text")
	}
	para := strings.SplitN(e.Text(), "\n", 2)[0]
	var got []string
	for _, m := range e.marksOf(0, para) {
		kind := "c"
		if m.Wavy.A != 0 {
			kind = "w"
		} else if m.Color.A == 0 {
			continue
		}
		if m.Bold {
			t.Error("a styler's Bold is kept")
		}
		got = append(got, kind+":"+para[m.Start:m.End])
	}
	if s := strings.Join(got, " "); s != "w:teh w:teh w:teh c:red c:r" {
		t.Errorf("marks %q", s)
	}
	if m := e.marksOf(1, "teh"); len(m) != 0 {
		t.Errorf("marks in a code block: %+v", m)
	}
	if e.Markdown() != "teh **teh** `teh` t**e**h t`eh` red r`ed`\n\n```\nteh\n```\n" {
		t.Errorf("Markdown %q", e.Markdown())
	}
	r.Frame()
	e.Restyle()
	r.Frame()
	told := w.told
	typeKeys(t, r, e, "x")
	if w.told == told {
		t.Error("styler not told of an edit")
	}
	e.SetStyler(nil)
	if m := e.marksOf(0, para); len(m) != 0 {
		t.Errorf("marks without a styler: %+v", m)
	}
}

func TestRichEditorIsCode(t *testing.T) {
	e, _ := richEditorRoot(t, "ab `cd` ef <u>g</u>\n\n```\nhi\n```\n\n[x]: y\n")
	text := e.Text()
	for _, c := range []struct {
		s    string
		want bool
	}{{"ab", false}, {"ab c", true}, {"cd", true}, {"ef", false}, {"<u>", true}, {"hi", true}} {
		at := strings.Index(text, c.s)
		if at < 0 {
			continue
		}
		if got := e.IsCode(at, at+len(c.s)); got != c.want {
			t.Errorf("IsCode(%q) = %v", c.s, got)
		}
	}
	if !e.IsCode(3, 3) || e.IsCode(1, 1) || e.IsCode(-5, -1) {
		t.Error("IsCode at a place")
	}
	e.IsCode(len(text), len(text)+9)
	e.IsCode(9, 2)
}

func TestRichEditorReplace(t *testing.T) {
	e, _ := richEditorRoot(t, "a **teh** [teh](https://x.org)\n\nnext\n")
	e.Select(9, 9)
	e.Replace(2, 5, "their")
	if e.Markdown() != "a **their** [teh](https://x.org)\n\nnext\n" {
		t.Errorf("replaced: %q", e.Markdown())
	}
	if a, b := e.Selection(); a != 11 || b != 11 {
		t.Errorf("caret %d,%d, want 11", a, b)
	}
	richReload(t, e)
	e.Undo()
	if e.Markdown() != "a **teh** [teh](https://x.org)\n\nnext\n" {
		t.Errorf("undone: %q", e.Markdown())
	}
	e.Replace(6, 9, "the")
	if e.Markdown() != "a **teh** [the](https://x.org)\n\nnext\n" {
		t.Errorf("in a link: %q", e.Markdown())
	}
	e.Replace(5, 5, "x")
	richReload(t, e)
	e.Replace(8, 14, " and\nmore ")
	richReload(t, e)
	e.Replace(2, 5, "")
	richReload(t, e)
	e.Replace(-4, 1000, "all")
	richReload(t, e)
	if e.Text() != "all" {
		t.Errorf("all replaced: %q", e.Text())
	}
	e.SetMaxLength(4)
	e.Replace(0, 1, "abc")
	e.Replace(1, 1, "abc")
	if e.Text() != "all" {
		t.Errorf("over the limit: %q", e.Text())
	}
	e.SetReadOnly(true)
	e.Replace(0, 1, "b")
	if e.Text() != "bll" {
		t.Errorf("read-only: %q", e.Text())
	}
	richReload(t, e)
}

func TestRichEditorContextMenu(t *testing.T) {
	e, _ := richEditorRoot(t, "a")
	def := e.area.ContextMenu()
	if len(def) != len(e.EditMenu()) {
		t.Errorf("default menu has %d items", len(def))
	}
	e.ContextMenu = func() []*MenuItem { return []*MenuItem{{Label: "mine"}} }
	if m := e.area.ContextMenu(); len(m) != 1 || m[0].Label != "mine" {
		t.Errorf("menu %v", m)
	}
}

// Offsets inside a character never leave a part of it. For characters of
// one code point TextArea.Replace does the same.
func TestRichEditorReplaceInsideRune(t *testing.T) {
	const text = "é你👍b"
	for a := 0; a <= len(text); a++ {
		for b := a; b <= len(text); b++ {
			e, _ := richEditorRoot(t, text+"\n")
			ta := NewTextArea()
			ta.SetText(text)
			e.Replace(a, b, "x")
			ta.Replace(a, b, "x")
			if e.Text() != ta.Text() {
				t.Errorf("Replace(%d, %d): %q, TextArea's %q", a, b, e.Text(), ta.Text())
			}
			richCheck(t, e)
		}
	}
}
