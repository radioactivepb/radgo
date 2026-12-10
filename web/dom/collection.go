package dom

import "iter"

// Live collections never register with the document and are never
// notified. Each one remembers the document version it was last
// computed at; any child-list change in the document and any change of
// an id, class or name attribute bumps the version. On access a
// collection whose version is current answers from its cache; otherwise
// it resumes or restarts a lazy tree walk. A loop over Item(0..Len-1)
// is therefore O(n) in total, and an unchanged collection costs O(1)
// per access. See DESIGN.md "Live collections".

// HTMLCollection is a live (or, for HTML-layer users, static) list of
// elements: children, getElementsByTagName, getElementsByClassName,
// document.forms and similar.
type HTMLCollection struct {
	scriptSlot
	root    *Node
	subtree bool                // descendants (true) or children only
	match   func(*Element) bool // filter
	key     collectionKey       // for the per-root cache

	doc     *Document // document the cache was computed in (adoption check)
	version uint64
	items   []*Element // found so far, in tree order
	cursor  *Node      // where the lazy walk resumes; nil when complete
	done    bool
}

type collectionKey struct {
	kind uint8
	a, b string
}

// NewHTMLCollection returns a live collection of root's descendants (or
// children, when subtree is false) for which match returns true. match
// must depend only on the element's local name, namespace and id,
// class and name attributes (what bumps the document version); filters
// that read other state must be invalidated by their owner with
// [HTMLCollection.Invalidate]. The HTML layer uses it for
// document.forms, form.elements, select.options and similar.
func NewHTMLCollection(root *Node, subtree bool, match func(*Element) bool) *HTMLCollection {
	panic("unimplemented")
}

// Len returns length (forces the walk to complete).
func (c *HTMLCollection) Len() int { panic("unimplemented") }

// Item returns the i-th element or nil; it walks only as far as i.
func (c *HTMLCollection) Item(i int) *Element { panic("unimplemented") }

// NamedItem implements namedItem: the first element whose id is name,
// or an HTML element whose name attribute is name.
func (c *HTMLCollection) NamedItem(name string) *Element { panic("unimplemented") }

// SupportedNames returns the supported property names, in order.
func (c *HTMLCollection) SupportedNames() []string { panic("unimplemented") }

// All iterates the elements as of the start of the loop.
func (c *HTMLCollection) All() iter.Seq[*Element] { panic("unimplemented") }

// Invalidate drops the cache, for filters that read state other than
// the attributes listed at NewHTMLCollection.
func (c *HTMLCollection) Invalidate() { c.version = 0 }

// NodeList is a NodeList: live for childNodes and getElementsByName,
// static for querySelectorAll.
type NodeList struct {
	scriptSlot
	live   bool
	static []*Node // static list (querySelectorAll)

	parent *Node // childNodes: the parent
	// childNodes uses a cursor: the last index and node returned, so
	// item(i) for i near the last one is O(|i-last|), and length is the
	// parent's O(1) child count.
	lastIndex int
	lastNode  *Node

	coll *HTMLCollection // getElementsByName: a filtered live list
}

// Len returns length.
func (l *NodeList) Len() int { panic("unimplemented") }

// Item returns the i-th node, or nil.
func (l *NodeList) Item(i int) *Node { panic("unimplemented") }

// All iterates the nodes as of the start of the loop.
func (l *NodeList) All() iter.Seq[*Node] { panic("unimplemented") }

// IsLive reports whether the list is live.
func (l *NodeList) IsLive() bool { return l.live }
