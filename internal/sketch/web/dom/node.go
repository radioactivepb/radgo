package dom

import (
	"iter"
	"sync/atomic"
)

// NodeType is the DOM nodeType value. The numbers are the standard's, so
// the bindings can return them unchanged.
type NodeType uint8

// Node types (DOM Standard 4.4, Node.nodeType). The zero NodeType marks
// an invalid (zero-value) node.
const (
	ElementNode               NodeType = 1
	AttributeNode             NodeType = 2
	TextNode                  NodeType = 3
	CDATASectionNode          NodeType = 4
	ProcessingInstructionNode NodeType = 7
	CommentNode               NodeType = 8
	DocumentNode              NodeType = 9
	DocumentTypeNode          NodeType = 10
	DocumentFragmentNode      NodeType = 11
)

// NodeID is a process-wide unique, never reused, non-zero node identity.
// It is assigned when the node is created and does not change when the
// node moves or is adopted into another document. It is the value the
// paint phase records as a display-list HitTag and chunk key
// (image/gfx/displaylist: HitTag(id)), and the node id of a devtools
// protocol. The zero NodeID names no node.
type NodeID uint64

// lastNodeID is the only state in this package shared between
// goroutines.
var lastNodeID atomic.Uint64

// Node is the header every node kind shares: tree links, node document,
// identity and the JS wrapper slot ([Node.ScriptWrapper]). A *Node is always the embedded
// header of one of the kind types ([Element], [Text], [Comment],
// [ProcessingInstruction], [DocumentType], [DocumentFragment],
// [Document], [Attr]); use the As* methods to reach it.
//
// A zero Node (not made by a [Document] factory) is invalid: its
// [Node.Type] is 0, getters return zero values and mutators return
// [ErrInvalidState].
type Node struct {
	kind  NodeType
	flags nodeFlags
	dirty Dirty

	parent, firstChild, lastChild, prevSibling, nextSibling *Node
	childCount                                              int32

	doc  *Document // node document; a Document's is itself
	id   NodeID
	impl nodeImpl // the kind type that embeds this header

	scriptSlot // JS wrapper; see [Node.ScriptWrapper]
	// renderData is the layout slot; see [Node.RenderData].
	renderData any

	rare *nodeRare // listeners, observers, cached collections; nil for most nodes
}

// nodeImpl is implemented by the kind types; it lets a *Node find its
// container without unsafe.
type nodeImpl interface{ node() *Node }

type nodeFlags uint16

const (
	flagConnected  nodeFlags = 1 << iota // shadow-including root is a Document
	flagHTMLDoc                          // node document is an HTML document (cached)
	flagParserMade                       // created by the HTML parser
	flagInTemplate                       // inside template contents (inert document)
)

// nodeRare holds data few nodes need, so the common Node stays small.
type nodeRare struct {
	target     EventTarget
	observers  []*registeredObserver
	childNodes *NodeList
	children   *HTMLCollection
	// collections caches live collections rooted here, keyed by kind and
	// argument. Bounded (see DESIGN.md "Live collections"); past the bound
	// a new collection object is returned, which the standard allows.
	collections []*HTMLCollection
}

// Type returns the node's nodeType, or 0 for an invalid node.
func (n *Node) Type() NodeType { return n.kind }

// NodeID returns the node's identity. It is 0 only for an invalid node.
// (Element.ID is the id attribute.)
func (n *Node) NodeID() NodeID { return n.id }

// NodeName returns nodeName: the HTML-uppercased qualified name for
// elements, the qualified name for Attr, "#text", "#comment",
// "#document", "#document-fragment", "#cdata-section", the target for a
// processing instruction, or the name for a doctype.
func (n *Node) NodeName() string { panic("unimplemented") }

// OwnerDocument returns ownerDocument: the node document, or nil for a
// Document.
func (n *Node) OwnerDocument() *Document { panic("unimplemented") }

// NodeDocument returns the node document (for a Document, itself). Nil
// only for an invalid node.
func (n *Node) NodeDocument() *Document { return n.doc }

// IsConnected reports whether the node's shadow-including root is a
// document. O(1): the flag is maintained by insert and remove.
func (n *Node) IsConnected() bool { return n.flags&flagConnected != 0 }

// Downcasts. Each returns nil when n is not of that kind.

// AsElement returns n as an *Element, or nil.
func (n *Node) AsElement() *Element { e, _ := n.impl.(*Element); return e }

