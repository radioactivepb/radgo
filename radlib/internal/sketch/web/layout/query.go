package layout

import "git.radon.win/radon/radgo/radlib/web/css"

// All query methods work on the fragment tree of the last successful
// Layout. Points and rects are in document coordinates (CSS px, origin
// at the viewport's top-left with the viewport scrolled to 0, 0) unless
// a method says viewport: viewport coordinates subtract the viewport's
// and every enclosing scroll container's offset. If the tree is dirty,
// results describe the last layout; callers that need fresh geometry
// call Layout first, as a browser does before getBoundingClientRect.

// Affinity resolves the ambiguity of a text position at a soft line
// break: the end of one line and the start of the next are the same
// DOM offset. The zero value is Downstream (the next line), the DOM's
// default.
type Affinity uint8

const (
	// Downstream: the position belongs to the start of the next line.
	Downstream Affinity = iota
	// Upstream: the position belongs to the end of the previous line.
	Upstream
)

// Position is a DOM position: a node and an offset in it. The zero
// Position (nil Node) names nothing; methods given one return their
// zero results. For a text
// node Offset counts UTF-16 code units, as DOM Range and Selection do;
// for an element it is a child index.
type Position struct {
	Node     Node
	Offset   int
	Affinity Affinity
}

// HitPart says which part of a box a point is on.
type HitPart uint8

const (
	HitContent   HitPart = iota // the box's content or padding
	HitBorder                   // the border area
	HitText                     // a glyph's advance box
	HitScrollbar                // a classic scrollbar (ScrollbarWidth > 0)
)

// HitResult is the frontmost thing at a point.
type HitResult struct {
	// Node is the element or text node hit; nil when only the canvas
	// is there. For text, Node is the text node and Element its parent
	// element, which receives the event.
	Node    Node
	Element Node
	Box     *Box
	Part    HitPart
	// Local is the point relative to the hit fragment's border box.
	Local Point
	// Position is the caret position nearest the point, for click
	// placement and selection (the closest grapheme boundary on the
	// closest line, as CSSOM View caretPositionFromPoint).
	Position Position
}

// HitTest returns the frontmost box at p in viewport coordinates, in
// reverse paint order (CSS 2 Appendix E), honouring clips, scroll
// offsets, visibility: hidden and pointer-events: none. It is the
// layout-side twin of displaylist.Scene.HitTest: the scene answers
// "which node" off the main thread, this also answers "which text
// position". Both must agree on the node; a test checks that.
func (t *Tree) HitTest(p Point) HitResult { panic("unimplemented") }

// HitTestAll calls fn for every box under p, front to back, until fn
// returns false (document.elementsFromPoint).
func (t *Tree) HitTestAll(p Point, fn func(HitResult) bool) { panic("unimplemented") }

// PositionAt returns the caret position nearest p in viewport
// coordinates: HitTest(p).Position, but also for points outside every
// box (the nearest line of the nearest block, as browsers do when a
// drag selection leaves the text).
func (t *Tree) PositionAt(p Point) Position { panic("unimplemented") }

// CaretRect returns the caret's rect for pos in document coordinates:
// x at the grapheme boundary (on the side its bidi level gives, using
// Affinity at line ends and bidi level boundaries), y from the top to
// the bottom of the line's text (ascent and descent of the font at that
// position, not the line height), width 1 CSS px. ok is false when pos
// has no box (display: none) or is not at a grapheme boundary of
// rendered text.
func (t *Tree) CaretRect(pos Position) (r Rect, ok bool) { panic("unimplemented") }

// SelectionRects returns the rects that paint a selection from a to b
// (in either order): per line, one rect per contiguous visual stretch
// (bidi text can split a logical range into several), from the line's
// top to its bottom, plus the newline width at line ends that are
// inside the selection. Atomic inlines inside the range give their
// border boxes. Rects are in document coordinates, in document order.
func (t *Tree) SelectionRects(a, b Position) []Rect { panic("unimplemented") }

