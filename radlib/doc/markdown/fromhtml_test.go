package markdown

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/web/html"
)

// fromHTMLOracle checks the promise of FromHTML: the Markdown it writes
// parses back to the tree it built. Autolinks are off on the way back:
// text that looks like a URL becomes a link with them (documented).
func fromHTMLOracle(t *testing.T, src []byte, opt *FromHTMLOptions) []byte {
	t.Helper()
	o := fromHTMLDefaults(opt)
	md, err := FromHTML(src, opt)
	if err != nil {
		t.Fatalf("FromHTML(%q): %v", src, err)
	}
	p := html.Parser{MaxDepth: o.MaxDepth}
	doc := htmlToTree(p.ParseString(string(src)), o)
	var want bytes.Buffer
	RenderHTML(&want, doc, o.Syntax)
	back := *o.Syntax
	back.Autolinks = false
	got := ToHTML(md, &back)
	if !bytes.Equal(got, want.Bytes()) {
		t.Errorf("FromHTML(%q) = %q\nreads as %q\nwant     %q", src, md, got, want.Bytes())
	}
	return md
}

// fromHTMLCanon serializes parsed HTML with white space collapsed
// outside <pre>, for comparing documents that differ only in layout.
func fromHTMLCanon(s string) string {
	var b strings.Builder
	var walk func(n *html.Node, pre bool)
	walk = func(n *html.Node, pre bool) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch c.Type {
			case html.TextNode:
				if pre {
					b.WriteString(c.Data)
				} else if f := strings.Fields(c.Data); len(f) > 0 {
					b.WriteString(strings.Join(f, " "))
				}
			case html.ElementNode:
				b.WriteString("<" + c.Data)
				for _, a := range c.Attr {
					b.WriteString(" " + a.Key + "=" + a.Val)
				}
				b.WriteString(">")
				walk(c, pre || c.Data == "pre")
				b.WriteString("</" + c.Data + ">")
			}
		}
	}
	walk(html.ParseString(s), false)
	return b.String()
}

// fromHTMLHasRaw reports whether Markdown source holds raw HTML, whose
// meaning is the HTML's and need not survive a round trip.
func fromHTMLHasRaw(md string, syn *Options) bool {
	raw := false
	Parse([]byte(md), syn).Walk(func(n *Node, entering bool) bool {
		if n.Kind == HTMLBlock || n.Kind == HTMLInline {
			raw = true
		}
		return true
	})
	return raw
}

// fromHTMLLossy are spec examples without raw HTML that do not round
// trip, by design.
var fromHTMLLossy = map[string]string{
	"testdata/spec.txt 198":     "link title with line breaks: titles are written on one line",
	"testdata/gfm-spec.txt 165": "link title with line breaks: titles are written on one line",
}

// TestFromHTMLSpecRoundTrip converts the HTML of every CommonMark and
// GFM spec example back to Markdown. The Markdown must always read as
// the tree FromHTML built, and render as the original HTML (up to white
// space) unless the example holds raw HTML.
func TestFromHTMLSpecRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		file string
		opt  func(specExample) *Options
	}{
		{"testdata/spec.txt", func(specExample) *Options { return &CommonMark }},
		{"testdata/gfm-spec.txt", gfmOptions},
		{"testdata/extensions.txt", func(specExample) *Options { return &GFM }},
	} {
		same, raw := 0, 0
		for _, e := range readSpec(t, tc.file) {
			syn := tc.opt(e)
			h1 := ToHTML([]byte(e.md), syn)
			md := fromHTMLOracle(t, h1, &FromHTMLOptions{Syntax: syn})
			h2 := ToHTML(md, syn)
			key := fmt.Sprintf("%s %d", tc.file, e.n)
			switch {
			case fromHTMLCanon(string(h1)) == fromHTMLCanon(string(h2)):
				same++
			case fromHTMLHasRaw(e.md, syn):
				raw++
			case fromHTMLLossy[key] != "":
			case strings.Contains(e.md, "[^"):
				// Footnotes come back as plain links and a list.
			default:
				t.Errorf("%s (%s) does not round trip:\n%q\n%q\n%q", key, e.section, h1, md, h2)
			}
		}
		t.Logf("%s: %d round trip, %d with raw HTML differ", tc.file, same, raw)
	}
}

