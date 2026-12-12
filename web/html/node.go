package html

import "strings"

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
func (n *Node) Text() string {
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

// Clone returns a copy of n without parent or siblings. With deep set it
// copies descendants (and template contents) too.
func (n *Node) Clone(deep bool) *Node {
	m := &Node{Type: n.Type, Data: n.Data, Namespace: n.Namespace, PublicID: n.PublicID, SystemID: n.SystemID, Value: n.Value, Mode: n.Mode}
	if n.Attr != nil {
		m.Attr = append([]Attribute(nil), n.Attr...)
	}
	if n.Content != nil {
		if deep {
			m.Content = n.Content.Clone(true)
		} else {
			m.Content = &Node{Type: DocumentFragmentNode}
		}
	}
	if deep {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			m.AppendChild(c.Clone(true))
		}
	}
	return m
}

// Descendants calls fn for every descendant of n in tree order. It does
// not enter template contents. If fn returns false, the node's children
// are skipped.
func (n *Node) Descendants(fn func(*Node) bool) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if fn(c) {
			c.Descendants(fn)
		}
		c = next
	}
}
