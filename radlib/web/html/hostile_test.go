package html

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Hostile-input tests: each input is sized so that a quadratic algorithm
// takes many seconds while a linear one takes milliseconds, and must
// finish within a generous limit even on a loaded machine.

const hostileLimit = 10 * time.Second

func mustBeFast(t *testing.T, name string, f func()) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		t0 := time.Now()
		f()
		if d, limit := time.Since(t0), testutil.Scale(hostileLimit); d > limit {
			t.Errorf("took %v (limit %v): not linear", d, limit)
		}
	})
}

func TestHostileTokenizer(t *testing.T) {
	const n = 200000
	for name, in := range map[string]string{
		"comment dashes":   "<!--" + strings.Repeat("-a", n),
		"comment bang":     "<!--" + strings.Repeat("--!a", n),
		"comment lt":       "<!--" + strings.Repeat("<!-", n),
		"doctype name":     "<!DOCTYPE " + strings.Repeat("a", n*4),
		"doctype public":   "<!DOCTYPE html PUBLIC \"" + strings.Repeat("a", n*4),
		"doctype system":   "<!DOCTYPE html SYSTEM \"" + strings.Repeat("a", n*4),
		"processing instr": "<?" + strings.Repeat("a ", n),
		"rcdata end tag":   "<title></title" + strings.Repeat("a", n*4),
		"script end tag":   "<script></script" + strings.Repeat("a", n*4),
	} {
		mustBeFast(t, name, func() { ParseString(in) })
	}
}

// The comment, DOCTYPE and processing instruction text must not change.
func TestTokenizerAccumulatedText(t *testing.T) {
	z := NewTokenizerString("<!--a-b--c--!d<!-e<!--x--><!DOCTYPE Ab PUBLIC \"p\" 'q'><?t d?e?><!x\x00y>")
	var got []string
	for {
		tok := z.Next()
		if tok.Type == EOFToken {
			break
		}
		got = append(got, fmt.Sprintf("%v %q %q %q %q", tok.Type, tok.Data, tok.PublicID, tok.SystemID, tok.Value))
	}
	want := []string{
		`Comment "a-b--c--!d<!-e<!--x" "" "" ""`,
		`Doctype "ab" "p" "q" ""`,
		`ProcessingInstruction "t" "" "" "d?e"`,
		"Comment \"x\uFFFDy\" \"\" \"\" \"\"",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestHostileAttributes(t *testing.T) {
	var many, merge, same strings.Builder
	many.WriteString("<div")
	for i := 0; i < 100000; i++ {
		fmt.Fprintf(&many, " a%d=1", i)
	}
	many.WriteString(">")
	for i := 0; i < 60000; i++ {
		fmt.Fprintf(&merge, "<body a%d=1>", i)
	}
	// Formatting elements with many attributes, compared for Noah's Ark.
	one := "<b"
	for i := 0; i < 1500; i++ {
		one += fmt.Sprintf(" a%d=1", i)
	}
	one += ">"
	for i := 0; i < 300; i++ {
		same.WriteString(one)
	}
	mustBeFast(t, "many attributes", func() {
		doc := ParseString(many.String())
		div := findFirst(doc, "div")
		if len(div.Attr) != 100000 {
			t.Errorf("%d attributes", len(div.Attr))
		}
	})
	mustBeFast(t, "merged body attributes", func() {
		doc := ParseString(merge.String())
		if n := len(findFirst(doc, "body").Attr); n != 60000 {
			t.Errorf("%d attributes", n)
		}
	})
	mustBeFast(t, "noah's ark with many attributes", func() { ParseString(same.String()) })
}

func findFirst(n *Node, name string) *Node {
	var out *Node
	n.Descendants(func(c *Node) bool {
		if out == nil && c.IsHTML(name) {
			out = c
		}
		return out == nil
	})
	return out
}

func TestDuplicateAttributes(t *testing.T) {
	var b strings.Builder
	b.WriteString("<p")
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&b, " a%d=%d a%d=dup", i%25, i, i%25)
	}
	b.WriteString(">")
	doc := ParseString(b.String())
	p := findFirst(doc, "p")
	if len(p.Attr) != 25 {
		t.Fatalf("%d attributes", len(p.Attr))
	}
	for i, a := range p.Attr {
		if a.Key != fmt.Sprintf("a%d", i) || a.Val != fmt.Sprint(i) {
			t.Errorf("attr %d = %v", i, a)
		}
	}
}

func TestHostileTextMerge(t *testing.T) {
	mustBeFast(t, "fostered text", func() {
		doc := ParseString("<table>" + strings.Repeat("a<!--c-->", 150000))
		body := findFirst(doc, "body")
		if got := body.FirstChild.Data; len(got) != 150000 {
			t.Errorf("text length %d", len(got))
		}
	})
}

