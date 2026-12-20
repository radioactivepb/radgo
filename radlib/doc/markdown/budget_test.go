package markdown

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

func countNodes(doc *Node) int {
	n := 0
	doc.Walk(func(*Node, bool) bool { n++; return true })
	return n / 2 // Walk calls fn on entering and on leaving each node
}

// parseBudget parses src and checks that neither the nodes counted by the
// parser nor the nodes in the tree exceed max.
func parseBudget(t *testing.T, src []byte, o *Options, max int) (*Node, *blockParser) {
	t.Helper()
	doc, p := parse(src, o)
	if p.nodes > max {
		t.Errorf("parser counted %d nodes, budget %d", p.nodes, max)
	}
	if n := countNodes(doc); n > max || n > p.nodes {
		t.Errorf("tree has %d nodes, parser counted %d, budget %d", n, p.nodes, max)
	}
	checkTree(t, src, doc)
	return doc, p
}

// TestNodeBudgetCut pins what Parse does at the budget (issue #209).
func TestNodeBudgetCut(t *testing.T) {
	const quoteListSrc = "> a\n> b\n\npara *x*\n\n- c\n- d\n"
	const inlineSrc = "*a* **b** [c](d) e\n\nnext *p*\n"
	const tableSrc = "| a | b |\n|---|---|\n| c | d |\n"
	for _, c := range []struct {
		src  string
		max  int
		want string
	}{
		// Block cuts: the rest of the source, from the block that did
		// not fit, is one plain-text paragraph at the end.
		{quoteListSrc, 6, "<blockquote>\n<p>a\nb</p>\n</blockquote>\n<p>para *x*\n\n- c\n- d</p>\n"},
		{quoteListSrc, 9, "<blockquote>\n<p>a\nb</p>\n</blockquote>\n<p>para *x*</p>\n<p>- c\n- d</p>\n"},
		{quoteListSrc, 12, "<blockquote>\n<p>a\nb</p>\n</blockquote>\n<p>para *x*</p>\n<ul>\n<li>c</li>\n</ul>\n<p>- d</p>\n"},
		{quoteListSrc, 0, "<blockquote>\n<p>a\nb</p>\n</blockquote>\n<p>para <em>x</em></p>\n<ul>\n<li>c</li>\n<li>d</li>\n</ul>\n"},
		{"x\n\n- a\n", 5, "<p>x</p>\n<p>- a</p>\n"}, // no List without its Item
		{"a\nb\n===\n", 4, "<p>a\nb\n===</p>\n"},
		{"a\nb\n===\n", 6, "<p>a\nb</p>\n<p>===</p>\n"},
		{tableSrc, 10, "<p>| a | b |</p>\n<p>|---|---|\n| c | d |</p>\n"},
		{tableSrc, 13, "<table>\n<thead>\n<tr>\n<th>a</th>\n<th>b</th>\n</tr>\n</thead>\n</table>\n<p>| c | d |</p>\n"},
		// Inline cuts: the rest of the block is plain text, later
		// blocks are plain text.
		{inlineSrc, 8, "<p>*a* **b** [c](d) e</p>\n<p>next *p*</p>\n"},
		{inlineSrc, 12, "<p><em>a</em> **b** [c](d) e</p>\n<p>next *p*</p>\n"},
		{inlineSrc, 0, "<p><em>a</em> <strong>b</strong> <a href=\"d\">c</a> e</p>\n<p>next <em>p</em></p>\n"},
		// Autolinks in document order while the budget lasts.
		{"www.a.co www.b.co www.c.co\n", 6, "<p><a href=\"http://www.a.co\">www.a.co</a> www.b.co www.c.co</p>\n"},
		// The least budget is 3: a document, a paragraph and a text.
		{"a\n\nb\n", 1, "<p>a\n\nb</p>\n"},
		{"a\n\nb\n", 3, "<p>a\n\nb</p>\n"},
		{"", 1, ""},
		{"\n\n", 1, ""},
	} {
		o := GFM
		o.MaxNodes = c.max
		limit := max(c.max, 3)
		if c.max == 0 {
			limit = DefaultMaxNodes
		}
		doc, _ := parseBudget(t, []byte(c.src), &o, limit)
		var b strings.Builder
		if err := RenderHTML(&b, doc, &o); err != nil {
			t.Fatal(err)
		}
		if b.String() != c.want {
			t.Errorf("MaxNodes %d, %q:\ngot  %q\nwant %q", c.max, c.src, b.String(), c.want)
		}
	}
}