func TestFromHTMLCases(t *testing.T) {
	gfm := &FromHTMLOptions{}
	cm := &FromHTMLOptions{Syntax: &CommonMark}
	keep := &FromHTMLOptions{KeepUnknown: true}
	for _, tc := range []struct {
		html string
		opt  *FromHTMLOptions
		want string
	}{
		{"<h1>Title</h1><p>Some <b>bold</b>, <i>italic</i> and <code>code</code>.</p>", gfm,
			"# Title\n\nSome **bold**, *italic* and `code`.\n"},
		{"<p>a<br>b<br/>  c</p>", gfm, "a\\\nb\\\nc\n"},
		{"<p>  lots   of\n\tspace  </p>", gfm, "lots of space\n"},
		{"<p>1. not a list</p><p># not a heading</p><p>- not an item</p><p>> no quote</p>", gfm,
			"1\\. not a list\n\n\\# not a heading\n\n\\- not an item\n\n\\> no quote\n"},
		{"<p>*a* _b_ `c` [d](e) &lt;x&gt; &amp;copy; a|b ~c~</p>", gfm,
			"\\*a\\* \\_b\\_ \\`c\\` \\[d\\](e) \\<x> \\&copy; a|b \\~c\\~\n"},
		{"<p>snake_case and 2*3</p>", gfm, "snake_case and 2\\*3\n"},
		{"<p>a ~b~ c</p>", cm, "a ~b~ c\n"},
		{"<p>foo<em>bar</em>baz <em> sp </em>x</p>", gfm, "foo*bar*baz *sp* x\n"},
		{"<p><strong><em>x</em></strong> <em><strong>y</strong></em></p>", gfm, "**_x_** *__y__*\n"},
		{"<p>a<em>.b</em></p>", gfm, "a<em>.b</em>\n"},
		{"<p><a href=\"/u v\" title='say \"hi\"'>link</a> <img src=\"i.png\" alt=\"[alt]\"></p>", gfm,
			"[link](</u v> \"say \\\"hi\\\"\") ![\\[alt\\]](i.png)\n"},
		{"<p><a href=\"/a(b)\">x</a></p>", gfm, "[x](/a\\(b\\))\n"},
		{"<p><code>a`b</code> <code>`</code> <code> x </code></p>", gfm, "``a`b`` `` ` `` `  x  `\n"},
		{"<pre>a := 1<br>b := 2</pre>", gfm, "```\na := 1\nb := 2\n```\n"},
		{"<pre><div>one</div><div><br></div><div><span>two</span></div>three<br></pre>", gfm,
			"```\none\n\ntwo\nthree\n```\n"},
		{"<pre><table><tbody><tr><td>1 </td><td>x</td></tr><tr><td>2 </td><td>y</td></tr></tbody></table></pre>", gfm,
			"```\n1 x\n2 y\n```\n"},
		{"<p><code>a<br>b</code></p>", gfm, "`a b`\n"},
		{"<pre><code class=\"language-go\">x := 1\n```\n</code></pre>", gfm, "````go\nx := 1\n```\n````\n"},
		{"<ul><li>a</li><li>b<ul><li>c</li></ul></li></ul><ol start=\"3\"><li>x</li><li>y</li></ol>", gfm,
			"- a\n- b\n  - c\n\n3. x\n4. y\n"},
		{"<ul><li><p>a</p></li><li><p>b</p></li></ul>", gfm, "- a\n\n- b\n"},
		{"<ul><li>a</li></ul><ul><li>b</li></ul>", gfm, "- a\n\n+ b\n"},
		{"<ul><li><input type=checkbox checked> done</li><li><input type=checkbox> todo</li></ul>", gfm,
			"- [x] done\n- [ ] todo\n"},
		{"<ul><li><input type=checkbox checked> done</li></ul>", cm, "- done\n"},
		{"<blockquote><p>q</p><blockquote><p>qq</p></blockquote></blockquote>", gfm, "> q\n>\n> > qq\n"},
		{"<table><tr><th align=right>a|b</th><th>c</th></tr><tr><td>1</td></tr></table>", gfm,
			"| a\\|b | c |\n| --: | --- |\n| 1 |  |\n"},
		{"<table><tr><td>a</td><td>b</td></tr></table>", cm, "a | b\n"},
		{"<p>x<sup>2</sup> <u>u</u></p>", gfm, "x2 u\n"},
		{"<p>x<sup>2</sup> <u onclick=\"evil()\" class=a>u</u></p>", keep, "x<sup>2</sup> <u class=\"a\">u</u>\n"},
		{"<details><summary>S</summary><p>body</p></details>", keep,
			"<details>\n\n<summary>\n\nS\n\n</summary>\n\nbody\n\n</details>\n"},
		{"<script>alert(1)</script><style>p{}</style><p>ok</p>", keep, "ok\n"},
		{"<p><del>gone</del></p>", gfm, "~~gone~~\n"},
		{"<p><del>gone</del></p>", cm, "gone\n"},
		{"<h2>Tag #</h2><h3>#</h3>", gfm, "## Tag \\#\n\n### \\#\n"},
		{"<hr><p>after</p>", gfm, "***\n\nafter\n"},
		{"<b style=\"font-weight:normal\"><p>one</p><p>two</p></b>", gfm, "one\n\ntwo\n"},
		{"<div>line 1</div><div>line 2</div>", gfm, "line 1\n\nline 2\n"},
		{"<a href=\"u\"><div>card</div><div>text</div></a>", gfm, "[card\\\ntext](u)\n"},
		{"<p>q: <q>hi</q></p>", gfm, "q: \u201chi\u201d\n"},
		{"<ul><li>[x] not a task</li></ul>", gfm, "- \\[x\\] not a task\n"},
		{"", gfm, ""},
	} {
		got := fromHTMLOracle(t, []byte(tc.html), tc.opt)
		if string(got) != tc.want {
			t.Errorf("FromHTML(%q)\n got %q\nwant %q", tc.html, got, tc.want)
		}
	}
}

