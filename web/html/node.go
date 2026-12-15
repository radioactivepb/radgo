package html

import (
	"iter"
	"strings"
)

// Namespace URIs used in parsed documents.
const (
	HTMLNS   = "http://www.w3.org/1999/xhtml"
	SVGNS    = "http://www.w3.org/2000/svg"
	MathMLNS = "http://www.w3.org/1998/Math/MathML"
	XLinkNS  = "http://www.w3.org/1999/xlink"
	XMLNS    = "http://www.w3.org/XML/1998/namespace"
	XMLNSNS  = "http://www.w3.org/2000/xmlns/"
)

// NodeType is the kind of a Node.
type NodeType uint8

const (
	// DocumentNode is a document. The zero NodeType is not a valid type.
	DocumentNode NodeType = iota + 1
	// DocumentFragmentNode is a document fragment, such as the result of
	// parsing a fragment.
	DocumentFragmentNode
	// DoctypeNode is a document type declaration.
	DoctypeNode
	// ElementNode is an element.
	ElementNode
	// TextNode is a run of text.
	TextNode
	// CommentNode is a comment.
	CommentNode
	// ProcessingInstructionNode is a processing instruction.
	ProcessingInstructionNode
)

// QuirksMode is a document's compatibility mode (HTML Standard 13.2.6.4.1;
// DOM "document mode").
type QuirksMode uint8

const (
	// NoQuirks is standards mode, the zero value.
	NoQuirks QuirksMode = iota
	// LimitedQuirks is limited-quirks (almost standards) mode.
	LimitedQuirks
	// Quirks is quirks mode.
	Quirks
)

// Node is a node of a parsed document. The tree is a plain linked
// structure that callers may read and modify directly. It has no lock:
// several goroutines may read a tree at once, but not while one
// modifies it.
type Node struct {
	Type NodeType

	Parent, FirstChild, LastChild, PrevSibling, NextSibling *Node

	// Data is the element's local name, the text of a text or comment
	// node, the DOCTYPE name, or a processing instruction's target.
	Data string
	// Namespace is an element's namespace URI (HTMLNS, SVGNS or MathMLNS).
	Namespace string
	// Attr holds an element's attributes in source order.
	Attr []Attribute

	// PublicID and SystemID belong to a DOCTYPE node.
	PublicID, SystemID string
	// Value is a processing instruction's data.
	Value string
	// Content is a template element's template contents, a
	// DocumentFragmentNode. The template's children live there, not
	// under the element itself.
	Content *Node
	// Mode is a document's quirks mode.
	Mode QuirksMode

	onStack int32 // parser bookkeeping: times on the stack of open elements

	// noscriptMarkup marks a noscript element parsed with scripting
	// disabled: its contents are markup, so Render escapes its text
	// instead of writing it raw (HTML 13.3).
	noscriptMarkup bool
}

// AppendChild adds c as the last child of n. c must not have a parent.
func (n *Node) AppendChild(c *Node) {
	if c.Parent != nil || c.PrevSibling != nil || c.NextSibling != nil {
		panic("html: AppendChild called for an attached child Node")
	}
	last := n.LastChild
	if last != nil {
		last.NextSibling = c
	} else {
		n.FirstChild = c
	}
	n.LastChild = c
	c.Parent = n
	c.PrevSibling = last
}

// InsertBefore inserts c as a child of n, before ref (or last if ref is
// nil). c must not have a parent.
func (n *Node) InsertBefore(c, ref *Node) {
	if ref == nil {
		n.AppendChild(c)
		return
	}
	if c.Parent != nil || c.PrevSibling != nil || c.NextSibling != nil {
		panic("html: InsertBefore called for an attached child Node")
	}
	prev := ref.PrevSibling
	if prev != nil {
		prev.NextSibling = c
	} else {
		n.FirstChild = c
	}
	c.PrevSibling = prev
	c.NextSibling = ref
	ref.PrevSibling = c
	c.Parent = n
}

// RemoveChild removes c, a child of n.
func (n *Node) RemoveChild(c *Node) {
	if c.Parent != n {
		panic("html: RemoveChild called for a non-child Node")
	}
	if n.FirstChild == c {
		n.FirstChild = c.NextSibling
	}
	if c.NextSibling != nil {
		c.NextSibling.PrevSibling = c.PrevSibling
	}
	if n.LastChild == c {
		n.LastChild = c.PrevSibling
	}
	if c.PrevSibling != nil {
		c.PrevSibling.NextSibling = c.NextSibling
	}
	c.Parent, c.PrevSibling, c.NextSibling = nil, nil, nil
}

// Remove detaches n from its parent, if any.
func (n *Node) Remove() {
	if n.Parent != nil {
		n.Parent.RemoveChild(n)
	}
}

