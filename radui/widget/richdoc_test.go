package widget

import (
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
)

// checkRich checks the model's invariants against text.
func checkRich(t testing.TB, text string, d *richDoc) {
	t.Helper()
	if n := strings.Count(text, "\n") + 1; len(d.paras) != n {
		t.Fatalf("%d paragraph formats for %d paragraphs", len(d.paras), n)
	}
	last := 0
	for i, r := range d.runs {
		switch {
		case r.start < last || r.start >= r.end || r.end > len(text):
			t.Fatalf("run %d %+v out of order or range (text %d bytes)", i, r, len(text))
		case strings.Contains(text[r.start:r.end], "\n"):
			t.Fatalf("run %d crosses a line break", i)
		case !utf8.RuneStart(text[r.start]) || r.end < len(text) && !utf8.RuneStart(text[r.end]):
			t.Fatalf("run %d not on rune boundaries", i)
		case r.plain():
			t.Fatalf("plain run %d", i)
		case r.img != nil && text[r.start:r.end] != "\uFFFC":
			t.Fatalf("picture run %d on %q", i, text[r.start:r.end])
		}
		last = r.end
	}
	// Every U+FFFC is a picture.
	for i := 0; i < len(text); {
		k := strings.Index(text[i:], "\uFFFC")
		if k < 0 {
			break
		}
		if r, ok := d.runAt(i + k); !ok || r.img == nil {
			t.Fatalf("U+FFFC at %d without a picture", i+k)
		}
		i += k + 3
	}
}

func richRT(t testing.TB, src string) (string, string) {
	t.Helper()
	text, d, _ := richFromMarkdown(src, nil)
	checkRich(t, text, d)
	md := d.markdown(text)
	text2, d2, _ := richFromMarkdown(md, nil)
	checkRich(t, text2, d2)
	return md, d2.markdown(text2)
}

func TestRichMarkdownCases(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Hello **world**\n", "Hello **world**\n"},
		{"*a **b** c*\n", "*a __b__ c*\n"},
		{"# Title\n\ntext\n", "# Title\n\ntext\n"},
		{"Title\n===\n", "# Title\n"},
		{"a  \nb\n", "a\\\nb\n"},
		{"a\nb\n", "a b\n"},
		{"- one\n  - two\n- three\n", "- one\n  - two\n- three\n"},
		{"1. a\n2. b\n", "1. a\n2. b\n"},
		{"- [ ] todo\n- [x] done\n", "- [ ] todo\n- [x] done\n"},
		{"> quote\n> - item\n", "> quote\n>\n> - item\n"},
		{"```go\nx := 1\n\ny\n```\n", "```go\nx := 1\n\ny\n```\n"},
		{"[link](https://example.com) and ![pic](a.png)\n", "[link](https://example.com) and ![pic](a.png)\n"},
		{"`code` ~~gone~~\n", "`code` ~~gone~~\n"},
		{"| a | b |\n|---|---|\n| 1 | 2 |\n", "| a | b |\n| --- | --- |\n| 1 | 2 |\n"},
		{"- a\n\n  second\n- b\n", "- a\n\n  second\n\n- b\n"},
		{"x <b>raw</b> y\n", "x <b>raw</b> y\n"},
		{"> > nested\n", "> > nested\n"},
		{"***\n", "___\n"},
	} {
		md, md2 := richRT(t, tc.in)
		if md != tc.want {
			t.Errorf("%q: got %q, want %q", tc.in, md, tc.want)
		}
		if md2 != md {
			t.Errorf("%q: second round trip %q, first %q", tc.in, md2, md)
		}
	}
}

// TestRichMarkdownSpecStable reads every spec example, writes it, and
// checks that reading and writing again changes nothing.
func TestRichMarkdownSpecStable(t *testing.T) {
	for _, file := range []string{"../../radlib/doc/markdown/testdata/spec.txt", "../../radlib/doc/markdown/testdata/gfm-spec.txt"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Skip(err)
		}
		fails, n := 0, 0
		for _, ex := range strings.Split(string(data), strings.Repeat("`", 32)+" example") {
			parts := strings.SplitN(ex, "\n.\n", 2)
			if len(parts) < 2 {
				continue
			}
			src := strings.ReplaceAll(parts[0][strings.Index(parts[0], "\n")+1:], "→", "\t") + "\n"
			n++
			md, md2 := richRT(t, src)
			if md != md2 && fails < 15 {
				fails++
				t.Errorf("%q:\nfirst  %q\nsecond %q", src, md, md2)
			}
		}
		if n < 600 {
			t.Errorf("%s: read %d examples", file, n)
		}
	}
}

