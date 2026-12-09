package markdown

import (
	"strings"
	"testing"
	"time"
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
		if n.End > n.Start && (n.Start < 0 || n.End > len(src)) {
			t.Fatalf("%v: range %d..%d outside source of %d bytes", n.Kind, n.Start, n.End, len(src))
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
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		for _, o := range []*Options{&CommonMark, &GFM, {Smart: true, SafeHTML: true, HardBreaks: true}} {
			doc := Parse(src, o)
			checkTree(t, src, doc)
			var b strings.Builder
			if err := RenderHTML(&b, doc, o); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// TestPathologicalIndentedLists covers a 3500-deep indented nested list
// (12 MB). Every line rescanned its leading whitespace once per open
// container, which made the parse cubic in depth: 13.9 s before the fix,
// 0.3 s after (4.3-5.0 s under -race). The 2 s limit leaves room for a
// loaded machine and is still 7x below the old time.
func TestPathologicalIndentedLists(t *testing.T) {
	if testing.Short() {
		t.Skip("large input")
	}
	src := buildNestedLists(3500)
	start := time.Now()
	var b strings.Builder
	RenderHTML(&b, Parse([]byte(src), nil), nil)
	if d := time.Since(start); d > 2*time.Second*raceTimeScale {
		t.Errorf("indented nested lists: took %v", d)
	}
}

// TestPathologicalEmphasisBeforeLinks covers "*[a](b)" repeated 150000
// times. Closing a link with no delimiters inside it walked the whole
// delimiter stack, which made the parse quadratic: 66.7 s before the fix,
// 0.44 s after. The 2 s limit (times raceTimeScale) is far below the old
// time.
func TestPathologicalEmphasisBeforeLinks(t *testing.T) {
	if testing.Short() {
		t.Skip("large input")
	}
	src := strings.Repeat("*[a](b)", 150000)
	start := time.Now()
	var b strings.Builder
	RenderHTML(&b, Parse([]byte(src), nil), nil)
	if d := time.Since(start); d > 2*time.Second*raceTimeScale {
		t.Errorf("emphasis before links: took %v", d)
	}
}

// TestPathological runs the inputs from cmark's pathological tests, which
// made naive parsers quadratic or worse. Each must parse and render in
// under a second; the race detector slows code 2 to 20 times, so under
// it the budget is ten seconds. Every case is linear: a quadratic or
// cubic one at these sizes takes many times the budget (deeply nested
// lists, depth 2000 or 4 MB, took 2.7 s before findNextNonspace cached
// its result; it now takes under 0.1 s).
func TestPathological(t *testing.T) {
	n := 30000
	depth := 2000
	if testing.Short() {
		n, depth = 5000, 500
	}
	budget := time.Second
	if raceEnabled {
		budget = 10 * time.Second
	}
	r := strings.Repeat
	cases := map[string]string{
		"nested strong emph":        r("*a **a ", n/10) + "b" + r(" a** a*", n/10),
		"many emph closers":         "a" + r("a*", n),
		"many emph openers":         "a" + r("*a", n),
		"many link closers":         "a" + r("]", n),
		"many link openers":         r("[", n) + "a",
		"mismatched openers":        r("*a_ ", n),
		"cmark issue 172":           r("a**b", n) + r("c* ", n),
		"nested brackets":           r("[", n) + "a" + r("]", n),
		"nested block quotes":       r("> ", n) + "a",
		"deeply nested lists":       buildNestedLists(depth),
		"backticks":                 buildBackticks(2000),
		"unclosed links A":          r("[a](<b", n),
		"unclosed links B":          r("[a](b", n),
		"unclosed <!--":             "</" + r("<!--", n),
		"unclosed <?":               r("<?", n),
		"tables":                    "a|b\n-|-\n" + r("x|y\n", n),
		"table cells":               "a\n-\n" + r("|", n) + "\n" + r("|", n) + "\n",
		"many references":           buildRefs(n / 3),
		"link openers and emph":     r("[ a_", n),
		"pattern [ (](":             r("[ (](", n),
		"nested inlines":            r("*", n/2) + "a" + r("*", n/2),
		"many footnote refs":        r("[^a]", n) + "\n\n[^a]: b\n",
		"autolinks":                 r("www.a.", n) + " " + r("a@b.", n),
		"hard line breaks":          r("a  \n", n),
		"lazy continuation":         "> " + r("a\n", n),
		"emphasis with underscores": r("_a ", n) + r("b_ ", n),
		"list items on one line":    r("* ", n) + "a",
		"quoted items on one line":  r("> 1. ", n/2) + "a",
		"reference definitions":     r("[a]: u\n", 2*n),
	}
	for name, src := range cases {
		start := time.Now()
		doc := Parse([]byte(src), nil)
		var b strings.Builder
		RenderHTML(&b, doc, nil)
		if d := time.Since(start); d > budget || testing.Verbose() {
			if d > budget {
				t.Errorf("%s: took %v", name, d)
			} else {
				t.Logf("%s: %v", name, d)
			}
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
