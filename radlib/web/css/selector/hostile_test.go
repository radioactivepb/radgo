package selector

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/web/html"
)

// "li:has(~ li ~ li)" rescanned the siblings before the anchor for every
// candidate: cubic in the number of siblings (55 s for 4,000 items).
func TestHasSiblingChainLinear(t *testing.T) {
	doc := html.ParseString("<ul>" + strings.Repeat("<li>x</li>", 30000))
	for _, sel := range []string{"li:has(~ li ~ li)", "li:has(~ li)", "li:has(+ li ~ li)"} {
		t0 := time.Now()
		got, err := QueryAll(doc, sel)
		if err != nil {
			t.Fatal(err)
		}
		if d := time.Since(t0); d > testutil.Scale(3*time.Second) {
			t.Errorf("%s took %v", sel, d)
		}
		want := 30000 - 1
		if sel == "li:has(~ li ~ li)" || sel == "li:has(+ li ~ li)" {
			want = 30000 - 2
		}
		if len(got) != want {
			t.Errorf("%s matched %d, want %d", sel, len(got), want)
		}
	}
}

func TestHostileSelectorParse(t *testing.T) {
	for name, s := range map[string]string{
		"nested :is":  strings.Repeat(":is(", 100000) + "a" + strings.Repeat(")", 100000),
		"nested :has": strings.Repeat(":has(", 100000) + "a" + strings.Repeat(")", 100000),
		"long":        strings.Repeat("a ", 100000) + "a",
		"list":        strings.Repeat("a,", 100000) + "a",
	} {
		t0 := time.Now()
		Parse(s, nil)
		if d := time.Since(t0); d > testutil.Scale(3*time.Second) {
			t.Errorf("%s took %v", name, d)
		}
	}
}

// countingElement counts tree navigation, which stands for matching
// work without a wall-clock bound.
type countingElement struct {
	e Element
	n *int
}

func (c countingElement) wrap(e Element) Element {
	*c.n++
	if e == nil {
		return nil
	}
	return countingElement{e, c.n}
}

func (c countingElement) Parent() Element      { return c.wrap(c.e.Parent()) }
func (c countingElement) FirstChild() Element  { return c.wrap(c.e.FirstChild()) }
func (c countingElement) PrevSibling() Element { return c.wrap(c.e.PrevSibling()) }
func (c countingElement) NextSibling() Element { return c.wrap(c.e.NextSibling()) }
func (c countingElement) LocalName() string    { return c.e.LocalName() }
func (c countingElement) Namespace() string    { return c.e.Namespace() }
func (c countingElement) IsEmpty() bool        { return c.e.IsEmpty() }
func (c countingElement) EachAttr(fn func(ns, name, value string) bool) {
	c.e.EachAttr(fn)
}

// queryWork runs a query over doc and returns the matches and the
// navigation steps it took.
func queryWork(t *testing.T, doc *html.Node, sel string) (matches, steps int) {
	t.Helper()
	l, err := Parse(sel, nil)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	root := countingElement{HTML(doc), &n}
	l.Select(root, &Context{HTML: true}, func(Element) bool { matches++; return true })
	return matches, n
}

// Regression test for #245: nested :is() with descendant combinators
// cost depth^levels per element. Querying must stay within the square
// of the depth: doubling it may at most about quadruple the work.
func TestNestedIsDescendantQuadratic(t *testing.T) {
	sel := "section"
	for k := 1; k <= 4; k++ {
		sel = ":is(" + sel + " div)"
	}
	for _, withSection := range []bool{false, true} {
		var prev int
		for _, d := range []int{20, 40, 80} {
			src := strings.Repeat("<div>", d)
			if withSection {
				src = "<section>" + src
			}
			got, steps := queryWork(t, html.ParseString(src), sel)
			if want := 0; withSection {
				if want = d - 3; got != want {
					t.Errorf("depth %d with section: %d matches, want %d", d, got, want)
				}
			} else if got != want {
				t.Errorf("depth %d: %d matches, want 0", d, got)
			}
			if prev > 0 && steps > 5*prev {
				t.Errorf("section=%v depth %d: %d steps, %d at half the depth (want at most x5)", withSection, d, steps, prev)
			}
			prev = steps
		}
	}
}

// Regression test for #244: nested :nth-child(... of S) cost siblings^4
// per query. Doubling the siblings may at most about quadruple the work.
func TestNestedNthOfQuadratic(t *testing.T) {
	sel := ":nth-child(odd of :nth-child(odd of :nth-child(odd of p)))"
	want := map[int]int{50: 7, 100: 13, 200: 25}
	var prev int
	for _, n := range []int{50, 100, 200} {
		got, steps := queryWork(t, html.ParseString("<body>"+strings.Repeat("<p>", n)), sel)
		if got != want[n] {
			t.Errorf("%d siblings: %d matches, want %d", n, got, want[n])
		}
		if prev > 0 && steps > 5*prev {
			t.Errorf("%d siblings: %d steps, %d at half as many (want at most x5)", n, steps, prev)
		}
		prev = steps
	}
	// The same with nth-last-child, and a mix with :not().
	l, err := Parse(":nth-last-child(2n of :not(:nth-child(3n of p)))", nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := html.ParseString("<body>" + strings.Repeat("<p>", 9))
	var got []int
	i := 0
	for c := doc.Find(func(n *html.Node) bool { return n.IsHTML("p") }); c != nil; c = c.NextSibling {
		i++
		if l.MatchNode(c) {
			got = append(got, i)
		}
	}
	// Not 3n: 1 2 4 5 7 8; from the end 8,7,5,4,2,1 -> 2nd, 4th, 6th: 7 4 1.
	if want := []int{1, 4, 7}; !slicesEqual(got, want) {
		t.Errorf("nth-last-child(2n of :not(...)) matched %v, want %v", got, want)
	}
}

func slicesEqual(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