// TestRichMarkdownMeaning checks that what the model holds survives: the
// written Markdown renders to the same HTML as the input, for inputs the
// model holds without normalising.
func TestRichMarkdownMeaning(t *testing.T) {
	for _, src := range []string{
		"**bold** _it_ ~~s~~ `c` [l](/u)\n",
		"# h1\n\n## h2\n\npara\n",
		"- a\n- b\n  - c\n    - d\n",
		"> q\n>\n> - x\n",
		"1. one\n2. two\n",
		"![alt](p.png)\n",
	} {
		text, d, _ := richFromMarkdown(src, nil)
		md := d.markdown(text)
		if a, b := markdown.ToHTML([]byte(src), nil), markdown.ToHTML([]byte(md), nil); string(a) != string(b) {
			t.Errorf("%q -> %q\n%s\n%s", src, md, a, b)
		}
	}
}

func TestRichEditsInvariants(t *testing.T) {
	r := rand.New(rand.NewPCG(41, 3))
	pieces := []string{"a", "bc", " ", "\n", "é", "日本", "\u2028", "x\ny", ""}
	for round := 0; round < 300; round++ {
		text, d, _ := richFromMarkdown("**a** _b_ [c](/u) ![p](q)\n\n- x\n- y\n", nil)
		for step := 0; step < 40; step++ {
			a := r.IntN(len(text) + 1)
			b := a + r.IntN(len(text)-a+1)
			for a > 0 && !utf8.RuneStart(text[a%max(1, len(text))]) && a < len(text) {
				a--
			}
			for b < len(text) && !utf8.RuneStart(text[b]) {
				b++
			}
			switch r.IntN(4) {
			case 0, 1:
				s := pieces[r.IntN(len(pieces))]
				ins := richRun{f: TextFormat(r.IntN(16))}
				// Drop U+FFFC as the editor does; keep pictures whole.
				old := text
				text = old[:a] + s + old[b:]
				d.changed(text, a, b, old[a:b], s, ins)
			case 2:
				d.toggle(text, a, b, TextFormat(1<<r.IntN(4)))
			case 3:
				d.setLink(text, a, b, "/x")
			}
			checkRich(t, text, d)
			md := d.markdown(text)
			if md == "" && strings.TrimSpace(text) != "" && !strings.Contains(text, "\uFFFC") {
				t.Fatalf("no Markdown for %q", text)
			}
		}
	}
}

func FuzzRichMarkdown(f *testing.F) {
	f.Add("**a** _b_ [c](/u)\n\n- x\n  - y\n\n> q\n")
	f.Add("| t |\n|---|\n\n```go\nx\n```\n")
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 2048 {
			return
		}
		md, md2 := richRT(t, src)
		if md != md2 {
			t.Errorf("%q:\nfirst  %q\nsecond %q", src, md, md2)
		}
	})
}

