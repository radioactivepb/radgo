package markdown

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// mdPayload is a short run of the characters and marks RenderMarkdown
// has to escape, as they stand, backslash-escaped and as character
// references, which put them where no source text could.
func mdPayload(r *rand.Rand) string {
	chars := []string{"!", "\"", "#", "$", "%", "&", "'", "(", ")", "*", "+", ",", "-", ".", "/", ":", ";", "<", "=", ">", "?", "@", "[", "\\", "]", "^", "_", "`", "{", "|", "}", "~", " ", "\t", "\n", "\r", "\v", "\f", "\u00a0", "\u2028", "\u0085", "\u3000", "a", "1", "é", "\x01", "\u200b", "“", "—", "…"}
	words := []string{"a", "1", "1.", "- ", "# ", "> ", "```", "~~~", "---", "===", "* * *", "[x] ", "[ ] ", "|-|", "|a|", ":-:", "[^1]", "[^1]:", "[a]:", "<a>", "</a>", "<!--", "-->", "<div>", "<a@b.c>", "www.a.com", "http://a.com", "a@b.co", "&amp;", "**", "__", "~~", "![", "](", "]()", "\\\\", "  ", "    ", "</pre>", "<pre>", "<?x", "<!X>", ".com", "://", "(c)", "--", "...", "x_y", "a*b"}
	var b strings.Builder
	n := 1 + r.IntN(4)
	for i := 0; i < n; i++ {
		switch r.IntN(4) {
		case 0:
			c := chars[r.IntN(len(chars))]
			for _, x := range c {
				fmt.Fprintf(&b, "&#%d;", x)
			}
		case 1:
			c := chars[r.IntN(len(chars))]
			if strings.ContainsAny(c, "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~") && r.IntN(2) == 0 {
				b.WriteByte('\\')
			}
			b.WriteString(c)
		case 2:
			b.WriteString(words[r.IntN(len(words))])
		default:
			b.WriteString(chars[r.IntN(len(chars))])
		}
	}
	return b.String()
}

