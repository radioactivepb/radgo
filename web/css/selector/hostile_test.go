package selector

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/internal/testutil"
	"git.radon.win/radon/radlib-go/web/html"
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
