package markdown

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// treeDump writes the parts of a tree RenderMarkdown promises to keep,
// one node per line, with adjacent Text nodes merged.
func treeDump(doc *Node) string {
	var sb strings.Builder
	var rec func(n *Node, depth int)
	rec = func(n *Node, depth int) {
		for c := n.FirstChild; c != nil; c = c.Next {
			ind := strings.Repeat("  ", depth)
			if c.Kind == Text {
				lit := c.Literal
				for c.Next != nil && c.Next.Kind == Text {
					c = c.Next
					lit += c.Literal
				}
				if lit != "" {
					fmt.Fprintf(&sb, "%stext %q\n", ind, lit)
				}
				continue
			}
			fmt.Fprintf(&sb, "%s%s", ind, c.Kind)
			switch c.Kind {
			case Code, HTMLInline, HTMLBlock, CodeBlock:
				fmt.Fprintf(&sb, " %q", c.Literal)
			}
			switch c.Kind {
			case Heading:
				fmt.Fprintf(&sb, " %d", c.Level)
			case CodeBlock:
				fmt.Fprintf(&sb, " info=%q", c.Info)
			case Link, Image:
				fmt.Fprintf(&sb, " %q %q", c.Destination, c.Title)
			case List:
				fmt.Fprintf(&sb, " ordered=%v start=%d tight=%v", c.List.Ordered, c.List.Start, c.List.Tight)
			case Item:
				fmt.Fprintf(&sb, " task=%v checked=%v", c.Task, c.Checked)
			case Table, TableCell:
				fmt.Fprintf(&sb, " %v", c.Align)
			case FootnoteDefinition, FootnoteReference:
				fmt.Fprintf(&sb, " %q %d", c.Label, c.Index)
			}
			sb.WriteByte('\n')
			rec(c, depth+1)
		}
	}
	rec(doc, 0)
	return sb.String()
}

// dumpDiff shows where two tree dumps first differ.
func dumpDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	i := 0
	for i < len(g) && i < len(w) && g[i] == w[i] {
		i++
	}
	lo := max(0, i-3)
	return fmt.Sprintf("first difference at line %d\ngot:\n%s\nwant:\n%s", i,
		strings.Join(g[lo:min(len(g), i+3)], "\n"), strings.Join(w[lo:min(len(w), i+3)], "\n"))
}

// looseCase reports a documented exception to RenderMarkdown's
// promise, where back may differ from doc:
//   - emphasis written as raw HTML (and, with Autolinks, an autolink in
//     it): then the two must render to the same HTML;
//   - an HTML block starting with spaces, which can join a list before
//     it;
//   - a paragraph starting with a soft break or with two in a row;
//   - an HTML block of types 1 to 5 without its end ("<!--" with no
//     "-->"), which Parse ends at the end of its container but which,
//     written back, runs on;
//   - a list whose first item is empty right after a paragraph in a
//     tight item ("-" there is a setext underline);
//   - a loose list of one item with one block, or two block quotes in
//     a row in a tight item, which Parse makes when it drops an
//     unreferenced footnote definition from the item;
//   - an empty paragraph (Parse makes one of a line holding only a
//     vertical tab or form feed), which has no form;
//   - a paragraph starting with raw HTML, which Parse makes when a link
//     reference definition came first; written alone it can read as an
//     HTML block.
func looseCase(doc, back *Node, opt *Options) bool {
	var a, b bytes.Buffer
	RenderHTML(&a, doc, opt)
	RenderHTML(&b, back, opt)
	if bytes.Equal(a.Bytes(), b.Bytes()) {
		raw := false
		back.Walk(func(n *Node, entering bool) bool {
			if n.Kind == HTMLInline && (n.Literal == "<em>" || n.Literal == "<strong>" || n.Literal == "<del>") {
				raw = true
			}
			return !raw
		})
		if raw {
			return true
		}
	}
	found := false
	doc.Walk(func(n *Node, entering bool) bool {
		switch {
		case n.Kind == HTMLBlock && (strings.HasPrefix(n.Literal, " ") || strings.HasPrefix(n.Literal, "\t")):
			found = true
		case n.Kind == SoftBreak:
			p := prevReal(n)
			found = found || p == nil || p.Kind == SoftBreak || p.Kind == LineBreak
		case n.Kind == HTMLBlock && unterminatedHTML(n.Literal):
			found = true
		case n.Kind == List && n.Prev != nil && n.Prev.Kind == Paragraph && n.FirstChild != nil && n.FirstChild.FirstChild == nil:
			found = true
		case n.Kind == List && !n.List.Tight && n.FirstChild == n.LastChild && (n.FirstChild == nil || n.FirstChild.FirstChild == n.FirstChild.LastChild):
			found = true
		case n.Kind == BlockQuote && n.Prev != nil && n.Prev.Kind == BlockQuote && n.Parent.Kind == Item && n.Parent.Parent.List.Tight:
			found = true
		case n.Kind == Paragraph && firstReal(n) == nil:
			found = true
		case (n.Kind == Paragraph || n.Kind == Heading && hasBreak(n)) && startsHTMLBlock(n):
			found = true
		}
		return !found
	})
	return found
}