// AsDocument returns n as a *Document, or nil.
func (n *Node) AsDocument() *Document { d, _ := n.impl.(*Document); return d }

// AsCharacterData returns the CharacterData of a Text, CDATASection,
// Comment or ProcessingInstruction node, or nil.
func (n *Node) AsCharacterData() *CharacterData { panic("unimplemented") }

// AsText returns n as a *Text (also for CDATASection nodes), or nil.
func (n *Node) AsText() *Text { t, _ := n.impl.(*Text); return t }

// AsComment returns n as a *Comment, or nil.
func (n *Node) AsComment() *Comment { c, _ := n.impl.(*Comment); return c }

// AsProcessingInstruction returns n as a *ProcessingInstruction, or nil.
func (n *Node) AsProcessingInstruction() *ProcessingInstruction {
	p, _ := n.impl.(*ProcessingInstruction)
	return p
}

// AsDocumentType returns n as a *DocumentType, or nil.
func (n *Node) AsDocumentType() *DocumentType { d, _ := n.impl.(*DocumentType); return d }

// AsFragment returns n as a *DocumentFragment, or nil.
func (n *Node) AsFragment() *DocumentFragment { f, _ := n.impl.(*DocumentFragment); return f }

// AsAttr returns n as an *Attr, or nil.
func (n *Node) AsAttr() *Attr { a, _ := n.impl.(*Attr); return a }

// ---- JS wrapper and layout slots ----

// scriptSlot is the JS wrapper slot. It is embedded in every web/dom type
// that needs a stable JS identity: [Node] (so every node kind and [Attr]),
// [Event], [NodeList], [HTMLCollection], [TokenList], [NamedNodeMap],
// [MutationObserver], [MutationRecord], [AbortSignal] (and Range later).
// The engine side is script/js's
// `Wrappable interface{ ScriptWrapper() any; SetScriptWrapper(w any) }`;
// web/dom never imports script/js.
type scriptSlot struct{ w any }

// ScriptWrapper returns the JS wrapper, or nil until the bindings set one.
//
// The slot belongs to the JavaScript binding layer; no other package may
// set it. Rules (agreed with sketch/js-engine):
//   - Set once, never replaced or cleared while the object lives, so
//     expandos set from script live as long as the object does.
//   - Adoption into another document ([Document.AdoptNode]), moves between
//     documents or realms, and removal never touch the slot
//     (document.adoptNode(n) === n).
//   - The value is a *js.Object; web/dom treats it as opaque. js.Wrap
//     fails closed (ErrWrongAgent there) on anything else.
//   - The object holds the wrapper strongly and the wrapper holds the
//     object; Go's tracing GC collects the pair when neither is
//     reachable. Neither side may attach a finalizer or runtime.AddCleanup
//     that references the other, or the pair leaks. There is no
//     realm-side map.
//   - The wrapper's realm is the node document's relevant realm at
//     creation; the binding layer passes it to js.Wrap.
//   - Not goroutine-safe: owning goroutine only (see package doc).
func (s *scriptSlot) ScriptWrapper() any { return s.w }

// SetScriptWrapper stores w in the empty slot. Setting the value already
// stored is a no-op. It panics if w is nil or the slot already holds a
// different value: both are binding-layer bugs, and a silent replacement
// would lose expandos and break identity.
func (s *scriptSlot) SetScriptWrapper(w any) {
	switch {
	case w == nil:
		panic("dom: SetScriptWrapper(nil)")
	case s.w == nil:
		s.w = w
	case s.w != w:
		panic("dom: SetScriptWrapper: slot already holds a different wrapper")
	}
}

// RenderData returns the layout engine's per-node data, or nil.
//
// The slot belongs to web/layout. It is cleared when the node is
// disconnected from its document (removal, or removal of an ancestor),
// so a detached subtree held by script does not keep layout boxes alive.
// Adoption clears it too.
func (n *Node) RenderData() any { return n.renderData }

// SetRenderData stores layout data for a connected node. It does nothing
// for a node that is not connected.
func (n *Node) SetRenderData(v any) { panic("unimplemented") }

// ---- tree navigation (all O(1)) ----

// ParentNode returns the parent, or nil.
func (n *Node) ParentNode() *Node { return n.parent }

