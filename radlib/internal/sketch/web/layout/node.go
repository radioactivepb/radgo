package layout

import (
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
	"git.radon.win/radon/radgo/radlib/web/html"
)

// NodeID is a node's identity: non-zero, unique within the process for
// the node's lifetime and never reused, as web/dom assigns them. Layout
// uses it for cache keys and diagnostics, and the paint emitter packs it
// into a displaylist.HitTag (low 48 bits) and a displaylist.ChunkKey
// (shifted left by 4, with the paint phase), so it must not exceed
// [MaxNodeID]. The zero NodeID names no node.
type NodeID uint64

// MaxNodeID is the largest NodeID layout accepts. A node with a larger
// ID is treated as not styled (no boxes) and a Diagnostic is recorded.
const MaxNodeID NodeID = 1<<48 - 1

// NodeKind is the kind of a [Node]. Only documents, elements and text
// produce boxes; every other kind is skipped with its subtree.
type NodeKind uint8

const (
	// OtherNode: comments, processing instructions, doctypes. Skipped.
	OtherNode NodeKind = iota
	// DocumentNode: the root passed to [New].
	DocumentNode
	// ElementNode: an element; generates boxes by its style.
	ElementNode
	// TextNode: text (and CDATA sections); generates a text box.
	TextNode
)

// Node is the document tree as layout reads it: web/dom's tree in niton
// (through a small adapter), or [HTMLDocument] over a parsed web/html
// tree for tests and static documents. Implement it to lay out any tree.
//
// The navigation methods follow the DOM: all node kinds, in tree order;
// a template's contents are not its children. They must return a nil
// interface, not a typed nil pointer, at the end. They use DOM names so
// that one type can implement both Node and selector.Element (whose
// Parent and FirstChild return elements only).
//
// Concurrency: layout calls Node methods only from inside [Tree] methods,
// on the goroutine that calls them, and the tree must not change during
// those calls. Changes between calls are reported with [Tree.Invalidate]
// or found through [DirtySource].
//
// Values are compared with ==, so use a comparable type such as a
// pointer.
type Node interface {
	// NodeID returns the node's identity (see [NodeID]).
	NodeID() NodeID
	// NodeKind returns the node's kind.
	NodeKind() NodeKind
	// ParentNode, FirstChildNode and NextSiblingNode navigate the tree;
	// nil at the ends.
	ParentNode() Node
	FirstChildNode() Node
	NextSiblingNode() Node

	// TextData is a text node's data, as WTF-8 the way web/dom stores
	// it: a lone surrogate renders as U+FFFD and counts as one UTF-16
	// code unit in a [Position]. Other kinds return "".
	TextData() string
	// LocalName and Namespace identify an element ("img",
	// html.HTMLNS); "" for other kinds.
	LocalName() string
	Namespace() string
	// Attr returns an element's attribute value and whether it is
	// present. Layout reads only alt (broken images) and start, value
	// and reversed (list numbering); everything else reaches layout as
	// style.
	Attr(name string) (string, bool)
	// Lang is the element's language as a BCP 47 tag (the nearest lang
	// or xml:lang, else the document's), or "" when unknown. For text
	// nodes it is the parent element's. It selects hyphenation
	// dictionaries, font fallback and text-transform rules.
	Lang() string

	// Style is an element's computed style from the cascade, computed
	// with a [Computer]'s hook (web/dom: Element.Style, set by
	// Document.UpdateStyle). Nil means not styled, which layout treats
	// as display: none: unstyled content is never shown. Other kinds
	// return nil.
	Style() *cascade.Style
	// PseudoStyle returns the style of a pseudo-element of an element:
	// "before", "after" or "marker" (later "first-line",
	// "first-letter", "placeholder"), computed with
	// cascade.Cascade.Style(e, Options{PseudoElement: name, Parent:
	// e.Style()}); nil when the element has no such pseudo-element or
	// its content computes to none. The Tree calls it while building
	// boxes and caches the result until the element's next ChangeStyle.
	PseudoStyle(name string) *cascade.Style
	// Replaced returns the element's replaced content (an image,
	// canvas, iframe, video, a natively drawn form control), or nil when
	// the element is not a replaced element. An img with no usable
	// source returns a Replaced in state ReplacedBroken, not nil.
	Replaced() Replaced

	// RenderData and SetRenderData are a per-node slot owned by layout
	// (web/dom's Node.RenderData). The Tree stores the node's principal
	// *Box there, so BoxOf and invalidation cost O(1); nothing else may
	// write it. The DOM clears it when the node is disconnected or
	// adopted, and SetRenderData on a disconnected node may do nothing;
	// layout never trusts the slot for a node it did not just find in
	// the tree. With [Config.NoRenderData] the Tree uses a map instead.
	RenderData() any
	SetRenderData(v any)
}