// startsHTMLBlock reports content starting with raw HTML that, written
// at the start of a line, starts an HTML block.
func startsHTMLBlock(n *Node) bool {
	c := firstReal(n)
	if c == nil || c.Kind != HTMLInline {
		return false
	}
	line, _, _ := strings.Cut(c.Literal, "\n")
	for x := nextReal(c); x != nil && line == c.Literal; x = nextReal(x) {
		if x.Kind == SoftBreak || x.Kind == LineBreak {
			break
		}
		if x.Kind == Text && strings.Trim(x.Literal, " \t") == "" {
			continue
		}
		line += " x"
		break
	}
	for t := 1; t <= 7; t++ {
		if htmlBlockOpen[t].MatchString(line) {
			return true
		}
	}
	return false
}

// unterminatedHTML reports an HTML block of types 1 to 5 without the
// text that ends it.
func unterminatedHTML(lit string) bool {
	ends := []string{"", "", "-->", "?>", ">", "]]>"}
	for t := 1; t <= 5; t++ {
		if !htmlBlockOpen[t].MatchString(lit) {
			continue
		}
		if t == 1 {
			l := strings.ToLower(lit)
			return !strings.Contains(l, "</script>") && !strings.Contains(l, "</pre>") &&
				!strings.Contains(l, "</style>") && !strings.Contains(l, "</textarea>")
		}
		return !strings.Contains(lit[2:], ends[t])
	}
	return false
}

// strayFootnote reports a FootnoteDefinition that is not a child of
// the document.
func strayFootnote(doc *Node) bool {
	found := false
	doc.Walk(func(n *Node, entering bool) bool {
		if n.Kind == FootnoteDefinition && n.Parent != doc {
			found = true
		}
		return !found
	})
	return found
}

// trimLineEnds takes the white space at line ends out of doc, but not
// before a hard break: RenderMarkdown leaves it out.
func trimLineEnds(doc *Node) {
	doc.Walk(func(n *Node, entering bool) bool {
		if n.Kind == Text && entering {
			if end, hard := lineEnd(n); end && !hard {
				n.Literal = strings.TrimRight(n.Literal, " \t")
			}
		}
		return true
	})
}

// renderMD is RenderMarkdown into a string.
func renderMD(t testing.TB, doc *Node, opt *Options) string {
	t.Helper()
	var b bytes.Buffer
	if err := RenderMarkdown(&b, doc, opt); err != nil {
		t.Fatalf("RenderMarkdown: %v", err)
	}
	return b.String()
}

// checkRoundTrip checks RenderMarkdown's promise on src: the output
// parses to a tree equal to src's, and a second round trip writes the
// same bytes. It returns a description of the first difference, or "".
func checkRoundTrip(t testing.TB, src string, opt *Options) string {
	t.Helper()
	doc := Parse([]byte(src), opt)
	if strayFootnote(doc) {
		// Parse leaves a second definition of a label where it was;
		// written back, it is read as the first one (documented).
		return ""
	}
	before := treeDump(doc)
	var mdb bytes.Buffer
	if err := RenderMarkdown(&mdb, doc, opt); err != nil {
		return fmt.Sprintf("RenderMarkdown: %v\n%s", err, before)
	}
	md := mdb.String()
	if after := treeDump(doc); after != before {
		return "RenderMarkdown changed the tree"
	}
	back := Parse([]byte(md), opt)
	trimLineEnds(doc)
	trimLineEnds(back)
	before = treeDump(doc)
	if got := treeDump(back); got != before {
		if looseCase(doc, back, opt) {
			return ""
		}
		return fmt.Sprintf("wrote %q\n%s", md, dumpDiff(got, before))
	}
	if looseCase(doc, back, opt) {
		return ""
	}
	if md2 := renderMD(t, Parse([]byte(md), opt), opt); md2 != md {
		return fmt.Sprintf("second round trip differs:\n%q\n%q", md, md2)
	}
	return ""
}

