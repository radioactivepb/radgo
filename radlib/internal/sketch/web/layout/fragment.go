package layout

import "git.radon.win/radon/radlib-go/v2/internal/sketch/web/layout/internal/fontset"

// FragmentKind is what a [Fragment] represents.
type FragmentKind uint8

const (
	// FragBox is a box's border box: a block, an inline-block, a
	// replaced element, the viewport, or one line's piece of an inline
	// box.
	FragBox FragmentKind = iota
	// FragLine is a line box. Its children are the line's text and
	// inline-level fragments in visual (left-to-right) order.
	FragLine
	// FragText is shaped text on one line in one font and at one bidi
	// level; see [Fragment.Text].
	FragText
)

// FragmentFlags describe a fragment beyond its kind; a set of bits.
type FragmentFlags uint16

const (
	// FragFirst and FragLast mark the first and last pieces of an inline
	// box split over lines or by a block. Only those carry the start and
	// end margins, borders and padding (box-decoration-break: slice).
	// In RTL the start side is the right.
	FragFirst FragmentFlags = 1 << iota
	FragLast
	// FragStackingContext: the box establishes a stacking context
	// (positioned with a z-index, opacity below 1, transform, filter,
	// the root, fixed or sticky positioning).
	FragStackingContext
	// FragHidden: visibility hidden. Laid out, not painted, not hit.
	FragHidden
	// FragHasLineBoxes: a block container whose children are line boxes
	// (it holds an inline formatting context).
	FragHasLineBoxes
	// FragFloat: a float (Stage 1b).
	FragFloat
	// FragOutOfFlow: an absolutely or fixed positioned box (Stage 1b).
	FragOutOfFlow
	// FragEllipsis: a text fragment that is a text-overflow ellipsis
	// (Stage 1c).
	FragEllipsis
	// FragHyphen: the text run ends with a hyphen that layout inserted.
	FragHyphen
)

// Fragment is the result of laying out a box, a line or a run of text: its
// size, its position in its parent fragment and its children (see "Boxes
// and fragments" in the package doc). Geometry is physical (x right, y
// down) and in CSS px as Units, after the writing-mode conversion.
//
// Lifetime and concurrency: fragments are immutable once [Tree.Layout]
// returns them and are shared between passes: a box whose constraint
// space and dirty bits did not change contributes the very same
// *Fragment to the next tree. A caller may keep a root fragment from an
// earlier pass and read it on any goroutine for as long as it likes; it
// stays valid and unchanged (but describes the old layout). Callers must
// not modify a fragment or any slice or struct it returns.
//
// The zero Fragment is not valid; only the Tree makes fragments.
type Fragment struct {
	kind     FragmentKind
	flags    FragmentFlags
	box      *Box
	offset   Point
	size     Size
	border   Edges
	padding  Edges
	children []*Fragment

	baseline      Unit
	lastBaseline  Unit
	hasBaseline   bool
	inkOverflow   Rect
	scrollOverflw Rect

	text     *TextRun
	line     *LineMetrics
	scroll   *ScrollInfo
	replaced *ReplacedPaint
}

// Kind returns the fragment's kind.
func (f *Fragment) Kind() FragmentKind { return f.kind }

// Flags returns the fragment's flags.
func (f *Fragment) Flags() FragmentFlags { return f.flags }

// Box returns the box that generated the fragment, nil for line boxes.
// The box may since have left the tree (see [Box] lifetime); its style
// is still the one the fragment was laid out with.
func (f *Fragment) Box() *Box { return f.box }

// Offset returns the top-left of the fragment's border box relative to
// its parent fragment's border box, in CSS px. Children of a line box are
// relative to the line box's own parent (the block container), not the
// line, so text can be placed without visiting lines.
func (f *Fragment) Offset() Point { return f.offset }

// Size returns the border-box size in CSS px. Line boxes have the line's
// width and height; text fragments the run's advance width and the line
// height.
func (f *Fragment) Size() Size { return f.size }

// Border returns the used border widths (CSS px). Inline box pieces that
// are not first or last have zero on the sliced sides.
func (f *Fragment) Border() Edges { return f.border }

// Padding returns the used padding (CSS px), sliced like Border.
func (f *Fragment) Padding() Edges { return f.padding }

// ContentRect returns the content box relative to the border box, in CSS
// px: the border box minus border and padding (minus scrollbar gutters
// for a scroll container).
func (f *Fragment) ContentRect() Rect { panic("unimplemented") }

// Children returns the child fragments: for a block container its
// block-level children or its line boxes, then its floats and the
// out-of-flow boxes it is the containing block of; for a line its items
// in visual order; nil for text. Child order is not paint order; use
// [Tree.Paint] for that. The slice must not be modified.
func (f *Fragment) Children() []*Fragment { return f.children }

// Baselines returns the first and last alphabetic baselines in CSS px
// from the top of the border box. ok is false when the fragment has none
// (an empty block, a replaced element); an atomic inline without one
// aligns its bottom margin edge instead.
func (f *Fragment) Baselines() (first, last Unit, ok bool) {
	return f.baseline, f.lastBaseline, f.hasBaseline
}

