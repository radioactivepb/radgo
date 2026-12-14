package markdown

import (
	"strings"
	"testing"
)

// TestTextPositions checks the source ranges of GFM autolinks and task
// list text in Text nodes whose Literal differs from their source
// (radlib-go #212): Smart punctuation, entities and backslash escapes
// made the autolinks' offsets point past the end of the source or at the
// wrong bytes.
func TestTextPositions(t *testing.T) {
	o := &Options{Autolinks: true, Smart: true, TaskLists: true}
	for _, c := range []struct {
		src   string
		links []string // source of each Link, in order
		text  string   // source of the first Text, if not ""
	}{
		{`"a" www.a.co`, []string{"www.a.co"}, `"a" `},
		{`'a' "b" www.a.co "c" www.b.co`, []string{"www.a.co", "www.b.co"}, ""},
		{`&amp; www.a.co`, []string{"www.a.co"}, "&amp; "},
		{`\* www.a.co x`, []string{"www.a.co"}, `\* `},
		{`a -- www.a.co/x---y z`, []string{"www.a.co/x---y"}, "a -- "},
		{`www.a.co/&amp;b c`, []string{"www.a.co/&amp;b"}, ""},
		{`"q" x@y.co... mailto:a@b.co`, []string{"x@y.co", "mailto:a@b.co"}, ""},
		{"\"x\" www.a.co  \nnext", []string{"www.a.co"}, ""},
		{"- [&#32;] \"q\" www.a.co", []string{"www.a.co"}, `"q" `},
		{"- [x] &quot;q&quot; www.a.co", []string{"www.a.co"}, "&quot;q&quot; "},
		{"> *\"e\" www.a.co* \"t\" www.b.co", []string{"www.a.co", "www.b.co"}, ""},
	} {
		src := []byte(c.src)
		doc := Parse(src, o)
		checkTree(t, src, doc)
		var links []string
		text := ""
		doc.Walk(func(n *Node, entering bool) bool {
			if !entering {
				return true
			}
			switch {
			case n.Kind == Link:
				links = append(links, c.src[n.Start:n.End])
			case n.Kind == Text && text == "" && n.Parent.Kind != Link:
				text = c.src[n.Start:n.End]
			}
			return true
		})
		if strings.Join(links, "|") != strings.Join(c.links, "|") {
			t.Errorf("%q: links at %q, want %q", c.src, links, c.links)
		}
		if c.text != "" && text != c.text {
			t.Errorf("%q: first text at %q, want %q", c.src, text, c.text)
		}
	}
}