// ParentElement returns the parent if it is an element, else nil.
func (n *Node) ParentElement() *Element { panic("unimplemented") }

// FirstChild returns the first child, or nil.
func (n *Node) FirstChild() *Node { return n.firstChild }

// LastChild returns the last child, or nil.
func (n *Node) LastChild() *Node { return n.lastChild }

// PreviousSibling returns the previous sibling, or nil.
func (n *Node) PreviousSibling() *Node { return n.prevSibling }

// NextSibling returns the next sibling, or nil.
func (n *Node) NextSibling() *Node { return n.nextSibling }

// HasChildNodes reports whether n has children.
func (n *Node) HasChildNodes() bool { return n.firstChild != nil }

// ChildCount returns the number of children in O(1).
func (n *Node) ChildCount() int { return int(n.childCount) }

// Children iterates n's children in order. Mutating the tree during the
// loop is allowed; the iterator then continues from the next sibling of
// the last yielded node as it is at that moment.
func (n *Node) Children() iter.Seq[*Node] { panic("unimplemented") }

// Descendants iterates n's inclusive descendants in tree order (n first
// when inclusive is true). It is iterative, never recursive, so it is
// safe on trees of any depth. Template contents are not included.
func (n *Node) Descendants(inclusive bool) iter.Seq[*Node] { panic("unimplemented") }

// ChildNodes returns the live NodeList of n's children. It is the same
// object on every call ([SameObject]).
func (n *Node) ChildNodes() *NodeList { panic("unimplemented") }

// Index returns n's index among its parent's children, 0 for a root.
// O(index); ranges later keep their own cached offsets.
func (n *Node) Index() int { panic("unimplemented") }

// RootNode returns the root (getRootNode). composed is accepted for
// shadow DOM later and has no effect until then.
func (n *Node) RootNode(composed bool) *Node { panic("unimplemented") }

// Contains reports whether other is an inclusive descendant of n
// (contains). O(depth of other).
func (n *Node) Contains(other *Node) bool { panic("unimplemented") }

// DocumentPosition is a compareDocumentPosition bitmask.
type DocumentPosition uint16

// DocumentPosition bits (DOM Standard 4.4).
const (
	PositionDisconnected           DocumentPosition = 0x01
	PositionPreceding              DocumentPosition = 0x02
	PositionFollowing              DocumentPosition = 0x04
	PositionContains               DocumentPosition = 0x08
	PositionContainedBy            DocumentPosition = 0x10
	PositionImplementationSpecific DocumentPosition = 0x20
)

// CompareDocumentPosition implements compareDocumentPosition, including
// the Attr cases. For disconnected nodes the
// implementation-specific order is by [NodeID], which is stable.
func (n *Node) CompareDocumentPosition(other *Node) DocumentPosition { panic("unimplemented") }

// IsEqualNode implements isEqualNode (deep structural equality).
func (n *Node) IsEqualNode(other *Node) bool { panic("unimplemented") }

// ---- values ----

// NodeValue returns nodeValue and whether it is non-null (Attr value,
// CharacterData data; null for other kinds).
func (n *Node) NodeValue() (string, bool) { panic("unimplemented") }

// SetNodeValue sets nodeValue; a no-op for kinds whose nodeValue is null.
func (n *Node) SetNodeValue(v string) error { panic("unimplemented") }

// TextContent returns textContent and whether it is non-null (null for
// Document and DocumentType). For elements and fragments it is the
// concatenation of descendant Text data, in tree order.
func (n *Node) TextContent() (string, bool) { panic("unimplemented") }

// SetTextContent implements the textContent setter: for elements and
// fragments, "string replace all" (one Text child, or none for "").
func (n *Node) SetTextContent(v string) error { panic("unimplemented") }

// Normalize implements normalize(): removes empty Text nodes and merges
// adjacent ones, with the live-range updates the standard lists (hook
// points in [Change]).
func (n *Node) Normalize() error { panic("unimplemented") }

// CloneNode implements cloneNode (clone a node): a copy in the same node
// document, with descendants when deep. Element cloning steps run
// ([ElementHooks].Cloned). Listeners, the wrapper and render data are not
// copied. Fails with [ErrNotSupported] for a Document clone into
// another agent, or [ErrQuotaExceeded] past [Limits].
func (n *Node) CloneNode(deep bool) (*Node, error) { panic("unimplemented") }

