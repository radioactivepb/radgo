package html

import (
	"runtime/debug"
	"strings"
	"testing"
)

// The ref* functions are the recursive implementations of Text,
// Clone, Descendants and the serializer that the iterative ones
// replaced (#153); the iterative ones must give the same results.

func refText(n *Node) string {
	if n.Type == TextNode || n.Type == CommentNode {
		return n.Data
	}
	var b strings.Builder
	var walk func(*Node)
	walk = func(m *Node) {
		for c := m.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == TextNode {
				b.WriteString(c.Data)
			} else if c.Type == ElementNode {
				walk(c)
			}
		}
	}
	walk(n)
	return b.String()
}

func refDescendants(n *Node, fn func(*Node) bool) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if fn(c) {
			refDescendants(c, fn)
		}
		c = next
	}
}

func refRenderChildren(b *strings.Builder, n *Node) {
	if n.Type == ElementNode && servesAsVoid(n) {
		return
	}
	parent := n
	if n.Content != nil {
		parent = n.Content
	}
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		refRenderNode(b, c, n)
	}
}

func refRenderNode(b *strings.Builder, n, parent *Node) {
	switch n.Type {
	case ElementNode:
		// The start tag is not what changed; reuse it.
		renderOpen(b, n, parent)
		if servesAsVoid(n) {
			return
		}
		refRenderChildren(b, n)
		b.WriteString("</" + n.Data + ">")
	case DocumentNode, DocumentFragmentNode:
		refRenderChildren(b, n)
	default:
		renderOpen(b, n, parent)
	}
}

func refOuter(n *Node) string {
	var b strings.Builder
	if n.Type == DocumentNode || n.Type == DocumentFragmentNode {
		refRenderChildren(&b, n)
	} else {
		refRenderNode(&b, n, n.Parent)
	}
	return b.String()
}

func refInner(n *Node) string {
	var b strings.Builder
	refRenderChildren(&b, n)
	return b.String()
}

// dump is a full structural dump, template contents included.
func dump(n *Node) string {
	var b strings.Builder
	dumpTree(&b, n, 0)
	return b.String()
}

// TestIterativeMatchesRecursive checks Render, Text, Clone and
// Descendants against the recursive versions on every tree of the
// tree-construction tests, at every node.
func TestIterativeMatchesRecursive(t *testing.T) {
	tests := loadTreeTests(t)
	if testing.Short() {
		tests = tests[:len(tests)/4]
	}
	for _, tc := range tests {
		var roots []*Node
		if tc.fragment == "" {
			roots = []*Node{ParseString(tc.data)}
		} else {
			ctx := &Node{Type: ElementNode, Data: strings.TrimPrefix(strings.TrimPrefix(tc.fragment, "svg "), "math "), Namespace: HTMLNS}
			f := &Node{Type: DocumentFragmentNode}
			for _, n := range ParseFragment(tc.data, ctx) {
				f.AppendChild(n)
			}
			roots = []*Node{f}
		}
		for _, root := range roots {
			var all []*Node
			var collect func(*Node)
			collect = func(n *Node) {
				all = append(all, n)
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					collect(c)
				}
				if n.Content != nil {
					collect(n.Content)
				}
			}
			collect(root)
			for _, n := range all {
				if got, want := OuterHTML(n), refOuter(n); got != want {
					t.Fatalf("%q: OuterHTML(%s) = %q, want %q", tc.data, n.Data, got, want)
				}
				if got, want := InnerHTML(n), refInner(n); got != want {
					t.Fatalf("%q: InnerHTML(%s) = %q, want %q", tc.data, n.Data, got, want)
				}
				if got, want := n.Text(), refText(n); got != want {
					t.Fatalf("%q: Text(%s) = %q, want %q", tc.data, n.Data, got, want)
				}
				c := n.Clone(true)
				if got, want := dump(c), dump(n); got != want {
					t.Fatalf("%q: Clone(%s):\n%s\nwant\n%s", tc.data, n.Data, got, want)
				}
				if n.Content != nil {
					if got, want := dump(c.Content), dump(n.Content); got != want {
						t.Fatalf("%q: Clone(%s).Content:\n%s\nwant\n%s", tc.data, n.Data, got, want)
					}
				}
				var got, want []*Node
				i := 0
				skip := func(m *Node) bool { i++; return i%3 != 0 }
				n.Descendants(func(m *Node) bool { got = append(got, m); return skip(m) })
				i = 0
				refDescendants(n, func(m *Node) bool { want = append(want, m); return skip(m) })
				if len(got) != len(want) {
					t.Fatalf("%q: Descendants visited %d nodes, want %d", tc.data, len(got), len(want))
				}
				for k := range got {
					if got[k] != want[k] {
						t.Fatalf("%q: Descendants node %d differs", tc.data, k)
					}
				}
			}
		}
	}
}

// deepTree builds a chain of depth nested elements, with a template
// (whose contents hold the rest of the chain) every so often, and a
// text node at the bottom.
func deepTree(depth int) (root *Node, leaf *Node) {
	root = &Node{Type: DocumentFragmentNode}
	cur := root
	for i := 0; i < depth; i++ {
		e := &Node{Type: ElementNode, Data: "div", Namespace: HTMLNS}
		if i%1000 == 500 {
			e.Data = "template"
			e.Content = &Node{Type: DocumentFragmentNode}
			cur.AppendChild(e)
			cur = e.Content
			continue
		}
		cur.AppendChild(e)
		cur = e
	}
	leaf = &Node{Type: TextNode, Data: "x<"}
	cur.AppendChild(leaf)
	return root, leaf
}