// roundTripOptions are the option sets the spec examples run under.
var roundTripOptions = map[string]*Options{
	"commonmark": &CommonMark,
	"gfm":        &GFM,
	"gfm-smart":  {Tables: true, Strikethrough: true, Autolinks: true, TaskLists: true, Footnotes: true, Smart: true},
	"gfm-noauto": {Tables: true, Strikethrough: true, TaskLists: true, Footnotes: true},
}

func TestRenderMarkdownSpecRoundTrip(t *testing.T) {
	for _, file := range []string{"testdata/spec.txt", "testdata/gfm-spec.txt", "testdata/extensions.txt", "testdata/regression.txt"} {
		ex := readSpec(t, file)
		for name, opt := range roundTripOptions {
			fails := 0
			for _, e := range ex {
				if d := checkRoundTrip(t, e.md, opt); d != "" {
					fails++
					if fails <= 10 {
						t.Errorf("%s example %d under %s: %q\n%s", file, e.n, name, e.md, d)
					}
				}
			}
			if fails > 0 {
				t.Logf("%s under %s: %d of %d failed", file, name, fails, len(ex))
			}
		}
	}
}

// mdRandom builds random Markdown from fragments full of block and
// inline markup.
func mdRandom(r *rand.Rand, depth int) string {
	frags := []string{"*", "**", "_", "__", "a", "b2", " ", "  ", "1.", "2)", "#", "-", "+", "=", "`", "``", "\\", "&amp;",
		"&lt;", "<a>", "[", "]", "!", "|", "~", "~~", ":", ">", "\u00a0", "é", "(", ")", "\"", "'", "\n", "\t", ".", "...", "--",
		"x_y", "&#42;", "<!-- c -->", "***", "---", "[x]", "<", "\u3000", "a*b", "_c_", "[l](/u \"t\")", "![i](/p)", "[^1]",
		"www.x.com", "<http://a.b>", "\\\n", "  \n", "&#10;", "&#32;", "\n\n", "[r]", "| a | b |\n|---|:-:|\n| c |",
		"```go\ncode\n```", "    indented", "<div>\nhtml\n</div>", "foo\n===", "bar\n---", "[^1]: note", "[r]: /ref"}
	var b strings.Builder
	n := 1 + r.IntN(5)
	for i := 0; i < n; i++ {
		if depth > 4 || r.IntN(3) == 0 {
			b.WriteString(frags[r.IntN(len(frags))])
			continue
		}
		inner := func() string { return mdRandom(r, depth+1) }
		indent := func(s, first, rest string) string {
			lines := strings.Split(s, "\n")
			for i := range lines {
				if i == 0 {
					lines[i] = first + lines[i]
				} else {
					lines[i] = rest + lines[i]
				}
			}
			return strings.Join(lines, "\n")
		}
		switch r.IntN(12) {
		case 0:
			b.WriteString("\n\n" + inner() + "\n\n")
		case 1:
			b.WriteString("*" + inner() + "*")
		case 2:
			b.WriteString("**" + inner() + "**")
		case 3:
			b.WriteString("~~" + inner() + "~~")
		case 4:
			b.WriteString("[" + inner() + "](" + frags[r.IntN(len(frags))] + ")")
		case 5:
			b.WriteString("\n" + indent(inner(), "- ", "  ") + "\n")
		case 6:
			b.WriteString("\n" + indent(inner(), fmt.Sprintf("%d. ", r.IntN(3)), "   ") + "\n")
		case 7:
			b.WriteString("\n" + indent(inner(), "> ", "> ") + "\n")
		case 8:
			b.WriteString(fmt.Sprintf("\n%s %s\n", strings.Repeat("#", 1+r.IntN(6)), inner()))
		case 9:
			b.WriteString("\n- [ ] " + inner() + "\n- [x] " + inner() + "\n")
		case 10:
			b.WriteString("`" + inner() + "`")
		default:
			b.WriteString("_" + inner() + "_")
		}
	}
	return b.String()
}

func TestRenderMarkdownRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(41, 1))
	n := 8000
	if testing.Short() {
		n = 600
	}
	names := []string{"commonmark", "gfm", "gfm-smart", "gfm-noauto"}
	// The documents are made in one order, then checked in parts that run
	// at once.
	srcs := make([]string, n)
	for i := range srcs {
		srcs[i] = mdRandom(r, 0)
	}
	const parts = 8
	for part := range parts {
		t.Run(fmt.Sprint("part ", part), func(t *testing.T) {
			t.Parallel()
			fails := 0
			for i := part; i < n && fails < 10; i += parts {
				src, name := srcs[i], names[i%len(names)]
				if d := checkRoundTrip(t, src, roundTripOptions[name]); d != "" {
					fails++
					t.Errorf("random %d under %s: %q\n%s", i, name, src, d)
				}
			}
		})
	}
}

func FuzzRenderMarkdown(f *testing.F) {
	for _, file := range []string{"testdata/spec.txt", "testdata/gfm-spec.txt"} {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for i, e := range readSpecData(string(data)) {
			if i%3 == 0 {
				f.Add(e.md, uint8(i))
			}
		}
	}
	// Random documents, and ones that once failed (#325).
	r := rand.New(rand.NewPCG(325, 2))
	for i := 0; i < 200; i++ {
		f.Add(mdStructured(r, 0), uint8(i))
	}
	for i, src := range []string{
		"See <a href=\"x\"\n    >here</a>.\n", "a <!--\n    - item -->\n", "a\nb\\|\n---\n",
		"```&#160;\n```\n", "- a\n  [^x]:\n  b\n", "- - >)\n    >\n  ]\n",
	} {
		f.Add(src, uint8(i))
	}
	names := []string{"commonmark", "gfm", "gfm-smart", "gfm-noauto"}
	f.Fuzz(func(t *testing.T, src string, flags uint8) {
		if len(src) > 4096 {
			return
		}
		name := names[int(flags)%len(names)]
		if d := checkRoundTrip(t, src, roundTripOptions[name]); d != "" {
			t.Errorf("under %s: %q\n%s", name, src, d)
		}
	})
}