func TestHostileSelectOptions(t *testing.T) {
	mustBeFast(t, "options", func() {
		ParseString("<select><button><selectedcontent></button>" + strings.Repeat("<option>x", 100000))
	})
	mustBeFast(t, "options before selectedcontent", func() {
		ParseString("<select>" + strings.Repeat("<option selected>x", 100000) + "<button><selectedcontent></button>")
	})
}

// TestSelectedContentRule checks the incremental choice of the selected
// option against a scan of the finished select.
func TestSelectedContentRule(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	for i := 0; i < 2000; i++ {
		var b strings.Builder
		b.WriteString("<select><button><selectedcontent></button>")
		for j, n := 0, rnd.Intn(6); j < n; j++ {
			b.WriteString("<option")
			if rnd.Intn(3) == 0 {
				b.WriteString(" selected")
			}
			if rnd.Intn(3) == 0 {
				b.WriteString(" disabled")
			}
			fmt.Fprintf(&b, ">o%d", j)
			if rnd.Intn(4) == 0 {
				b.WriteString("<optgroup>")
			}
		}
		doc := ParseString(b.String())
		sel := findFirst(doc, "select")
		sc := findFirst(doc, "selectedcontent")
		want := ""
		if o := selectedOption(sel); o != nil {
			want = o.Text()
		}
		if got := sc.Text(); got != want {
			t.Fatalf("%q: selectedcontent %q, want %q", b.String(), got, want)
		}
	}
}

// selectedOption approximates the select's selectedness rules while
// parsing: the last option with a selected attribute, else the first
// option that is not disabled.
func selectedOption(sel *Node) *Node {
	var first, chosen *Node
	sel.Descendants(func(c *Node) bool {
		if c.IsHTML("option") && nearestSelect(c) == sel {
			if _, ok := c.Attrib("selected"); ok {
				chosen = c
			}
			if _, dis := c.Attrib("disabled"); first == nil && !dis {
				first = c
			}
		}
		return !c.IsHTML("select")
	})
	if chosen != nil {
		return chosen
	}
	return first
}

func treeDepthAndCount(n *Node) (depth, count int) {
	// Iterative: the tree may be deep.
	type item struct {
		n *Node
		d int
	}
	stack := []item{{n, 0}}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		count++
		if it.d > depth {
			depth = it.d
		}
		for c := it.n.FirstChild; c != nil; c = c.NextSibling {
			stack = append(stack, item{c, it.d + 1})
		}
		if it.n.Content != nil {
			stack = append(stack, item{it.n.Content, it.d + 1})
		}
	}
	return
}

func TestHostileTreeBuilding(t *testing.T) {
	var distinct strings.Builder
	for i := 0; i < 40000; i++ {
		fmt.Fprintf(&distinct, "<div><b a=%d></div>", i)
	}
	cases := map[string]string{
		"deep div":       strings.Repeat("<div>", 300000),
		"deep b":         strings.Repeat("<b>", 300000),
		"deep svg":       strings.Repeat("<svg><g>", 150000),
		"misnested a":    "<a>" + strings.Repeat("<b><div>", 100000) + strings.Repeat("</a>", 100000),
		"misnested b":    strings.Repeat("<b>", 100000) + "<p>" + strings.Repeat("</b>", 100000),
		"b div":          strings.Repeat("<b><div>", 100000) + strings.Repeat("</b>", 100000),
		"table nesting":  strings.Repeat("<table><td>", 100000) + strings.Repeat("</table>", 100000),
		"reopen":         distinct.String() + strings.Repeat("x<br>", 40000),
		"formatting ark": "<b>" + strings.Repeat("<i><u>", 50000) + strings.Repeat("</b></i>", 50000),
	}
	for name, in := range cases {
		mustBeFast(t, name, func() {
			doc := ParseString(in)
			depth, count := treeDepthAndCount(doc)
			// Bounded work means a bounded tree: no more nodes than
			// the input could name, and depth near the stack limit.
			if depth > 3*DefaultMaxDepth {
				t.Errorf("tree depth %d", depth)
			}
			if count > len(in) {
				t.Errorf("%d nodes from %d bytes", count, len(in))
			}
			_ = OuterHTML(doc)
		})
	}
}

func TestMaxDepth(t *testing.T) {
	in := strings.Repeat("<div>", 20) + "x" + strings.Repeat("</div>", 20)
	p := Parser{MaxDepth: 10}
	depth, _ := treeDepthAndCount(p.ParseString(in))
	// html, body and ten stack entries at most (the text node is one
	// level below the deepest element).
	if depth > 13 {
		t.Errorf("depth %d with MaxDepth 10", depth)
	}
	un := Parser{MaxDepth: -1}
	if d, _ := treeDepthAndCount(un.ParseString(in)); d < 22 {
		t.Errorf("unlimited depth %d", d)
	}
	// Void elements and text still work at the limit.
	doc := p.ParseString(strings.Repeat("<div>", 30) + "a<br>b")
	if s := InnerHTML(doc); !strings.Contains(s, "a<br>b") {
		t.Errorf("lost content: %q", s)
	}
}
