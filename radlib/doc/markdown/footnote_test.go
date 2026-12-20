package markdown

import (
	"fmt"
	"strings"
	"testing"
)

// TestFootnoteCycle checks that a footnote referring to itself, or two
// footnotes referring to each other, are numbered once instead of
// recursing until the stack overflows. References keep document order:
// the one in the body is reference 1.
func TestFootnoteCycle(t *testing.T) {
	for _, c := range []struct {
		name, src string
		defs      string // label:Index:RefIndex of each definition, in output order
		refs      string // label:Index:RefIndex of each reference, in document order
	}{
		{"self", "[^1]: a [^1]\n\n[^1]\n", "1:1:2", "1:1:1 1:1:2"},
		{"mutual", "[^a]\n\n[^a]: x [^b]\n\n[^b]: y [^a]\n", "a:1:2 b:2:1", "a:1:1 b:2:1 a:1:2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := Parse([]byte(c.src), &GFM)
			var defs, refs []string
			for n := doc.FirstChild; n != nil; n = n.Next {
				if n.Kind == FootnoteDefinition {
					defs = append(defs, fmt.Sprintf("%s:%d:%d", n.Label, n.Index, n.RefIndex))
				}
			}
			// Body first, then the definitions in output order: the
			// order references were numbered in.
			doc.Walk(func(n *Node, entering bool) bool {
				if entering && n.Kind == FootnoteReference {
					refs = append(refs, fmt.Sprintf("%s:%d:%d", n.Label, n.Index, n.RefIndex))
				}
				return true
			})
			if got := strings.Join(defs, " "); got != c.defs {
				t.Errorf("definitions %s, want %s", got, c.defs)
			}
			if got := strings.Join(refs, " "); got != c.refs {
				t.Errorf("references %s, want %s", got, c.refs)
			}
			var b strings.Builder
			if err := RenderHTML(&b, doc, &GFM); err != nil {
				t.Fatal(err)
			}
		})
	}
}