// LookupPrefix implements lookupPrefix; ok is false for null.
func (n *Node) LookupPrefix(namespace string) (prefix string, ok bool) { panic("unimplemented") }

// LookupNamespaceURI implements lookupNamespaceURI; ok is false for null.
func (n *Node) LookupNamespaceURI(prefix string) (ns string, ok bool) { panic("unimplemented") }

// IsDefaultNamespace implements isDefaultNamespace.
func (n *Node) IsDefaultNamespace(namespace string) bool { panic("unimplemented") }

// ---- mutation (DOM Standard 4.2.3 "Mutation algorithms") ----
//
// Every mutator runs the standard's algorithm exactly: validity checks
// first (nothing changes when they fail), then removal from the old
// parent, adoption into n's node document, insertion, the insertion and
// removing steps ([ElementHooks]), "children changed" steps, mutation
// records ([MutationRecord]), [Change] hooks for live ranges, and
// invalidation ([Dirty]). Then the post-connection steps run, once per
// inserted node, after the whole batch is in the tree.

// InsertBefore implements insertBefore (pre-insert). child may be nil
// (append). Errors: [ErrHierarchyRequest] when node is an inclusive
// ancestor of n, n is not a Document, DocumentFragment or Element, node
// is not insertable, a Text goes under a Document, a doctype goes under
// a non-document, or the Document element/doctype constraints fail;
// [ErrNotFound] when child is not a child of n; [ErrQuotaExceeded] when
// the result would pass [Limits]; [ErrWrongAgent] when node belongs to
// another agent. Returns node (for a fragment, the now-empty fragment).
func (n *Node) InsertBefore(node, child *Node) (*Node, error) { panic("unimplemented") }

// AppendChild implements appendChild: InsertBefore(node, nil).
func (n *Node) AppendChild(node *Node) (*Node, error) { panic("unimplemented") }

// ReplaceChild implements replaceChild, with the replace validity checks
// (which differ from pre-insert for the Document element and doctype
// cases). Returns child.
func (n *Node) ReplaceChild(node, child *Node) (*Node, error) { panic("unimplemented") }

// RemoveChild implements removeChild (pre-remove). [ErrNotFound] when
// child is not a child of n. Returns child.
func (n *Node) RemoveChild(child *Node) (*Node, error) { panic("unimplemented") }

// NodeOrString is one argument of the ParentNode and ChildNode mixin
// methods ((Node or DOMString)...): exactly one of Node and Str is used;
// a nil Node means Str, which becomes a new Text node.
type NodeOrString struct {
	Node *Node
	Str  string
}

// Prepend implements ParentNode.prepend.
func (n *Node) Prepend(nodes ...NodeOrString) error { panic("unimplemented") }

// Append implements ParentNode.append.
func (n *Node) Append(nodes ...NodeOrString) error { panic("unimplemented") }

// ReplaceChildren implements ParentNode.replaceChildren.
func (n *Node) ReplaceChildren(nodes ...NodeOrString) error { panic("unimplemented") }

// Before implements ChildNode.before.
func (n *Node) Before(nodes ...NodeOrString) error { panic("unimplemented") }

// After implements ChildNode.after.
func (n *Node) After(nodes ...NodeOrString) error { panic("unimplemented") }

// ReplaceWith implements ChildNode.replaceWith.
func (n *Node) ReplaceWith(nodes ...NodeOrString) error { panic("unimplemented") }

// Remove implements ChildNode.remove; a no-op without a parent.
func (n *Node) Remove() { panic("unimplemented") }

// ---- events ----

// EventTarget returns the node's listener list, allocating it on first
// use. Node implements [Target].
func (n *Node) EventTarget() *EventTarget { panic("unimplemented") }

// ParentForEvent is the node "get the parent" algorithm: the assigned
// slot (later) or the parent; for a Document, see
// [Document.ParentForEvent].
func (n *Node) ParentForEvent(ev *Event) Target { panic("unimplemented") }

// ---- invalidation ----

// Dirty returns the node's invalidation bits (see [Dirty]).
func (n *Node) Dirty() Dirty { return n.dirty }

// ClearDirty clears the given bits on n. Layout calls it with
// [DirtyContent] and [DirtyChildContent] once it has rebuilt n's boxes;
// [Document.UpdateStyle] clears the style bits itself.
func (n *Node) ClearDirty(bits Dirty) { n.dirty &^= bits }