func FuzzFromHTML(f *testing.F) {
	for _, file := range []string{"testdata/spec.txt", "testdata/gfm-spec.txt"} {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for i, e := range readSpecData(string(data)) {
			if i%3 == 0 {
				f.Add(ToHTML([]byte(e.md), &GFM), uint8(i))
			}
		}
	}
	f.Add([]byte("<p>a<em>.b</em>c<strong><em>d</em></strong>_e<i>f</i>_</p>"), uint8(0))
	f.Add([]byte("<ul><li>a<p>b</p><ol start=2><li>c</ol></ul><table><tr><td>|<code>`|`</code></table>"), uint8(1))
	f.Fuzz(func(t *testing.T, src []byte, flags uint8) {
		if len(src) > 4096 {
			return
		}
		opt := &FromHTMLOptions{KeepUnknown: flags&1 != 0, MaxDepth: int(flags>>4) * 4}
		if flags&2 != 0 {
			opt.Syntax = &CommonMark
		}
		fromHTMLOracle(t, src, opt)
	})
}

// fromHTMLRandom builds random HTML from the elements FromHTML maps and
// text full of Markdown punctuation.
func fromHTMLRandom(r *rand.Rand, depth int) string {
	texts := []string{"*", "**", "_", "__", "a", "b2", " ", "  ", "1.", "2)", "#", "-", "+", "=", "`", "``", "\\", "&amp;", "&amp;amp;",
		"&lt;", "&lt;a&gt;", "[", "]", "!", "|", "~", "~~", ":", ">", "\u00a0", "é", "(", ")", "\"", "'", "\n", "\t", ".", ",", "x_y",
		"&#42;", "<br>", "<!-- c -->", "<wbr>", "***", "---", "- a", "1. b", "[x]", "<", "&amp;#1;", "\u3000", "a*b", "_c_"}
	var b strings.Builder
	n := 1 + r.IntN(4)
	for i := 0; i < n; i++ {
		if depth > 5 || r.IntN(3) == 0 {
			b.WriteString(texts[r.IntN(len(texts))])
			continue
		}
		inner := func() string { return fromHTMLRandom(r, depth+1) }
		switch r.IntN(22) {
		case 0:
			b.WriteString("<p>" + inner() + "</p>")
		case 1:
			b.WriteString("<em>" + inner() + "</em>")
		case 2:
			b.WriteString("<strong>" + inner() + "</strong>")
		case 3:
			b.WriteString("<code>" + inner() + "</code>")
		case 4:
			b.WriteString(`<a href="` + texts[r.IntN(len(texts))] + `" title="` + texts[r.IntN(len(texts))] + `">` + inner() + "</a>")
		case 5:
			b.WriteString(`<img src="` + texts[r.IntN(len(texts))] + `" alt="` + texts[r.IntN(len(texts))] + `">`)
		case 6:
			b.WriteString("<ul><li>" + inner() + "</li><li>" + inner() + "</li></ul>")
		case 7:
			b.WriteString(fmt.Sprintf(`<ol start="%d"><li>%s</li></ol>`, r.IntN(3), inner()))
		case 8:
			b.WriteString("<blockquote>" + inner() + "</blockquote>")
		case 9:
			b.WriteString("<pre>" + inner() + "</pre>")
		case 10:
			b.WriteString(fmt.Sprintf("<h%d>%s</h%d>", 1+r.IntN(6), inner(), 1+r.IntN(6)))
		case 11:
			b.WriteString("<br>")
		case 12:
			b.WriteString("<table><tr><th>" + inner() + "</th><th>" + inner() + "</th></tr><tr><td>" + inner() + "</td></tr></table>")
		case 13:
			b.WriteString("<del>" + inner() + "</del>")
		case 14:
			b.WriteString("<sup>" + inner() + "</sup>")
		case 15:
			b.WriteString("<div>" + inner() + "</div>")
		case 16:
			b.WriteString("<i>" + inner() + "</i><b>" + inner() + "</b>")
		case 17:
			b.WriteString("<ul><li><input type=checkbox>" + inner() + "</li></ul>")
		case 18:
			b.WriteString("<hr>")
		case 19:
			b.WriteString("<li><p>" + inner() + "</p>" + inner() + "</li>")
		case 20:
			b.WriteString("<dl><dt>" + inner() + "</dt><dd>" + inner() + "</dd></dl>")
		default:
			b.WriteString("<span>" + inner() + "</span>")
		}
	}
	return b.String()
}