// TestNodeBudgetTail checks that a block cut keeps every byte of the rest
// of the source, with source offsets, and that the result does not
// depend on anything but the input.
func TestNodeBudgetTail(t *testing.T) {
	src := []byte(strings.Repeat("> q\n\n- a\n  - b\n\n# h\n\n", 50) + "end [x]\n\n[x]: /u\n")
	o := &Options{MaxNodes: 100}
	doc, p := parseBudget(t, src, o, 100)
	last := doc.LastChild
	if last == nil || last.Kind != Paragraph || last.FirstChild == nil || last.FirstChild != last.LastChild {
		t.Fatalf("last block is not a paragraph of one text")
	}
	text := last.FirstChild
	if text.Kind != Text || string(src[text.Start:text.End]) != text.Literal || last.Start != text.Start {
		t.Fatalf("tail text %q at %d..%d does not match the source", text.Literal, text.Start, text.End)
	}
	if !strings.HasSuffix(text.Literal, "end [x]\n\n[x]: /u") {
		t.Errorf("tail %q does not end with the source's end", text.Literal)
	}
	if want := strings.TrimRight(string(src[p.cutAt:]), "\n"); text.Literal != want {
		t.Errorf("tail is %d bytes, want the %d bytes from the cut", len(text.Literal), len(want))
	}
	for c := doc.FirstChild; c != last; c = c.Next {
		if c.End > last.Start {
			t.Errorf("%v at %d..%d overlaps the tail at %d", c.Kind, c.Start, c.End, last.Start)
		}
	}
	h1, h2 := ToHTML(src, o), ToHTML(src, o)
	if string(h1) != string(h2) {
		t.Error("two parses of the same input differ")
	}
}

// TestNodeBudgetNegative checks that a negative MaxNodes means no limit
// and zero the default.
func TestNodeBudgetNegative(t *testing.T) {
	for _, c := range []struct{ opt, want int }{{-1, math.MaxInt}, {0, DefaultMaxNodes}, {2, 3}, {10, 10}} {
		if _, p := parse([]byte("a"), &Options{MaxNodes: c.opt}); p.maxNodes != c.want {
			t.Errorf("MaxNodes %d: bound %d, want %d", c.opt, p.maxNodes, c.want)
		}
	}
	src := []byte(strings.Repeat("> ", 1000) + "a\n")
	doc := Parse(src, &Options{MaxNodes: -1})
	if n := countKind(doc, BlockQuote); n != 1000 {
		t.Errorf("MaxNodes -1: %d block quotes, want 1000", n)
	}
	doc = Parse(src, &Options{MaxNodes: 500})
	if n := countKind(doc, BlockQuote); n != 497 {
		t.Errorf("MaxNodes 500: %d block quotes, want 497", n)
	}
}