// TestRichReviewS3 pins the slice 3 review cases.
func TestRichReviewS3(t *testing.T) {
	// A format across paragraphs keeps a later run.
	text := "ab\ncd ef"
	d := &richDoc{paras: make([]ParagraphFormat, 2)}
	d.runs = []richRun{{start: 6, end: 8, f: FormatItalic}}
	d.toggle(text, 0, 5, FormatBold)
	if r, ok := d.runAt(6); !ok || r.f != FormatItalic {
		t.Errorf("italic lost: %+v", d.runs)
	}
	checkRich(t, text, d)
	for _, tc := range []struct{ in, want string }{
		{"3. c\n4. d\n", "3. c\n4. d\n"},
		{"[a](/u \"tip\") ![p](i.png \"t\")\n", "[a](/u \"tip\") ![p](i.png \"t\")\n"},
		{"```\na\n```\n\n```\nb\n```\n", "```\na\n```\n\n```\nb\n```\n"},
		{"> a\n\n> b\n", "> a\n\n> b\n"},
		{"[a <b>x</b> c](/u)\n", "[a <b>x</b> c](/u)\n"},
		{"**a  \nb**\n", "**a\\\nb**\n"},
		{"-\n  - b\n", "- + b\n"},
	} {
		md, md2 := richRT(t, tc.in)
		if md != tc.want || md2 != md {
			t.Errorf("%q: got %q then %q, want %q", tc.in, md, md2, tc.want)
		}
	}
	// A trailing hard break is not written as a backslash.
	text, d, _ = richFromMarkdown("hello\n", nil)
	text += "\u2028"
	d.changed(text, 5, 5, "", "\u2028", richRun{})
	if md := d.markdown(text); md != "hello\n" {
		t.Errorf("trailing break: %q", md)
	}
	// Deleting a whole heading leaves the next paragraph plain.
	text, d, _ = richFromMarkdown("# Title\n\nbody\n", nil)
	old := text
	text = old[len("Title\n"):]
	d.changed(text, 0, len("Title\n"), old[:len("Title\n")], "", richRun{})
	if d.paras[0].Kind != BlockParagraph {
		t.Errorf("body became %v", d.paras[0].Kind)
	}
	// A picture in a paragraph made code writes its text.
	text, d, _ = richFromMarkdown("see ![p](a.png)\n", nil)
	d.setParas(text, 0, 0, func(f *ParagraphFormat) { f.Kind = BlockCode })
	if md := d.markdown(text); strings.Contains(md, "\uFFFC") || !strings.Contains(md, "see p") {
		t.Errorf("code with picture: %q", md)
	}
	// An edited source block keeps resolving references.
	text, d, _ = richFromMarkdown("| a |\n|---|\n| [x][r] |\n\n[r]: /u\n", nil)
	i := strings.Index(text, "[x]")
	old = text
	text = old[:i] + "y" + old[i:]
	d.changed(text, i, i, "", "y", richRun{})
	if md := d.markdown(text); !strings.Contains(md, "[x](/u)") {
		t.Errorf("edited table lost its reference: %q", md)
	}
}

// TestRichReviewS3b pins the second slice 3 review's cases.
func TestRichReviewS3b(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"> intro\n>\n> ```\n> x\n> ```\n", "> intro\n>\n> ```\n> x\n> ```\n"},
		{"[![logo](l.png \"Logo\")](https://x \"Home\")\n", "[![logo](l.png \"Logo\")](https://x \"Home\")\n"},
	} {
		md, md2 := richRT(t, tc.in)
		if md != tc.want || md2 != md {
			t.Errorf("%q: got %q then %q, want %q", tc.in, md, md2, tc.want)
		}
	}
	edit := func(src, at, ins string) string {
		text, d, _ := richFromMarkdown(src, nil)
		i := strings.Index(text, at)
		old := text
		text = old[:i] + ins + old[i:]
		d.changed(text, i, i, "", ins, richRun{})
		return d.markdown(text)
	}
	// Indented blocks are not taken for reference definitions.
	if md := edit("    x := 1\n\n| a |\n|---|\n| b |\n", "| b", "z"); strings.Count(md, "x := 1") != 1 {
		t.Errorf("indented code repeated: %q", md)
	}
	// An unclosed fence in edited source does not take the definitions.
	if md := edit("[d]: https://x\n\n| a |\n|---|\n", "| a", "```go\n"); strings.Contains(md, "[d]:") {
		t.Errorf("definition taken into code: %q", md)
	}
	// Deleting the first item keeps the list's start.
	text, d, _ := richFromMarkdown("5. a\n6. b\n", nil)
	old := text
	text = old[2:]
	d.changed(text, 0, 2, old[:2], "", richRun{})
	if md := d.markdown(text); md != "5. b\n" {
		t.Errorf("list start after deleting the first item: %q", md)
	}
}

// A quote with nothing to write between two lists left two lists that read
// back as one (found by FuzzRichMarkdown).
func TestRichMarkdownBlankQuoteBetweenLists(t *testing.T) {
	for _, in := range []string{"-\n>\v\n*", "- a\n\n>\v\n- *", "1. a\n\n>\v\n2) b\n"} {
		if md, md2 := richRT(t, in); md != md2 {
			t.Errorf("%q: first %q, second %q", in, md, md2)
		}
	}
}
