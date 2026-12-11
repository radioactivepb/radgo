package layout

// BoxKind is what a [Box] is in the CSS box tree (see "Boxes and
// fragments" in the package doc).
type BoxKind uint8

const (
	// BoxViewport is the root of the box tree: the initial containing
	// block and the canvas, sized by [Config.Viewport]. It is the
	// document's scroll container. It has no Node.
	BoxViewport BoxKind = iota
	// BoxBlock is a block-level block container: display block,
	// list-item, flow-root, and the Stage 2 fallbacks. Anonymous
	// blocks are BoxBlock with no Node.
	BoxBlock
	// BoxInlineBlock is a block container that sits in a line as one
	// unbreakable item: display inline-block or inline-flow-root.
	BoxInlineBlock
	// BoxInline is an inline box (display inline): a span of text and
	// other inline content that lines can break across. It never
	// establishes a formatting context.
	BoxInline
	// BoxText is text from one text node or from generated content,
	// after white-space collapsing and text-transform.
	BoxText
	// BoxReplaced is a replaced element (img, video, ...), block-level
	// or atomic inline according to its outer display.
	BoxReplaced
	// BoxLineBreak is a forced line break (br).
	BoxLineBreak
	// BoxMarker is a list item's ::marker box, outside or inside.
	BoxMarker
)

// Box is a node of the CSS box tree. The [Tree] creates and owns boxes:
// an element generates zero boxes (display none or contents), one, or,
// for an inline split by a block, several linked by [Box.Continuation];
// a text node generates one BoxText. Layout adds anonymous boxes so that
// CSS 2 9.2.1.1 and 9.2.2.1 hold:
//
//   - a block container with both block-level and inline-level children
//     wraps each run of inline-level children in an anonymous block;
//   - a block inside an inline splits the inline: the content before
//     and after goes into anonymous blocks, and the inline gets one part
//     per side, so its borders and padding open and close where the spec
//     says;
//   - text that collapses to nothing between blocks generates no box;
//   - display: contents puts the element's children (and its ::before
//     and ::after) in its parent; on replaced elements and the elements
//     of CSS Display 3 Appendix B it acts as none.
//
// Lifetime and concurrency: a Box is valid until the next [Tree.Layout]
// that rebuilds its part of the tree (after which its methods still
// return the old values but it is no longer in the tree). Read boxes only
// on the layout goroutine, between Tree calls or inside them. The zero
// Box is not valid; only the Tree makes boxes.
type Box struct {
	kind  BoxKind
	node  Node
	style *ComputedStyle

	parent, first, last, prev, next *Box
	cont                            *Box // next part of a split inline

	dirty dirtyBits
	cache layoutCache
}

// Kind returns the box's kind.
func (b *Box) Kind() BoxKind { return b.kind }

// Node returns the element or text node that generated the box, or nil
// for anonymous boxes and the viewport. Boxes for generated content
// (::before, ::after, ::marker) return their originating element; see
// [Box.Pseudo].
func (b *Box) Node() Node { return b.node }

// Pseudo returns "before", "after" or "marker" for a generated box and
// the anonymous text inside it, else "".
func (b *Box) Pseudo() string { panic("unimplemented") }

// IsAnonymous reports whether layout created the box without an element
// of its own.
func (b *Box) IsAnonymous() bool { return b.node == nil && b.kind != BoxViewport }

// Style returns the box's computed style, never nil. An anonymous box's
// style inherits from its parent's with every non-inherited property
// initial (CSS 2 9.2.1.1), except display. The style is immutable and
// shared.
func (b *Box) Style() *ComputedStyle { return b.style }

// Parent returns the parent box, nil for the viewport.
func (b *Box) Parent() *Box { return b.parent }

// FirstChild and LastChild return the first and last child box, nil
// when there are none. Children are in box order: document order with
// generated and anonymous boxes inserted.
func (b *Box) FirstChild() *Box { return b.first }
func (b *Box) LastChild() *Box  { return b.last }

// PrevSibling and NextSibling return the neighbouring boxes in box
// order, nil at the ends.
func (b *Box) PrevSibling() *Box { return b.prev }
func (b *Box) NextSibling() *Box { return b.next }

// Continuation returns the next part of an inline box that a block
// split, or nil.
func (b *Box) Continuation() *Box { return b.cont }

// IsBlockLevel reports whether the box takes part in its parent's
// layout as a block (stacked vertically) rather than in a line.
func (b *Box) IsBlockLevel() bool { panic("unimplemented") }

// EstablishesBFC reports whether the box starts a new block formatting
// context (CSS 2 9.4.1, CSS Display 3): the viewport, floats, absolutely
// positioned boxes, inline-blocks, flow-root, scroll containers,
// overflow clip on both axes, contain layout, paint or content, and every
// Stage 2 fallback. Margins do not collapse through such a box and
// floats inside it do not affect the outside.
func (b *Box) EstablishesBFC() bool { panic("unimplemented") }

// IsScrollContainer reports whether the box clips and can scroll its
// content (overflow hidden, scroll or auto on either axis).
func (b *Box) IsScrollContainer() bool { panic("unimplemented") }

// Fragments returns the fragments the box produced in the last
// successful layout, in order: one for a block, one per line for an
// inline box (one per visual piece when bidi splits it). Nil before the
// first layout and for boxes that produced nothing. The slice and the
// fragments must not be modified.
func (b *Box) Fragments() []*Fragment { panic("unimplemented") }

// dirtyBits are the per-box invalidation flags. A layout bit on a box
// implies childNeedsLayout on every ancestor up to the nearest layout
// boundary (a box whose size cannot depend on its content: fixed width
// and height, overflow not visible, no percentage of an indefinite
// size).
type dirtyBits uint8

const (
	needsRebuild     dirtyBits = 1 << iota // children must be regenerated from the DOM
	needsStyle                             // recompute ComputedStyle from Node.Style
	needsLayout                            // this box's own layout is stale
	childNeedsLayout                       // some descendant needs layout
	needsIntrinsic                         // min/max-content sizes are stale
	needsShaping                           // the IFC's text or fonts changed
	needsPaint                             // fragments are fine; paint output is stale
)

// layoutCache keeps the last layout result of a box keyed on its
// constraint space, and its intrinsic sizes.
type layoutCache struct {
	space     constraintSpace
	fragments []*Fragment
	valid     bool

	minContent, maxContent Unit
	intrinsicValid         bool
}

// constraintSpace is everything a box's layout depends on from outside
// (LayoutNG's NGConstraintSpace, reduced to Stage 1). For a clean box,
// equal spaces give equal fragments, so it is the cache key. It holds no
// pointers; the float exclusion space is named by its version number.
type constraintSpace struct {
	writingMode     WritingMode
	direction       Direction
	available       LogicalSize // available inline and block size, CSS px
	blockIndefinite bool        // available.Block is indefinite
	percentBasis    LogicalSize // basis for percentages, CSS px
	percentBlockDef bool
	fixedInline     bool // inline size is imposed (stretch, shrink-to-fit result)
	fixedBlock      bool
	newBFC          bool
	bfcOffset       LogicalOffset // position in the BFC, when known
	bfcOffsetKnown  bool
	marginStrut     marginStrut // collapsed margins coming in from above
	exclusions      uint64      // version of the float exclusion space (0: none)
	clearanceAbove  bool
}

// marginStrut accumulates adjoining margins (CSS 2 8.3.1): the largest
// positive and the most negative, summed when resolved.
type marginStrut struct {
	positive, negative Unit
	quirky             bool // quirks-mode body and td margin rules
}