// TestRenderMarkdownBuilt checks trees built in code, which can hold
// what Parse never makes.
func TestRenderMarkdownBuilt(t *testing.T) {
	text := func(s string) *Node { return &Node{Kind: Text, Literal: s} }
	para := func(kids ...*Node) *Node {
		p := &Node{Kind: Paragraph}
		for _, k := range kids {
			p.AppendChild(k)
		}
		return p
	}
	doc := func(kids ...*Node) *Node {
		d := &Node{Kind: Document}
		for _, k := range kids {
			d.AppendChild(k)
		}
		return d
	}
	wrap := func(k Kind, kids ...*Node) *Node {
		n := &Node{Kind: k}
		for _, c := range kids {
			n.AppendChild(c)
		}
		return n
	}
	heading := func(level int, kids ...*Node) *Node {
		h := wrap(Heading, kids...)
		h.Level = level
		return h
	}
	for _, tc := range []struct {
		name string
		doc  *Node
		opt  *Options
		want string
	}{
		{"edge spaces", doc(para(text(" a "), &Node{Kind: SoftBreak}, text("\tb\t"))), nil, "&#32;a\n&#9;b\n"},
		{"space at line ends", doc(para(text("a  "), text(" "), &Node{Kind: SoftBreak}, text("b\\ "), &Node{Kind: LineBreak}, text("c"), wrap(Emph, text("d")), text(" \t"))), nil, "a\nb\\ \\\nc*d*\n"},
		{"hash before space from a break", doc(heading(3, text("a #"), &Node{Kind: SoftBreak}, text(" "))), nil, "### a \\#\n"},
		{"space alone", doc(para(text("  ")), para(text("x"), &Node{Kind: SoftBreak}, text("  ")), heading(2, text("a #"), text(" ")), heading(2, text(" "))), nil, "&#32;\n\nx\n&#32;\n\n## a \\#\n\n##\n"},
		{"newline in text", doc(para(text("a\n# b"))), nil, "a&#10;# b\n"},
		{"backslash before newline in text", doc(para(text("a\\\nb"))), nil, "a\\\\&#10;b\n"},
		{"newline in code", doc(para(&Node{Kind: Code, Literal: "a\n# b"})), nil, "`a # b`\n"},
		{"empty destination", doc(para(wrap(Link, text("x")))), nil, "[x](<>)\n"},
		{"strike off", doc(para(wrap(Strikethrough, text("x")))), &CommonMark, "<del>x</del>\n"},
		{"strike on", doc(para(wrap(Strikethrough, text("x")))), &GFM, "~~x~~\n"},
		{"h3 break", doc(func() *Node {
			h := &Node{Kind: Heading, Level: 3}
			h.AppendChild(text("a"))
			h.AppendChild(&Node{Kind: LineBreak})
			h.AppendChild(text("b"))
			return h
		}()), nil, "### a b\n"},
		{"h1 break", doc(func() *Node {
			h := &Node{Kind: Heading, Level: 1}
			h.AppendChild(text("a"))
			h.AppendChild(&Node{Kind: SoftBreak})
			h.AppendChild(text("b"))
			return h
		}()), nil, "a\nb\n===\n"},
		{"task off", doc(func() *Node {
			l := &Node{Kind: List, List: &ListData{Tight: true}}
			it := &Node{Kind: Item, Task: true, Checked: true}
			it.AppendChild(para(text("x")))
			l.AppendChild(it)
			return l
		}()), &CommonMark, "- <input type=\"checkbox\" checked=\"\" disabled=\"\" /> x\n"},
		{"star items keep marker", doc(func() *Node {
			l := &Node{Kind: List, List: &ListData{Tight: true, BulletChar: '*'}}
			it := &Node{Kind: Item}
			it.AppendChild(&Node{Kind: ThematicBreak})
			l.AppendChild(it)
			return l
		}()), nil, "* ___\n"},
	} {
		var b bytes.Buffer
		if err := RenderMarkdown(&b, tc.doc, tc.opt); err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if b.String() != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, b.String(), tc.want)
		}
	}
	// A title with a line ending stays one line.
	l := wrap(Link, text("x"))
	l.Destination, l.Title = "/u", "a\n# b"
	var b bytes.Buffer
	if err := RenderMarkdown(&b, doc(para(l)), nil); err != nil || b.String() != "[x](/u \"a&#10;# b\")\n" {
		t.Errorf("title newline: %q %v", b.String(), err)
	}
	back := Parse(b.Bytes(), nil)
	if got := back.FirstChild.FirstChild.Title; got != "a\n# b" {
		t.Errorf("title read back as %q", got)
	}
}

func TestRenderMarkdownInvalid(t *testing.T) {
	text := func(s string) *Node { return &Node{Kind: Text, Literal: s} }
	mk := func(k Kind, kids ...*Node) *Node {
		n := &Node{Kind: k}
		for _, c := range kids {
			n.AppendChild(c)
		}
		return n
	}
	link := func(kids ...*Node) *Node { return mk(Link, kids...) }
	for name, d := range map[string]*Node{
		"nil":             nil,
		"not a document":  mk(Paragraph, text("x")),
		"link in link":    mk(Document, mk(Paragraph, link(link(text("x"))))),
		"block in inline": mk(Document, mk(Paragraph, mk(Emph, mk(Paragraph, text("x"))))),
		"inline in doc":   mk(Document, text("x")),
		"item in doc":     mk(Document, mk(Item)),
		"para in list":    mk(Document, &Node{Kind: List, List: &ListData{}, FirstChild: nil}),
		"heading 7":       mk(Document, &Node{Kind: Heading, Level: 7}),
		"heading 0":       mk(Document, &Node{Kind: Heading}),
		"empty code":      mk(Document, mk(Paragraph, &Node{Kind: Code})),
		"empty emph":      mk(Document, mk(Paragraph, mk(Emph, text("")))),
		"no list data":    mk(Document, mk(List)),
		"start":           mk(Document, &Node{Kind: List, List: &ListData{Ordered: true, Start: 1e9}}),
		"text children":   mk(Document, mk(Paragraph, mk(Text, text("x")))),
		"row in doc":      mk(Document, mk(TableRow)),
		"unknown kind":    mk(Document, &Node{Kind: 200}),
	} {
		if name == "para in list" {
			d.FirstChild.AppendChild(mk(Paragraph, text("x")))
		}
		var b bytes.Buffer
		err := RenderMarkdown(&b, d, nil)
		if !errors.Is(err, ErrInvalidTree) {
			t.Errorf("%s: err %v, want ErrInvalidTree", name, err)
		}
		if b.Len() != 0 {
			t.Errorf("%s: wrote %q", name, b.String())
		}
	}
}

func TestRenderMarkdownLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	for _, tc := range []struct {
		name string
		gen  func(n int) string
	}{
		{"emphasis run", func(n int) string { return strings.Repeat("*a **b** c*", n) }},
		{"nested emphasis", func(n int) string { return strings.Repeat("*a **", n) + "x" + strings.Repeat("** b*", n) }},
		{"intraword", func(n int) string { return strings.Repeat("foo***bar***baz ", n) }},
		{"lists", func(n int) string { return strings.Repeat("- a\n  - b\n", n) }},
		{"soft breaks", func(n int) string { return strings.Repeat("a \n", n) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.CheckGrowth(t, 4000, 32000, 1.6, func(n int) func() {
				doc := Parse([]byte(tc.gen(n)), nil)
				return func() {
					if err := RenderMarkdown(io.Discard, doc, nil); err != nil {
						t.Fatal(err)
					}
				}
			})
		})
	}
}

// TestRenderMarkdownReview pins cases from the slice 1 review.
func TestRenderMarkdownReview(t *testing.T) {
	// FromHTML keeps its own output: no delimiter reuse there.
	md, err := FromHTML([]byte("<p><em>a<strong>b<em>c</em></strong></em></p>"), nil)
	if err != nil || string(md) != "*a<strong>b<em>c</em></strong>*\n" {
		t.Errorf("FromHTML nested emphasis = %q, %v", md, err)
	}
	// "|" in raw HTML, a footnote label and an autolink in a link in a
	// table cell.
	for _, src := range []string{
		"| a |\n|-|\n| <a title=\"\\|\"> |\n",
		"| [^x\\|y] |\n|-|\n| b |\n\n[^x|y]: n\n",
		"| [<https://a/\\|b>](y) |\n|-|\n| c |\n",
	} {
		if d := checkRoundTrip(t, src, &GFM); d != "" {
			t.Errorf("%q: %s", src, d)
		}
	}
	// Footnotes without the extension: definitions at the end as an
	// ordered list, wherever they stood; a container holding only a
	// definition keeps its marker.
	text := func(s string) *Node { return &Node{Kind: Text, Literal: s} }
	d := &Node{Kind: Document}
	p := &Node{Kind: Paragraph}
	p.AppendChild(text("a"))
	p.AppendChild(&Node{Kind: FootnoteReference, Label: "1", Index: 1})
	p.AppendChild(&Node{Kind: FootnoteReference, Label: "2", Index: 2})
	d.AppendChild(p)
	f1 := &Node{Kind: FootnoteDefinition, Label: "1", Index: 1}
	f1.AppendChild(&Node{Kind: CodeBlock, Literal: "x\n\ny\n"})
	l := &Node{Kind: List, List: &ListData{Ordered: true, Start: 1, Tight: true}}
	it := &Node{Kind: Item}
	it.AppendChild(f1)
	l.AppendChild(it)
	it2 := &Node{Kind: Item}
	it2.AppendChild(&Node{Kind: Paragraph})
	it2.FirstChild.AppendChild(text("b"))
	l.AppendChild(it2)
	d.AppendChild(l)
	f2 := &Node{Kind: FootnoteDefinition, Label: "2", Index: 2}
	f2.AppendChild(&Node{Kind: Paragraph})
	f2.FirstChild.AppendChild(text("two"))
	d.AppendChild(f2)
	out := renderMD(t, d, &CommonMark)
	want := "a<sup>1</sup><sup>2</sup>\n\n" +
		"1.\n2. b\n\n___\n\n1. ```\n   x\n\n   y\n   ```\n\n2. two\n"
	if out != want {
		t.Errorf("footnotes off:\n%q\nwant\n%q", out, want)
	}
	// Parse numbering wins over tree order; the unnumbered duplicate
	// (the second definition of [^1]) is left out.
	doc := Parse([]byte("a[^2] b[^1]\n\n> [^1]: dup\n\n[^1]: one\n[^2]: two\n"), &GFM)
	out = renderMD(t, doc, &CommonMark)
	want = "a<sup>1</sup> b<sup>2</sup>\n\n>\n\n___\n\n1. two\n\n2. dup\n"
	if out != want {
		t.Errorf("footnotes off, Parse order:\n%q\nwant\n%q", out, want)
	}
}