// mdStructured builds random Markdown from payloads in every block and
// inline construct, nested.
func mdStructured(r *rand.Rand, depth int) string {
	p := func() string { return mdPayload(r) }
	inline := func() string {
		if depth < 3 && r.IntN(2) == 0 {
			return mdStructured(r, depth+1)
		}
		return p()
	}
	wrap := []func() string{
		func() string { return "*" + inline() + "*" },
		func() string { return "**" + inline() + "**" },
		func() string { return "_" + inline() + "_" },
		func() string { return "~~" + inline() + "~~" },
		func() string { return "~" + inline() + "~" },
		func() string { return "[" + inline() + "](" + p() + ")" },
		func() string { return "[" + inline() + "](<" + p() + "> \"" + p() + "\")" },
		func() string { return "![" + inline() + "](" + p() + " '" + p() + "')" },
		func() string { return "`" + p() + "`" },
		func() string { return "`` " + p() + " ``" },
		func() string { return "<a title=\"" + p() + "\">" },
		func() string { return "<!-- " + p() + "\n" + p() + " -->" },
		func() string { return inline() + "\n" + inline() },
		func() string { return inline() + "\\\n" + inline() },
		func() string { return inline() + inline() },
		func() string { return inline() + " " + inline() },
		func() string { return "[^" + []string{"1", "a", "|", "*", "_1", "x]", "`"}[r.IntN(7)] + "]" },
	}
	blocks := []func() string{
		func() string { return "\n\n# " + inline() + "\n\n" },
		func() string { return "\n\n### " + inline() + " ###\n\n" },
		func() string { return "\n\n" + inline() + "\n===\n\n" },
		func() string { return "\n\n" + inline() + "\n---\n\n" },
		func() string { return "\n\n```" + p() + "\n" + p() + "\n```\n\n" },
		func() string { return "\n\n~~~" + p() + "\n" + p() + "\n~~~\n\n" },
		func() string { return "\n\n    " + p() + "\n\n" },
		func() string { return "\n\n| " + inline() + " | " + inline() + " |\n|:-|-:|\n| " + inline() + " |\n\n" },
		func() string { return "\n\n" + inline() + "\n|-|\n" + inline() + "\n\n" },
		func() string { return "\n\n<div>\n" + p() + "\n\n" },
		func() string { return "\n\n[^" + []string{"1", "a", "_1", "|"}[r.IntN(4)] + "]: " + inline() + "\n\n" },
		func() string { return "\n\n[r" + p() + "]: /u \"" + p() + "\"\n" + inline() + "\n\n" },
		func() string { return "\n- [ ] " + inline() + "\n" },
		func() string { return "\n- " + inline() + "\n- " + inline() + "\n" },
		func() string { return "\n1. " + inline() + "\n" },
		func() string { return "\n> " + inline() + "\n" },
		func() string {
			lines := strings.Split(mdStructured(r, depth+1), "\n")
			first := []string{"- ", "> ", "1. ", "* ", "10) ", "[^1]: "}[r.IntN(6)]
			rest := strings.Repeat(" ", len(first))
			if first == "> " {
				rest = "> "
			}
			if first == "[^1]: " {
				rest = "    "
			}
			for i := range lines {
				if i == 0 {
					lines[i] = first + lines[i]
				} else if r.IntN(6) != 0 {
					lines[i] = rest + lines[i]
				}
			}
			return "\n" + strings.Join(lines, "\n") + "\n"
		},
	}
	var b strings.Builder
	n := 1 + r.IntN(3)
	for i := 0; i < n; i++ {
		if depth < 2 && r.IntN(3) == 0 {
			b.WriteString(blocks[r.IntN(len(blocks))]())
		} else if r.IntN(3) == 0 {
			b.WriteString(p())
		} else {
			b.WriteString(wrap[r.IntN(len(wrap))]())
		}
		if r.IntN(4) == 0 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

func TestRenderMarkdownStructured(t *testing.T) {
	r := rand.New(rand.NewPCG(325, 1))
	n := 12000
	if testing.Short() {
		n = 800
	}
	names := []string{"commonmark", "gfm", "gfm-smart", "gfm-noauto"}
	fails := 0
	for i := 0; i < n && fails < 10; i++ {
		src := mdStructured(r, 0)
		name := names[i%len(names)]
		if d := checkRoundTrip(t, src, roundTripOptions[name]); d != "" {
			fails++
			t.Errorf("structured %d under %s: %q\n%s", i, name, src, d)
		}
	}
}

// TestRenderMarkdownRoundTripCases pins documents RenderMarkdown once
// wrote as other documents (#325 and what fuzzing found with it).
func TestRenderMarkdownRoundTripCases(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"HTML over a line, a quote", "See <a href=\"x\"\n    >here</a>.\n", "See <a href=\"x\"\n    >here</a>.\n"},
		{"HTML over a line, a list", "a <!--\n    - item -->\n", "a <!--\n    - item -->\n"},
		{"HTML over a line, a setext heading", "a <b\nc>\n===\n", "a <b\n    c>\n===\n"},
		{"setext heading ending in a pipe", "a\nb\\|\n---\n", "a\nb\\|\n---\n"},
		{"info of a no-break space", "```&#160;\n```\n", "```&#160;\n```\n"},
		{"info of a form feed", "```&#12;\n```\n", "```&#12;\n```\n"},
		{"info between line separators", "```&#x2028;x&#x2028;\n```\n", "```&#8232;x&#8232;\n```\n"},
		{"header like a delimiter row", "1.\n   |\n-\v\n   -|\n", "1. \\|\n   | \\- |\n   | --- |\n"},
		{"vertical tab before a soft break in emphasis", "&#8;*&#11;\nX*\n", "\b*\v\nX*\n"},
		{"block after a nested quote", "- - >)\n    >\n  ]\n", "- + > )\n    >\n  \\]\n"},
		{"paragraphs a dropped note kept apart", "- a\n  [^x]: ___\n  b\n", "- a\n  [^_1]: ___\n  b\n"},
		{"and quotes, the labels unused", "- > a\n  [^_1]: x\n  > b\n  [^y]:\n  > c[^_2]\n\n[^_2]: n\n", ""},
		{"a list that cannot interrupt a paragraph", "- ?\n  [^x]: ___\n  0. )\n", ""},
		{"a table and a paragraph", "- |a|\n  |-|\n  [^x]: ___\n  b\n", ""},
		{"a paragraph and a setext heading", "- a\n  [^x]: ___\n  b\n  c\n  ===\n", "- a\n  [^_1]: ___\n  b\n  c\n  ===\n"},
		{"a paragraph and an HTML block that cannot interrupt it", "- a\n  [^x]: ___\n  <span>\n", "- a\n  [^_1]: ___\n  <span>\n"},
		{"a paragraph and one that can", "- a\n  <div>\n", "- a\n  <div>\n"},
		{"a nested paragraph and a table", "- - a\n  [^x]: ___\n  |b|\n  |-|\n", "- + a\n  [^_1]: ___\n  | b |\n  | --- |\n"},
		{"two tables", "- |a|\n  |-|\n  [^x]: ___\n  |b|\n  |-|\n", ""},
		{"a table and a setext heading", "- |a|\n  |-|\n  [^x]: ___\n  b\n  c\n  ---\n", ""},
		{"a table and an HTML block", "- |a|\n  |-|\n  [^x]: ___\n  <span>\n", "- | a |\n  | --- |\n  <span>\n"},
		{"a link that would be a definition", "[`]: a b`](x)\n", "[`]: a b`](x)\n"},
		{"a definition but for its line ending", "[`]:`](\n)\n", "[`]:`](\n    <>)\n"},
		{"a task mark before such a link", "- [x] [<!X]:>]()\n", "- [x] [<!X]:>](<>)\n"},
		{"an e-mail autolink like a comment", "a\n[!--@b](mailto:!--@b)\n", "a\n[!--@b](mailto:!--@b)\n"},
		{"and like a processing instruction", "[?x@b](mailto:?x@b)\n", "[?x@b](mailto:?x@b)\n"},
		{"nested emphasis beside digits", "****0***0*0\n", "****0***0*0\n"},
		{"letter before punctuation in emphasis", "&#97;*.*\n", "&#97;*.*\n"},
		{"letters around punctuation in emphasis", "![&#1;~~&~~]()\n![**;**&#98;]()\n", ""},
	} {
		if d := checkRoundTrip(t, tc.src, &GFM); d != "" {
			t.Errorf("%s: %q: %s", tc.name, tc.src, d)
			continue
		}
		var b bytes.Buffer
		if err := RenderMarkdown(&b, Parse([]byte(tc.src), nil), nil); err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if got := treeDump(Parse(b.Bytes(), nil)); got != treeDump(Parse([]byte(tc.src), nil)) {
			t.Errorf("%s: %q was written as %q, another tree:\n%s", tc.name, tc.src, b.String(), got)
		}
		if tc.want != "" && b.String() != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, b.String(), tc.want)
		}
	}
	// A heading of level 3 is one line: raw HTML over two is joined.
	h := &Node{Kind: Heading, Level: 3}
	h.AppendChild(&Node{Kind: HTMLInline, Literal: "<a\nb>"})
	d := &Node{Kind: Document}
	d.AppendChild(h)
	if got := renderMD(t, d, nil); got != "### <a b>\n" {
		t.Errorf("HTML in a level 3 heading: %q", got)
	}
}