// DirtySource is implemented by a document root [Node] whose tree keeps
// its own content dirty bits, as web/dom does (DirtyContent and
// DirtyChildContent, with the child bit propagated to every ancestor).
// When the root passed to [New] implements it, [Tree.Layout] first walks
// the paths with the child bit set, treats each node with its own bit
// set as Invalidate(n, ChangeChildren) (ChangeText for a text node),
// rebuilds those boxes and then clears both bits. The embedder then
// reports only style changes, replaced content and attributes.
// Without it, every content change must be reported with Invalidate.
//
// Both methods are called only on the layout goroutine, inside
// Tree.Layout.
type DirtySource interface {
	// ContentDirty reports n's own content bit and its descendant bit.
	ContentDirty(n Node) (self, descendants bool)
	// ClearContentDirty clears both bits on n.
	ClearContentDirty(n Node)
}

// ReplacedKind says what a replaced element holds. It only changes
// defaults: 300×150 CSS px for an iframe, video, canvas or embed without
// a size, alt text for a broken image.
type ReplacedKind uint8

const (
	// ReplacedImage: img, input type=image, and url() content.
	ReplacedImage ReplacedKind = iota
	// ReplacedCanvas: canvas.
	ReplacedCanvas
	// ReplacedVideo: video (a poster or frames).
	ReplacedVideo
	// ReplacedIFrame: iframe, painted from a nested document.
	ReplacedIFrame
	// ReplacedEmbed: embed and object.
	ReplacedEmbed
	// ReplacedControl: a form control drawn by a native widget
	// (appearance: auto); the forms package supplies its natural size.
	ReplacedControl
)

// ReplacedState is the loading state of replaced content.
type ReplacedState uint8

const (
	// ReplacedLoading: no natural size yet. The box takes the size its
	// width, height and aspect-ratio give, else 0×0 (an img) or the
	// kind's default, and is relaid out when the embedder reports
	// ChangeReplaced.
	ReplacedLoading ReplacedState = iota
	// ReplacedReady: the natural size is known and the content can be
	// painted.
	ReplacedReady
	// ReplacedBroken: loading failed or was blocked. An img with a
	// non-empty alt is laid out as an inline box holding the alt text;
	// otherwise as an empty replaced box of its specified size.
	ReplacedBroken
)

// NaturalSize is replaced content's natural dimensions (CSS Images 3) in
// CSS px: image pixels divided by the image's density (srcset x
// descriptors). Any of width, height and ratio may be missing, as for an
// SVG with only a viewBox. The zero NaturalSize has none of them.
type NaturalSize struct {
	Width, Height       Unit
	HasWidth, HasHeight bool
	// Ratio is width/height when the content has a natural aspect
	// ratio, else 0.
	Ratio float32
}

// Replaced is replaced content as layout sees it. The embedder's image
// loader (requests built with web/fetch, destination image) or widget
// adapter implements it and calls [Tree.Invalidate] with ChangeReplaced
// when the state or natural size changes. Layout calls the methods only
// on the layout goroutine; they must be cheap and must not block.
type Replaced interface {
	// ReplacedKind returns what the element holds.
	ReplacedKind() ReplacedKind
	// ReplacedState returns the loading state.
	ReplacedState() ReplacedState
	// NaturalSize returns the natural dimensions; meaningful in state
	// ReplacedReady (layout ignores it otherwise).
	NaturalSize() NaturalSize
	// PaintHandle is opaque to layout and copied into the fragment's
	// [ReplacedPaint]; the paint emitter maps it to a
	// displaylist.ImageID (or a sub-layer for iframes and video). Zero
	// means nothing to paint.
	PaintHandle() uint64
}

// HTMLTree adapts a parsed web/html document to [Node]. It is for tests,
// examples and static documents: it does not see changes made to the
// html tree after [HTMLDocument] returns, and it does not implement
// [DirtySource]. It is safe for concurrent reads but layout uses it from
// one goroutine anyway.
type HTMLTree struct {
	_ [0]func()
}

// HTMLDocument adapts doc and the styles from
// [cascade.Cascade.StyleDocument] to [Node]. c computes pseudo-element
// styles on demand (nil gives no pseudo-elements). replaced supplies
// replaced content for img, video, canvas and iframe elements; nil, or a
// nil result, makes them ReplacedBroken with no natural size. Node IDs
// are assigned in tree order from 1; the RenderData slot is kept in a map
// inside the HTMLTree.
//
// doc must be a document node (html.Parse's result); otherwise Root
// returns a Node whose kind is not DocumentNode and [New] fails with
// ErrNotDocument.
func HTMLDocument(doc *html.Node, styles map[*html.Node]*cascade.Style, c *cascade.Cascade, replaced func(*html.Node) Replaced) *HTMLTree {
	panic("unimplemented")
}

// Root returns the document node, to pass to [New].
func (h *HTMLTree) Root() Node { panic("unimplemented") }

// Node returns the Node for n, or nil when n is not in the adapted tree,
// for passing to query methods such as [Tree.BoundingRect].
func (h *HTMLTree) Node(n *html.Node) Node { panic("unimplemented") }
