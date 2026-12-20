package markdown

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestPositions checks the source offsets of common node kinds.
func TestPositions(t *testing.T) {
	src := "# Title *em*\n\nSome `code` and **bold** text\nwith [a link](/u) here.\n\n- one\n- two ~~old~~\n\n```go\nx := 1\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n"
	doc := Parse([]byte(src), nil)
	want := map[Kind][]string{
		Heading:       {"# Title *em*"},
		Emph:          {"*em*"},
		Code:          {"`code`"},
		Strong:        {"**bold**"},
		Link:          {"[a link](/u)"},
		Strikethrough: {"~~old~~"},
		CodeBlock:     {"```go\nx := 1\n```"},
		Item:          {"- one", "- two ~~old~~"},
		TableCell:     {"a", "b", "1", "2"},
	}
	got := map[Kind][]string{}
	doc.Walk(func(n *Node, entering bool) bool {
		if entering {
			if n.Start < 0 || n.End > len(src) || n.Start > n.End {
				t.Errorf("%v: bad range %d..%d", n.Kind, n.Start, n.End)
				return true
			}
			got[n.Kind] = append(got[n.Kind], src[n.Start:n.End])
		}
		return true
	})
	for k, w := range want {
		if strings.Join(got[k], "|") != strings.Join(w, "|") {
			t.Errorf("%v: got %q, want %q", k, got[k], w)
		}
	}
	// Text nodes without escapes or entities map back to their literal.
	doc.Walk(func(n *Node, entering bool) bool {
		if entering && n.Kind == Text && src[n.Start:n.End] != n.Literal {
			t.Errorf("text %q at %d..%d is %q in source", n.Literal, n.Start, n.End, src[n.Start:n.End])
		}
		return true
	})
}

// TestLines checks Node.Line for blocks.
func TestLines(t *testing.T) {
	src := "a\n\n> b\n> c\n\n1. d\n\n   e\n"
	doc := Parse([]byte(src), nil)
	var lines []int
	var kinds []string
	doc.Walk(func(n *Node, entering bool) bool {
		if entering && n.Kind.IsBlock() && n.Kind != Document {
			lines = append(lines, n.Line)
			kinds = append(kinds, n.Kind.String())
		}
		return true
	})
	want := []int{1, 3, 3, 6, 6, 6, 8}
	if len(lines) != len(want) {
		t.Fatalf("got %v %v, want lines %v", kinds, lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("got %v %v, want lines %v", kinds, lines, want)
		}
	}
}

// checkTree verifies tree links and offsets of a parsed document.
func checkTree(t *testing.T, src []byte, doc *Node) {
	t.Helper()
	doc.Walk(func(n *Node, entering bool) bool {
		if !entering {
			return true
		}
		// Every offset is within the source, also for nodes without
		// source text (End <= Start); a caller may slice src with it.
		if n.Start < 0 || n.Start > len(src) || n.End < 0 || n.End > len(src) {
			t.Fatalf("%v: range %d..%d outside source of %d bytes", n.Kind, n.Start, n.End, len(src))
		}
		if n.End < n.Start && (n.Kind == Text || n.Kind == Link) {
			t.Fatalf("%v: range %d..%d ends before it starts", n.Kind, n.Start, n.End)
		}
		if (n.Kind == Link || n.Kind == Text) && inTableCell(n) {
			checkCellText(t, src, n)
		}
		if n.Line < 1 && n.Kind.IsBlock() {
			t.Fatalf("%v: line %d", n.Kind, n.Line)
		}
		for c := n.FirstChild; c != nil; c = c.Next {
			if c.Parent != n {
				t.Fatalf("%v child %v has wrong parent", n.Kind, c.Kind)
			}
			if c.Next == nil && n.LastChild != c {
				t.Fatalf("%v: LastChild mismatch", n.Kind)
			}
			if c.Next != nil && c.Next.Prev != c {
				t.Fatalf("%v: Prev link broken", n.Kind)
			}
		}
		return true
	})
}

func inTableCell(n *Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Kind == TableCell {
			return true
		}
	}
	return false
}