// RangeRects returns the client rects of the text and boxes between a
// and b, as Range.getClientRects does (per line box, per box part),
// in viewport coordinates.
func (t *Tree) RangeRects(a, b Position) []Rect { panic("unimplemented") }

// WordAt returns the word around pos (UAX #29 word boundaries, as a
// double click selects), clipped to the IFC.
func (t *Tree) WordAt(pos Position) (start, end Position) { panic("unimplemented") }

// MoveCaret returns the position one step from pos in the given visual
// direction: left/right by grapheme in visual order (crossing bidi run
// boundaries the way the platform does: Stage 1 follows Chrome's
// visual movement), up/down to the nearest x on the adjacent line
// (keeping goalX across moves), line start and end. ok is false at the
// document's edges.
func (t *Tree) MoveCaret(pos Position, move CaretMove, goalX Unit) (next Position, newGoalX Unit, ok bool) {
	panic("unimplemented")
}

// CaretMove is a caret movement for [Tree.MoveCaret].
type CaretMove uint8

const (
	// MoveLeft and MoveRight: one grapheme in visual order.
	MoveLeft CaretMove = iota
	MoveRight
	// MoveUp and MoveDown: the nearest position to goalX on the
	// adjacent line.
	MoveUp
	MoveDown
	// MoveLineStart and MoveLineEnd: the visual ends of the line.
	MoveLineStart
	MoveLineEnd
	// MoveWordLeft and MoveWordRight: to the next word boundary.
	MoveWordLeft
	MoveWordRight
)

// TextInput is what an input method needs about the focused text: the
// radui window.TextInputSpec caret rectangle and surrounding text.
type TextInput struct {
	// Caret is the caret rect in viewport coordinates.
	Caret Rect
	// Surrounding is the rendered text of the caret's IFC around the
	// caret, at most 4 KiB on each side, and CaretOffset and
	// AnchorOffset are byte offsets in it.
	Surrounding               string
	CaretOffset, AnchorOffset int
}

// TextInputAt returns the IME geometry for a caret at pos with the
// selection anchored at anchor (anchor == pos when collapsed). The
// shell converts to window coordinates with the device scale and the
// window's position.
func (t *Tree) TextInputAt(pos, anchor Position) (TextInput, bool) { panic("unimplemented") }

// ClientRects returns an element's border boxes in viewport
// coordinates, one per fragment (Element.getClientRects); none for an
// element without boxes.
func (t *Tree) ClientRects(n Node) []Rect { panic("unimplemented") }

// BoundingRect returns the union of ClientRects (getBoundingClientRect);
// the zero Rect when there are none.
func (t *Tree) BoundingRect(n Node) Rect { panic("unimplemented") }

// ResolvedValue returns the resolved value of a property for
// getComputedStyle (CSSOM 9): for width, height, margin-*, padding-*,
// inset properties and line-height of an element with a box, the used
// value in px; for every other property, or when the element has no
// box, ok is false and the caller reports the cascade's computed value.
func (t *Tree) ResolvedValue(n Node, property string) (v []css.Value, ok bool) {
	panic("unimplemented")
}

// ScrollContainers returns the metadata of every scroll container in
// the current fragment tree, the viewport first, then in tree order.
// The shell builds scroll layers and scrollbars from it.
func (t *Tree) ScrollContainers() []*ScrollInfo { panic("unimplemented") }

// ScrollOffset returns a scroll container's current offset (the
// viewport's for nil).
func (t *Tree) ScrollOffset(n Node) Point { panic("unimplemented") }

// SetScrollOffset sets a scroll container's offset, clamped to its
// [ScrollInfo] Min and Max and snapped with [Snapping.ScrollOffset],
// and returns the value used. It does not dirty layout: only the paint
// emitter's scroll property and the viewport-coordinate queries change.
// Offsets survive relayout and are re-clamped when the scrollable area
// shrinks. n must be a scroll container or nil (the viewport); other
// nodes are ignored and give the zero Point.
func (t *Tree) SetScrollOffset(n Node, p Point) Point { panic("unimplemented") }