// hostile are inputs that make about one node per input byte or more.
var hostile = map[string]func(n int) string{
	"nested quotes":       func(n int) string { return strings.Repeat(">", n) },
	"nested lists":        func(n int) string { return strings.Repeat("1. ", n/3) + "a" },
	"nested footnotes":    func(n int) string { return strings.Repeat("[^a]: ", n/6) },
	"empty items":         func(n int) string { return strings.Repeat("-\n", n/2) },
	"tiny paragraphs":     func(n int) string { return strings.Repeat("a\n\n", n/3) },
	"thematic breaks":     func(n int) string { return strings.Repeat("***\n", n/4) },
	"headings":            func(n int) string { return strings.Repeat("#\n", n/2) },
	"setext headings":     func(n int) string { return strings.Repeat("a\n=\n", n/4) },
	"table cells":         func(n int) string { return "|a|a|a|a|\n|-|-|-|-|\n" + strings.Repeat("|a|a|a|a|\n", n/10) },
	"emphasis":            func(n int) string { return strings.Repeat("*a* ", n/4) },
	"strong":              func(n int) string { return strings.Repeat("**a**", n/5) },
	"links":               func(n int) string { return strings.Repeat("[a](b)", n/6) },
	"escapes":             func(n int) string { return strings.Repeat("\\*", n/2) },
	"line breaks":         func(n int) string { return strings.Repeat("a\\\n", n/3) },
	"code spans":          func(n int) string { return strings.Repeat("`a` ", n/4) },
	"autolinks":           func(n int) string { return strings.Repeat("www.a.co ", n/9) },
	"footnote references": func(n int) string { return strings.Repeat("[^a]", n/4) + "\n\n[^a]: b\n" },
}

// TestNodeBudgetHostile checks that hostile inputs stay within the node
// budget and that the memory Parse allocates follows the budget, not the
// node count the input asks for (issue #209: about 350-500 bytes per
// input byte without a budget).
func TestNodeBudgetHostile(t *testing.T) {
	size := 1 << 20
	if testing.Short() {
		size = 1 << 18
	}
	const budget = 1 << 13
	for name, build := range hostile {
		t.Run(name, func(t *testing.T) {
			src := []byte(build(size))
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			doc, p := parseBudget(t, src, &Options{Tables: true, Autolinks: true, Footnotes: true, Strikethrough: true, MaxNodes: budget}, budget)
			runtime.ReadMemStats(&after)
			alloc := after.TotalAlloc - before.TotalAlloc
			if p.nodes < budget/2 {
				t.Errorf("only %d nodes: the input does not reach the budget", p.nodes)
			}
			// Nodes are about 340 bytes (about 200 on 32-bit systems);
			// the rest is linear in the input: line and content
			// buffers, delimiter and bracket stacks, the inline subject.
			limit := uint64(budget*1024 + len(src)*96)
			t.Logf("%d bytes: %d nodes counted, %d in the tree, %d bytes allocated (limit %d)", len(src), p.nodes, countNodes(doc), alloc, limit)
			// Under -race sync.Pool drops items, so regexp allocates a
			// fresh matcher for every line and the count means nothing.
			if alloc > limit && !testutil.RaceEnabled {
				t.Errorf("Parse allocated %d bytes, want at most %d", alloc, limit)
			}
			var b strings.Builder
			if err := RenderHTML(&b, doc, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestNodeBudgetDefault parses a hostile input with the default budget.
func TestNodeBudgetDefault(t *testing.T) {
	if testing.Short() {
		t.Skip("large input")
	}
	src := []byte(strings.Repeat(">", 1<<20))
	doc, p := parseBudget(t, src, nil, DefaultMaxNodes)
	if n := countKind(doc, BlockQuote); n != DefaultMaxNodes-3 {
		t.Errorf("%d block quotes, want DefaultMaxNodes-3 (%d)", n, DefaultMaxNodes-3)
	}
	t.Logf("%d nodes", p.nodes)
}

// TestNodeBudgetCorpora checks that the test corpora, which include both
// specs, parse the same with the default budget as without one and stay
// far below it.
func TestNodeBudgetCorpora(t *testing.T) {
	files, err := filepath.Glob("testdata/*.*")
	if err != nil || len(files) < 5 {
		t.Fatalf("corpora: %v, %v", files, err)
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range []Options{CommonMark, GFM} {
			_, p := parse(src, &o)
			if p.nodes > DefaultMaxNodes/32 {
				t.Errorf("%s: %d nodes, want at most DefaultMaxNodes/32", f, p.nodes)
			}
			unlimited := o
			unlimited.MaxNodes = -1
			if string(ToHTML(src, &o)) != string(ToHTML(src, &unlimited)) {
				t.Errorf("%s: output differs with the default budget", f)
			}
		}
	}
}