// TestDeepTree runs Render, Text, Clone, Descendants, Find and All on
// a tree far deeper than a small stack allows (#153). With the old
// recursive code it dies with "goroutine stack exceeds limit".
func TestDeepTree(t *testing.T) {
	const depth = 200000
	root, leaf := deepTree(depth)
	// Each recursive level took well over 100 bytes of stack; allow
	// far less than depth*100 so recursion cannot pass.
	// SetMaxStack is process-wide: this test must not be made t.Parallel.
	old := debug.SetMaxStack(4 << 20)
	defer debug.SetMaxStack(old)

	s := OuterHTML(root)
	if !strings.Contains(s, "x&lt;") || !strings.HasSuffix(s, "</div>") {
		t.Errorf("OuterHTML lost content: ...%q", s[len(s)-40:])
	}
	if n := strings.Count(s, "<div>") + strings.Count(s, "<template>"); n != depth {
		t.Errorf("OuterHTML has %d start tags, want %d", n, depth)
	}
	var b strings.Builder
	if err := Render(&b, root); err != nil || b.String() != s {
		t.Errorf("Render differs from OuterHTML (err %v)", err)
	}
	// Text does not enter template contents: only the part above the
	// first template is reached.
	if got := root.FirstChild.Text(); got != "" {
		t.Errorf("Text = %q, want empty (leaf is inside a template)", got)
	}
	c := root.Clone(true)
	if got := OuterHTML(c); got != s {
		t.Error("Clone(true) serializes differently")
	}
	if c.FirstChild == root.FirstChild {
		t.Error("Clone(true) shares nodes")
	}
	n := 0
	root.Descendants(func(*Node) bool { n++; return true })
	if n != 501 { // stops at the first template's element
		t.Errorf("Descendants visited %d nodes, want 501", n)
	}
	// Find and All, on the part below the last template, reach the leaf.
	last := leaf.Parent
	for last.Parent != nil {
		last = last.Parent
	}
	if got := last.Find(func(m *Node) bool { return m.Type == TextNode }); got != leaf {
		t.Errorf("Find = %v, want the leaf", got)
	}
	k := 0
	for range last.All() {
		k++
	}
	if k == 0 {
		t.Error("All visited nothing")
	}
	// A deep chain without templates: Text reaches the bottom.
	plain := &Node{Type: ElementNode, Data: "div", Namespace: HTMLNS}
	cur := plain
	for i := 0; i < depth; i++ {
		e := &Node{Type: ElementNode, Data: "b", Namespace: HTMLNS}
		cur.AppendChild(e)
		cur = e
	}
	cur.AppendChild(&Node{Type: TextNode, Data: "deep"})
	if got := plain.Text(); got != "deep" {
		t.Errorf("Text = %q, want deep", got)
	}
}

// TestDescendantsMutating compares Descendants and All with the
// recursive reference when the callback changes the tree.
func TestDescendantsMutating(t *testing.T) {
	const src = `<div id=r><p id=a><b id=a1>x</b><i id=a2>y</i></p><p id=b><u id=b1>z</u></p><p id=c><s id=c1>w</s></p><span id=d>t</span></div>`
	byID := func(root *Node, id string) *Node {
		return root.Find(func(n *Node) bool { v, _ := n.Attrib("id"); return v == id })
	}
	ops := map[string]func(root, cur *Node){
		"remove current": func(_, cur *Node) { cur.Remove() },
		"remove next sibling": func(_, cur *Node) {
			if cur.NextSibling != nil {
				cur.NextSibling.Remove()
			}
		},
		"move later": func(root, cur *Node) {
			if v, _ := cur.Attrib("id"); v == "a" {
				m := byID(root, "b1")
				m.Remove()
				byID(root, "d").AppendChild(m)
			}
		},
		"unwrap": func(_, cur *Node) {
			if v, _ := cur.Attrib("id"); v == "b" {
				par := cur.Parent
				for cur.FirstChild != nil {
					c := cur.FirstChild
					cur.RemoveChild(c)
					par.InsertBefore(c, cur)
				}
				cur.Remove()
			}
		},
	}
	trace := func(root *Node, op func(root, cur *Node), walk func(*Node, func(*Node) bool)) string {
		var b strings.Builder
		walk(root, func(n *Node) bool {
			if n.Type == ElementNode {
				v, _ := n.Attrib("id")
				b.WriteString(v + " ")
			}
			op(root, n)
			return true
		})
		return b.String() + "| " + OuterHTML(root)
	}
	for name, op := range ops {
		want := trace(ParseString(src), op, refDescendants)
		got := trace(ParseString(src), op, (*Node).Descendants)
		if got != want {
			t.Errorf("%s: Descendants\n got %s\nwant %s", name, got, want)
		}
		all := trace(ParseString(src), op, func(n *Node, fn func(*Node) bool) {
			for d := range n.All() {
				fn(d)
			}
		})
		if all != want {
			t.Errorf("%s: All\n got %s\nwant %s", name, all, want)
		}
	}
}