// checkCellText checks that a Text in a table cell, or a Link whose
// text is one Text, covers exactly its Literal in the source when both
// are plain ASCII with no escapes, entities or brackets (radlib-go
// #223: offsets after "\\|" in a cell were one byte early per escape).
func checkCellText(t *testing.T, src []byte, n *Node) {
	t.Helper()
	lit := n.Literal
	if n.Kind == Link {
		c := n.FirstChild
		if c == nil || c != n.LastChild || c.Kind != Text {
			return
		}
		lit = c.Literal
	}
	got := string(src[n.Start:n.End])
	plain := func(s string) bool {
		for i := 0; i < len(s); i++ {
			if b := s[i]; b < ' ' || b > '~' || strings.IndexByte("&\\<[|", b) >= 0 {
				return false
			}
		}
		return true
	}
	if plain(lit) && plain(got) && got != lit {
		t.Fatalf("%v %q in a table cell: source %d..%d is %q", n.Kind, lit, n.Start, n.End, got)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"# h\n\n*a* **b** `c` [d](e) ![f](g)\n",
		"- [ ] t\n- [x] u\n\n1) a\n2) b\n",
		"| a | b |\n|:-|-:|\n| c | d |\n",
		"x[^1]\n\n[^1]: note\n",
		"[^1]: a [^1]\n\n[^1]\n",
		"[^a]\n\n[^a]: x [^b]\n\n[^b]: y [^a]\n",
		"> q\n> > r\n\n```\ncode\n```\n<div>\nhtml\n</div>\n",
		"www.example.com ~~s~~ a@b.co\n",
		"[ref]\n\n[ref]: /u \"t\"\n",
		"\t- a\n  \t- b\r\n\r\n***\n",
		"\"a\" www.a.co",
		"\"a\" www.a.co -- x@y.co &amp; http://b.co\n",
		"- [&#32;] &quot;q&quot; www.a.co\n",
		"| a \\| b www.a.co | c\\|\\|d x@y.co |\n|-|-|\n| \\| www.b.co | e |\n",
		"| a |\n|-|\n| \\| *e* tail www.a.co |\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		budgetGFM := GFM
		budgetGFM.MaxNodes = 24
		smartGFM := GFM
		smartGFM.Smart = true
		for _, o := range []*Options{&CommonMark, &GFM, {Smart: true, SafeHTML: true, HardBreaks: true}, {Tables: true, MaxPaddedCells: 1},
			{MaxNodes: 3}, {Smart: true, MaxNodes: 9}, &budgetGFM, &smartGFM, {Smart: true, Autolinks: true, TaskLists: true, MaxNodes: 12}} {
			doc, p := parse(src, o)
			checkTree(t, src, doc)
			if n := countNodes(doc); p.nodes > p.maxNodes || n > p.maxNodes {
				t.Fatalf("MaxNodes %d: %d nodes counted, %d in the tree", o.MaxNodes, p.nodes, n)
			}
			var b strings.Builder
			if err := RenderHTML(&b, doc, o); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// The pathological tests below check how the parse time grows with the
// input (testutil.CheckGrowth), not how long it takes, so a slow or busy
// machine does not fail them; quadratic or cubic code still does.

// TestPathologicalIndentedLists covers a deeply indented nested list. The
// input is quadratic in the depth (each line is indented two spaces per
// level), so linear parsing grows as depth^2. Every line used to rescan
// its leading whitespace once per open container, which made the parse
// cubic in depth (13.9 s at depth 3500 before the fix, 0.3 s after). From
// depth 175 to 1400 the bound of depth^2.4 allows 147x; the fixed code
// measured 1.7-1.9 (2 is linear in the input), and the cubic code 2.8
// (330x). Larger depths flaked under load: from 350 to 2800 the input
// outgrows the caches, and the fixed code reached 2.59 with other
// processes running (TASKS L28).
func TestPathologicalIndentedLists(t *testing.T) {
	if testing.Short() {
		t.Skip("large input")
	}
	if testutil.RaceEnabled {
		t.Skip("growth timing is skipped under -race")
	}
	testutil.CheckGrowth(t, 175, 1400, 2.4, func(depth int) func() {
		src := []byte(buildNestedLists(depth))
		return func() { parseAndRender(src) }
	})
}

// TestPathologicalEmphasisBeforeLinks covers "*[a](b)" repeated many
// times. Closing a link with no delimiters inside it walked the whole
// delimiter stack, which made the parse quadratic (66.7 s for 150000
// repeats before the fix, 0.44 s after).
func TestPathologicalEmphasisBeforeLinks(t *testing.T) {
	if testing.Short() {
		t.Skip("large input")
	}
	if testutil.RaceEnabled {
		t.Skip("growth timing is skipped under -race")
	}
	testutil.CheckGrowth(t, 5000, 40000, 1.6, func(n int) func() {
		src := []byte(strings.Repeat("*[a](b)", n))
		return func() { parseAndRender(src) }
	})
}

func parseAndRender(src []byte) {
	var b strings.Builder
	RenderHTML(&b, Parse(src, nil), nil)
}

// TestPathological runs the inputs from cmark's pathological tests, which
// made naive parsers quadratic or worse. Each case is built at an eighth
// of its size and at full size, and the parse and render time must grow
// at most as size^1.6: linear code grows 8x (measured up to size^1.4,
// from GC and cache effects), quadratic code 64x (see
// testutil.CheckGrowth). Two cases have inputs quadratic in their size
// parameter and allow size^2.6 instead (deeply nested lists took 2.7 s at
// depth 2000 before findNextNonspace cached its result, cubic in depth;
// it now takes under 0.1 s).
func TestPathological(t *testing.T) {
	n := 30000
	depth := 2000
	if testing.Short() {
		n, depth = 5000, 500
	}
	r := strings.Repeat
	type tc struct {
		size   int
		maxExp float64
		build  func(n int) string
	}
	linear := func(build func(n int) string) tc { return tc{n, 1.6, build} }
	cases := map[string]tc{
		"nested strong emph":        linear(func(n int) string { return r("*a **a ", n/10) + "b" + r(" a** a*", n/10) }),
		"many emph closers":         linear(func(n int) string { return "a" + r("a*", n) }),
		"many emph openers":         linear(func(n int) string { return "a" + r("*a", n) }),
		"many link closers":         linear(func(n int) string { return "a" + r("]", n) }),
		"many link openers":         linear(func(n int) string { return r("[", n) + "a" }),
		"mismatched openers":        linear(func(n int) string { return r("*a_ ", n) }),
		"cmark issue 172":           linear(func(n int) string { return r("a**b", n) + r("c* ", n) }),
		"nested brackets":           linear(func(n int) string { return r("[", n) + "a" + r("]", n) }),
		"nested block quotes":       linear(func(n int) string { return r("> ", n) + "a" }),
		"deeply nested lists":       {depth, 2.6, buildNestedLists},
		"backticks":                 {2000, 2.6, buildBackticks},
		"unclosed links A":          linear(func(n int) string { return r("[a](<b", n) }),
		"unclosed links B":          linear(func(n int) string { return r("[a](b", n) }),
		"unclosed <!--":             linear(func(n int) string { return "</" + r("<!--", n) }),
		"unclosed <?":               linear(func(n int) string { return r("<?", n) }),
		"tables":                    linear(func(n int) string { return "a|b\n-|-\n" + r("x|y\n", n) }),
		"table cells":               linear(func(n int) string { return "a\n-\n" + r("|", n) + "\n" + r("|", n) + "\n" }),
		"many references":           linear(func(n int) string { return buildRefs(n / 3) }),
		"link openers and emph":     linear(func(n int) string { return r("[ a_", n) }),
		"pattern [ (](":             linear(func(n int) string { return r("[ (](", n) }),
		"nested inlines":            linear(func(n int) string { return r("*", n/2) + "a" + r("*", n/2) }),
		"many footnote refs":        linear(func(n int) string { return r("[^a]", n) + "\n\n[^a]: b\n" }),
		"autolinks":                 linear(func(n int) string { return r("www.a.", n) + " " + r("a@b.", n) }),
		"many www autolinks":        linear(func(n int) string { return r("www.a.co ", n) }),
		"hard line breaks":          linear(func(n int) string { return r("a  \n", n) }),
		"lazy continuation":         linear(func(n int) string { return "> " + r("a\n", n) }),
		"emphasis with underscores": linear(func(n int) string { return r("_a ", n) + r("b_ ", n) }),
		"list items on one line":    linear(func(n int) string { return r("* ", n) + "a" }),
		"quoted items on one line":  linear(func(n int) string { return r("> 1. ", n/2) + "a" }),
		"reference definitions":     linear(func(n int) string { return r("[a]: u\n", 2*n) }),
		// Blank lines in deeply nested containers (radlib-go #210): each
		// walked every open container, 24 s for 64 KB of nested items.
		"empty lines in nested lists":     linear(func(n int) string { return r("- ", n/2) + "x" + r("\n", n) }),
		"empty lines in quoted lists":     linear(func(n int) string { return "> " + r("- ", n/2) + "x\n" + r(">\n", n/2) }),
		"space lines in nested lists":     linear(func(n int) string { return r("- ", n/2) + "x\n" + r("   \n", n/2) }),
		"empty lines in nested code":      linear(func(n int) string { return r("- ", n/2) + "```\n" + r("\n", n) }),
		"empty lines in nested refs":      linear(func(n int) string { return r("- ", n/2) + "[a]: u\n" + r("\n", n) }),
		"empty lines in nested footnotes": linear(func(n int) string { return r("[^a]: ", n/4) + "x\n" + r("\n", n) }),
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if testutil.RaceEnabled {
				t.Skip("growth timing is skipped under -race")
			}
			testutil.CheckGrowth(t, c.size/8, c.size, c.maxExp, func(n int) func() {
				src := []byte(c.build(n))
				return func() { parseAndRender(src) }
			})
		})
	}
}

// TestBlankLinesInNestedBlocks checks runs of blank lines in nested
// lists and footnote definitions, where a blank line that follows
// another stops at the first list it reaches (radlib-go #210). The
// expected HTML is what the parser gave before that shortcut.
func TestBlankLinesInNestedBlocks(t *testing.T) {
	tests := []struct {
		src  string
		gfm  bool
		want string
	}{
		// A paragraph of reference definitions closed by the first blank
		// line leaves its item empty; the second blank line closes it.
		{"1. [a]: /u\n\n\n    code\n", false, "<ol>\n<li></li>\n</ol>\n<pre><code>code\n</code></pre>\n"},
		{"- - [a]: /u\n\n\n\n    b\n", false, "<ul>\n<li>\n<ul>\n<li></li>\n</ul>\n<p>b</p>\n</li>\n</ul>\n"},
		// Code and HTML blocks still get every blank line.
		{"- - ```\n\n \n\t\n    ```\n", false, "<ul>\n<li>\n<ul>\n<li>\n<pre><code>\n\n\n</code></pre>\n</li>\n</ul>\n</li>\n</ul>\n"},
		{"- - <!--\n\n\n    -->\n\n\nc\n", false, "<ul>\n<li>\n<ul>\n<li>\n<!--\n\n\n-->\n</li>\n</ul>\n</li>\n</ul>\n<p>c</p>\n"},
		{"- -     code\n\n\n\n        more\n", false, "<ul>\n<li>\n<ul>\n<li>\n<pre><code>code\n\n\n\nmore\n</code></pre>\n</li>\n</ul>\n</li>\n</ul>\n"},
		{"> - a\n>\n>\n>   b\n", false, "<blockquote>\n<ul>\n<li>\n<p>a</p>\n<p>b</p>\n</li>\n</ul>\n</blockquote>\n"},
		{"- a\n\n\n  - b\n\n\n\n    c\n", false, "<ul>\n<li>\n<p>a</p>\n<ul>\n<li>\n<p>b</p>\n<p>c</p>\n</li>\n</ul>\n</li>\n</ul>\n"},
		{"[^a]: [^b]: x\n\n\n        y\n\n[^a] [^b]\n", true, "<p><sup class=\"footnote-ref\"><a href=\"#fn-a\" id=\"fnref-a\" data-footnote-ref>1</a></sup> <sup class=\"footnote-ref\"><a href=\"#fn-b\" id=\"fnref-b\" data-footnote-ref>2</a></sup></p>\n<section class=\"footnotes\" data-footnotes>\n<ol>\n<li id=\"fn-a\">\n<a href=\"#fnref-a\" class=\"footnote-backref\" data-footnote-backref data-footnote-backref-idx=\"1\" aria-label=\"Back to reference 1\">↩</a>\n</li>\n<li id=\"fn-b\">\n<p>x</p>\n<p>y <a href=\"#fnref-b\" class=\"footnote-backref\" data-footnote-backref data-footnote-backref-idx=\"2\" aria-label=\"Back to reference 2\">↩</a></p>\n</li>\n</ol>\n</section>\n"},
	}
	for _, tt := range tests {
		o := &CommonMark
		if tt.gfm {
			o = nil
		}
		src := []byte(tt.src)
		doc := Parse(src, o)
		checkTree(t, src, doc)
		var b strings.Builder
		RenderHTML(&b, doc, o)
		if got := b.String(); got != tt.want {
			t.Errorf("%q:\ngot  %q\nwant %q", tt.src, got, tt.want)
		}
	}
}

func buildNestedLists(depth int) string {
	var b strings.Builder
	for i := 0; i < depth; i++ {
		b.WriteString(strings.Repeat("  ", i))
		b.WriteString("* a\n")
	}
	return b.String()
}

func buildBackticks(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString("e")
		b.WriteString(strings.Repeat("`", i))
	}
	return b.String()
}

func buildRefs(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString("[a]: u\n")
	}
	for i := 0; i < n; i++ {
		b.WriteString("[a] ")
	}
	return b.String()
}