// IsHTML reports whether n is an HTML element with one of the given local
// names (or any HTML element when no names are given).
func (n *Node) IsHTML(names ...string) bool {
	if n == nil || n.Type != ElementNode || n.Namespace != HTMLNS {
		return false
	}
	if len(names) == 0 {
		return true
	}
	for _, s := range names {
		if n.Data == s {
			return true
		}
	}
	return false
}

// Attrib returns the value of the attribute with the given name (in no
// namespace) and whether it is present.
func (n *Node) Attrib(name string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == name {
			return a.Val, true
		}
	}
	return "", false
}

// SetAttrib sets an attribute in no namespace, adding it if needed.
func (n *Node) SetAttrib(name, val string) {
	for i, a := range n.Attr {
		if a.Namespace == "" && a.Key == name {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, Attribute{Key: name, Val: val})
}

// Text returns the concatenated text of n's descendant text nodes (the
// DOM's textContent for elements). Template contents are not included.
// It does not recurse, so it works on trees of any depth.
func (n *Node) Text() string {
	if n.Type == TextNode || n.Type == CommentNode {
		return n.Data
	}
	var b strings.Builder
	n.walk(func(c *Node) (descend, stop bool) {
		if c.Type == TextNode {
			b.WriteString(c.Data)
		}
		return c.Type == ElementNode, false
	})
	return b.String()
}

// shallowClone copies n's own fields, without links or template
// contents.
func (n *Node) shallowClone() *Node {
	m := &Node{Type: n.Type, Data: n.Data, Namespace: n.Namespace, PublicID: n.PublicID, SystemID: n.SystemID, Value: n.Value, Mode: n.Mode, noscriptMarkup: n.noscriptMarkup}
	if n.Attr != nil {
		m.Attr = append([]Attribute(nil), n.Attr...)
	}
	return m
}

// Clone returns a copy of n without parent or siblings. With deep set it
// copies descendants (and template contents) too. It does not recurse,
// so it works on trees of any depth.
func (n *Node) Clone(deep bool) *Node {
	m := n.shallowClone()
	if !deep {
		if n.Content != nil {
			m.Content = &Node{Type: DocumentFragmentNode}
		}
		return m
	}
	type job struct{ src, dst *Node }
	stack := []job{{n, m}}
	for len(stack) > 0 {
		j := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if j.src.Content != nil {
			j.dst.Content = j.src.Content.shallowClone()
			stack = append(stack, job{j.src.Content, j.dst.Content})
		}
		for c := j.src.FirstChild; c != nil; c = c.NextSibling {
			cc := c.shallowClone()
			j.dst.AppendChild(cc)
			stack = append(stack, job{c, cc})
		}
	}
	return m
}

// Descendants calls fn for every descendant of n in tree order. It does
// not enter template contents. If fn returns false, the node's children
// are skipped. fn may detach the node it is given; its children are
// still visited (unless fn returns false), then the walk goes on with
// its next sibling as it was before the call. Use
// [Node.Find] or [Node.All] to stop early.
func (n *Node) Descendants(fn func(*Node) bool) {
	n.walk(func(c *Node) (bool, bool) { return fn(c), false })
}

// Find returns the first descendant of n, in tree order, for which
// match reports true, or nil if there is none. It stops at the first
// match and does not enter template contents.
func (n *Node) Find(match func(*Node) bool) *Node {
	var found *Node
	n.walk(func(c *Node) (bool, bool) {
		if match(c) {
			found = c
			return false, true
		}
		return true, false
	})
	return found
}

// All returns an iterator over the descendants of n (not n itself) in
// tree order, as [Node.Descendants] visits them; breaking out of the
// loop stops the walk. It does not enter template contents. The loop
// body may detach the node it is given: its children are still visited,
// then the walk goes on with its next sibling as it was before the
// call.
//
//	for d := range doc.All() {
//		if d.IsHTML("body") {
//			body = d
//			break
//		}
//	}
func (n *Node) All() iter.Seq[*Node] {
	return func(yield func(*Node) bool) {
		n.walk(func(c *Node) (bool, bool) {
			if !yield(c) {
				return false, true
			}
			return true, false
		})
	}
}

// walk visits the descendants of n in tree order without recursion.
// visit reports whether to enter the node's children and whether to
// stop. Each node's next sibling is read before visit runs, so visit
// may detach the node.
func (n *Node) walk(visit func(*Node) (descend, stop bool)) {
	var stack []*Node // next siblings to return to
	c := n.FirstChild
	for {
		for c == nil {
			if len(stack) == 0 {
				return
			}
			c = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
		}
		next := c.NextSibling
		descend, stop := visit(c)
		if stop {
			return
		}
		if descend && c.FirstChild != nil {
			stack = append(stack, next)
			c = c.FirstChild
		} else {
			c = next
		}
	}
}