// TestRenderMarkdownDroppedDefinitions puts footnote definitions Parse
// drops between blocks of every kind in a tight list item.
func TestRenderMarkdownDroppedDefinitions(t *testing.T) {
	r := rand.New(rand.NewPCG(325, 3))
	blocks := []string{
		"a", "a\nb", "# h", "a\nb\n===", "a\nb\n---", "> q", "|a|\n|-|", "|a|\n|-|\n|c|",
		"- x", "-", "2. x", "1. x", "1.", "<span>", "<div>", "<!-- x -->", "```\nc\n```", "***",
		"- > q", "- |a|\n  |-|", "- a\n  b", "+ - a", "- [ ] t", "[^k]: k", "[^k]: > k", "a[^k]",
	}
	n := 10000
	if testing.Short() {
		n = 1000
	}
	fails := 0
	for i := 0; i < n && fails < 10; i++ {
		var lines []string
		for j := range 2 + r.IntN(2) {
			if j > 0 {
				lines = append(lines, fmt.Sprintf("[^z%d]: ___", j))
			}
			lines = append(lines, strings.Split(blocks[r.IntN(len(blocks))], "\n")...)
		}
		first, rest := "- ", "  "
		if r.IntN(3) == 0 {
			first, rest = "> - ", ">   "
		}
		if r.IntN(4) == 0 {
			first, rest = first+"1. ", rest+"   "
		}
		src := first + strings.Join(lines, "\n"+rest) + "\n"
		if r.IntN(2) == 0 {
			src += rest[:len(rest)-2] + "- z[^k]\n"
		}
		if d := checkRoundTrip(t, src, &GFM); d != "" {
			fails++
			t.Errorf("%q\n%s", src, d)
		}
	}
}