// TestFromHTMLRandom checks the round-trip promise on random documents.
func TestFromHTMLRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(514, 1))
	n := 8000
	if testing.Short() {
		n = 600
	} else if testutil.RaceEnabled {
		n = 1500
	}
	opts := []*FromHTMLOptions{{}, {Syntax: &CommonMark}, {KeepUnknown: true}}
	for i := 0; i < n && !t.Failed(); i++ {
		fromHTMLOracle(t, []byte(fromHTMLRandom(r, 0)), opts[i%len(opts)])
	}
}

func TestFromHTMLLimits(t *testing.T) {
	if _, err := FromHTML([]byte("<p>0123456789</p>"), &FromHTMLOptions{MaxBytes: 10}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("input over MaxBytes: err %v", err)
	}
	// Escaping doubles this text: the output is over the bound, the
	// input not.
	src := "<p>" + strings.Repeat("*", 100) + "</p>"
	if _, err := FromHTML([]byte(src), &FromHTMLOptions{MaxBytes: 150}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("output over MaxBytes: err %v", err)
	}
	if md, err := FromHTML([]byte(src), &FromHTMLOptions{MaxBytes: -1}); err != nil || len(md) != 201 {
		t.Errorf("no limit: %d bytes, %v", len(md), err)
	}

	// A tree deeper than MaxDepth, built by hand (the parser stops at
	// its own depth): the deep part is text, without deep recursion.
	root := &html.Node{Type: html.ElementNode, Data: "div", Namespace: html.HTMLNS}
	n := root
	for i := 0; i < 100000; i++ {
		e := &html.Node{Type: html.ElementNode, Data: "blockquote", Namespace: html.HTMLNS}
		if i%2 == 1 {
			e.Data = "em"
		}
		n.AppendChild(e)
		n = e
	}
	n.AppendChild(&html.Node{Type: html.TextNode, Data: "deep *text*"})
	md, err := FromHTMLNode(root, &FromHTMLOptions{MaxDepth: 20})
	if err != nil || !bytes.HasSuffix(md, []byte(`deep \*text\*`+"\n")) || bytes.Count(md, []byte(">")) != 10 {
		t.Errorf("deep tree: %q, %v", md, err)
	}
	md, err = FromHTMLNode(root, nil)
	if err != nil || !bytes.HasSuffix(md, []byte(`deep \*text\*`+"\n")) {
		t.Errorf("deep tree, default depth: %v", err)
	}

	// Cells added for colspan count against MaxPaddedCells.
	wide := "<table><tr>" + strings.Repeat(`<td colspan="1000">x</td>`, 100) + "</tr></table>"
	md, err = FromHTML([]byte(wide), nil)
	if err != nil || bytes.HasPrefix(md, []byte("|")) {
		t.Errorf("wide table: %.40q, %v", md, err)
	}
	syn := GFM
	syn.MaxPaddedCells = -1
	md, err = FromHTML([]byte(wide), &FromHTMLOptions{Syntax: &syn})
	if err != nil || bytes.Count(md, []byte("|")) < 2*100000 {
		t.Errorf("wide table without limit: %.40q, %v", md, err)
	}
}