// TestRenderMarkdownBounded checks inputs whose Markdown is far longer
// than their source against Options.MaxMarkdownBytes: the output stays
// within it or the error is ErrTooLarge, and memory follows the limit.
func TestRenderMarkdownBounded(t *testing.T) {
	const size = 32 << 10
	dest := "[a]: /" + strings.Repeat("u", size/2) + "\n\n"
	noTables := CommonMark
	for name, c := range map[string]struct {
		src    string
		render *Options
	}{
		// Lazy continuation lines get every quote's or item's prefix.
		"quotes":     {strings.Repeat("> ", size/4) + "a\n" + strings.Repeat("b\n", size/4), nil},
		"lists":      {strings.Repeat("- ", size/4) + "a\n" + strings.Repeat("b\n", size/4), nil},
		"references": {dest + strings.Repeat("[a]", size/6), nil},
		"emphasis":   {dest + strings.Repeat("**x[a]**y", size/18), nil},
		"cells":      {dest + "|" + strings.Repeat("a|", size/32) + "\n|" + strings.Repeat("-|", size/32) + "\n|" + strings.Repeat("[a]|", size/32), nil},
		"html table": {dest + "|a|\n|-|\n" + strings.Repeat("|[a]|\n", size/12), &noTables},
	} {
		doc := Parse([]byte(c.src), nil)
		o := GFM
		if c.render != nil {
			o = *c.render
		}
		o.MaxMarkdownBytes = 1 << 20
		var out strings.Builder
		var err error
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		err = RenderMarkdown(&out, doc, &o)
		runtime.ReadMemStats(&m1)
		if !errors.Is(err, ErrTooLarge) || out.Len() != 0 {
			t.Errorf("%s: %d bytes of source: %d bytes, %v, want ErrTooLarge", name, len(c.src), out.Len(), err)
		}
		if a := m1.TotalAlloc - m0.TotalAlloc; a > 16<<20 {
			t.Errorf("%s: %d bytes allocated for a limit of 1 MiB", name, a)
		}
	}

	// The limit is exact, zero is the default and negative is none.
	doc := Parse([]byte("> a\nb\n"), nil)
	for limit, ok := range map[int]bool{8: true, 7: false, 0: true, -1: true} {
		var out strings.Builder
		err := RenderMarkdown(&out, doc, &Options{MaxMarkdownBytes: limit})
		if ok != (err == nil) || ok && out.String() != "> a\n> b\n" {
			t.Errorf("limit %d: %q, %v", limit, out.String(), err)
		}
	}
	// Emphasis first tried as raw HTML counts as it is written in the end.
	doc = Parse([]byte("*a**b***"), nil)
	for limit, ok := range map[int]bool{9: true, 8: false} {
		var out strings.Builder
		if err := RenderMarkdown(&out, doc, &Options{MaxMarkdownBytes: limit}); ok != (err == nil) || ok && out.Len() != 9 {
			t.Errorf("limit %d: %q, %v", limit, out.String(), err)
		}
	}
	// 16 KB of source makes 33 MB, over the default.
	big := Parse([]byte(strings.Repeat("> ", 1<<12)+"a\n"+strings.Repeat("b\n", 1<<12)), nil)
	if err := RenderMarkdown(io.Discard, big, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("default limit: %v", err)
	}
	if err := RenderMarkdown(io.Discard, big, &Options{MaxMarkdownBytes: -1}); err != nil {
		t.Errorf("no limit: %v", err)
	}
}
