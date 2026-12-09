package html

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// Hostile-input tests: each input is sized so that a quadratic algorithm
// takes many seconds while a linear one takes milliseconds, and must
// finish within a generous limit even on a loaded machine.

const hostileLimit = 3 * time.Second

func mustBeFast(t *testing.T, name string, f func()) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		t0 := time.Now()
		f()
		if d := time.Since(t0); d > hostileLimit {
			t.Errorf("took %v (limit %v): not linear", d, hostileLimit)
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