// TestFromHTMLLinear checks that pathological inputs convert in linear
// time: many text nodes in one paragraph, deep nesting, many inline
// elements and wide tables.
func TestFromHTMLLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	for _, tc := range []struct {
		name string
		gen  func(n int) string
	}{
		{"texts", func(n int) string { return "<p>" + strings.Repeat("a<wbr>&lt;<!---->", n) }},
		{"emphasis", func(n int) string { return "<p>" + strings.Repeat("<em>a</em><b>b</b>", n) }},
		{"nesting", func(n int) string {
			return strings.Repeat("<blockquote><ul><li>", 100) + strings.Repeat("<p>x</p>", n)
		}},
		{"inline nesting", func(n int) string { return strings.Repeat("<span><b><i>x", n) }},
		{"cells", func(n int) string { return "<table><tr>" + strings.Repeat("<td>a</td>", n) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.CheckGrowth(t, 4000, 32000, 1.6, func(n int) func() {
				src := []byte(tc.gen(n))
				return func() {
					if _, err := FromHTML(src, nil); err != nil {
						t.Fatal(err)
					}
				}
			})
		})
	}
}

// TestTaskMarkerWritten pins that a task marker must be written with a
// literal "[", as cmark-gfm matches it on the source line.
func TestTaskMarkerWritten(t *testing.T) {
	for src, want := range map[string]string{
		"- [x] a\n":     "<ul>\n<li><input type=\"checkbox\" checked=\"\" disabled=\"\" /> a</li>\n</ul>\n",
		"- \\[x\\] a\n": "<ul>\n<li>[x] a</li>\n</ul>\n",
		"- &#91;x] a\n": "<ul>\n<li>[x] a</li>\n</ul>\n",
	} {
		if got := string(ToHTML([]byte(src), nil)); got != want {
			t.Errorf("%q: got %q, want %q", src, got, want)
		}
	}
}