// InkOverflow returns the area the fragment and its descendants paint
// (shadows, outlines, glyph ink past the em box, text decorations),
// relative to the border box, in CSS px. It bounds paint damage and is
// never smaller than the border box.
func (f *Fragment) InkOverflow() Rect { return f.inkOverflow }

// ScrollableOverflow returns the scrollable overflow rect (CSS Overflow 3
// 2.2) relative to the border box, in CSS px: the padding box united with
// the margin boxes of in-flow children, line boxes and contained
// positioned boxes, extended by the end padding. For a scroll container
// it is the area that can be scrolled to.
func (f *Fragment) ScrollableOverflow() Rect { return f.scrollOverflw }

// Text returns the shaped run of a FragText fragment, nil for other
// kinds.
func (f *Fragment) Text() *TextRun { return f.text }

// Line returns the metrics of a FragLine fragment, nil for other kinds.
func (f *Fragment) Line() *LineMetrics { return f.line }

// Scroll returns the scroll metadata when the fragment is a scroll
// container, else nil.
func (f *Fragment) Scroll() *ScrollInfo { return f.scroll }

// Replaced returns paint data when the fragment is a replaced element,
// else nil.
func (f *Fragment) Replaced() *ReplacedPaint { return f.replaced }

// LineMetrics describe a line box. Immutable, like its fragment.
type LineMetrics struct {
	// Baseline is the line's alphabetic baseline in CSS px from the top
	// of the line box.
	Baseline Unit
	// Start and End are the line's byte range in its inline formatting
	// context's text content (see [TextRun.Start]).
	Start, End int
	// Width is the content's width before alignment, in CSS px;
	// Available is the width the line had (narrowed by floats).
	Width, Available Unit
	// Forced reports that the line ends with a forced break.
	Forced bool
}

// TextRun is shaped text on one line: glyphs in one font at one size,
// one style and one bidi level, in visual order. Immutable, like its
// fragment.
type TextRun struct {
	// Font is the font to draw with, as font/fontset chose it: the
	// loaded font (fontset.Font, whose ID keys the display-list font
	// resource), the used size in CSS px, synthetic bold and slant (in
	// degrees), and Invisible during a font-display block period, when
	// paint draws nothing. Never nil. Shared and immutable.
	Font *fontset.UsedFont
	// Baseline is the run's baseline in CSS px from the top of its
	// fragment.
	Baseline Unit
	// Glyphs are positioned from the fragment's left edge on the
	// baseline. Each X is the pen position computed from the run start
	// in font units and rounded once (never accumulated), so long runs
	// do not drift.
	Glyphs []Glyph
	// Level is the bidi embedding level: odd is right-to-left, and the
	// glyphs are then already in visual (left-to-right) order.
	Level uint8
	// Start and End are the run's byte range in the inline formatting
	// context's text content: the UTF-8 string layout builds from the
	// context's text nodes after white-space processing, with U+FFFC
	// for each atomic inline and bidi control characters for
	// unicode-bidi. They are not DOM offsets; use [Tree.PositionAt] and
	// the caret methods to convert.
	Start, End int
}

// Glyph is one positioned glyph of a [TextRun].
type Glyph struct {
	// ID is the glyph index in the run's font (sfnt.GlyphID).
	ID uint16
	// X and Y are the pen position in CSS px relative to the fragment's
	// left edge and the run's baseline; Y grows down (a superscript
	// mark has negative Y).
	X, Y Unit
	// Cluster is the byte offset in the IFC text content of the first
	// character the glyph belongs to.
	Cluster int
}

// ReplacedPaint is what paint needs for a replaced element. Immutable,
// like its fragment.
type ReplacedPaint struct {
	// Handle is the [Replaced.PaintHandle] at layout time.
	Handle uint64
	// Content is the content box and Dest where the content is drawn
	// after object-fit and object-position, both relative to the border
	// box in CSS px. Dest may extend past Content (object-fit: cover);
	// paint clips to Content.
	Content, Dest Rect
	// AltText is set when a broken image was laid out as its alt text;
	// Handle is then 0 and the text is in the fragment's children.
	AltText bool
}

// ScrollInfo is a scroll container's metadata for the shell and the
// compositor: enough to build a displaylist layer with a Scroll, route
// wheel and keyboard scrolling and draw scrollbars without asking layout
// again. Immutable, like its fragment. All values are CSS px.
type ScrollInfo struct {
	// Node is the scroll container's element; nil for the viewport.
	Node Node
	// Client is the scrollport (padding box minus scrollbars and
	// gutters) relative to the border box.
	Client Rect
	// Content is the scrollable area relative to the scrollport's
	// top-left at scroll offset 0. In RTL boxes it can start at a
	// negative x.
	Content Rect
	// Min and Max are the scroll offset range. Min is 0 except in RTL
	// (negative x); Max never falls below Min.
	Min, Max Point
	// ScrollX and ScrollY report whether the user may scroll each axis
	// (false for overflow hidden, which only script and focus scroll).
	ScrollX, ScrollY bool
	// Gutters are the space reserved for classic scrollbars on each side
	// ([Config.ScrollbarWidth] and scrollbar-gutter); all zero with
	// overlay scrollbars.
	Gutters Edges
}
