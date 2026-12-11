package layout

// WritingMode is the CSS writing-mode property: which way lines run and
// which way they stack. Stage 1 lays out only HorizontalTB; an element
// with another value is laid out as HorizontalTB and a [Diagnostic] of
// kind DiagUnsupported is recorded.
//
// The layout algorithms are written against logical sizes and offsets
// ([LogicalSize], [LogicalOffset]: inline axis along the line, block
// axis across lines). Only fragment building converts to physical
// coordinates, through [WritingMode.Physical]. Vertical modes later
// change that conversion, the line-box axis and glyph orientation, not
// the block and inline algorithms.
//
// The zero value is HorizontalTB.
type WritingMode uint8

const (
	// HorizontalTB: lines run horizontally and stack top to bottom
	// (Latin, Arabic, Hebrew, and CJK set horizontally).
	HorizontalTB WritingMode = iota
	// VerticalRL: lines run top to bottom and stack right to left
	// (traditional CJK). Stage 2.
	VerticalRL
	// VerticalLR: lines run top to bottom and stack left to right
	// (Mongolian). Stage 2.
	VerticalLR
	// SidewaysRL and SidewaysLR: like the vertical modes with all
	// glyphs rotated. Stage 2.
	SidewaysRL
	SidewaysLR
)

// IsHorizontal reports whether lines run horizontally.
func (w WritingMode) IsHorizontal() bool { return w == HorizontalTB }

// Direction is the CSS direction property: the inline base direction,
// which decides where lines start, the bidi paragraph level and which
// side "start" means in text-align and margins. The zero value is LTR.
type Direction uint8

const (
	// LTR: lines start on the left.
	LTR Direction = iota
	// RTL: lines start on the right (Arabic, Hebrew).
	RTL
)

// LogicalSize is a size along the inline axis (the direction lines run)
// and the block axis (the direction lines stack), in CSS px (Units). In
// HorizontalTB, Inline is the width and Block the height.
type LogicalSize struct{ Inline, Block Unit }

// LogicalOffset is an offset along the inline and block axes in CSS px
// (Units), measured from the inline-start and block-start edges of the
// containing box. In HorizontalTB with LTR, Inline is x and Block is y;
// with RTL, Inline is measured from the right edge.
type LogicalOffset struct{ Inline, Block Unit }

// Physical converts a logical rect inside a container of physical size
// outer (CSS px) to a physical rect relative to the container's
// top-left. For HorizontalTB with LTR it is the identity; with RTL the
// inline offset is mirrored: x = outer.W - off.Inline - size.Inline.
// Other writing modes panic until Stage 2 implements them; layout never
// calls it with them in Stage 1.
func (w WritingMode) Physical(d Direction, off LogicalOffset, size LogicalSize, outer Size) Rect {
	panic("unimplemented")
}

// Logical is the inverse of Physical.
func (w WritingMode) Logical(d Direction, r Rect, outer Size) (LogicalOffset, LogicalSize) {
	panic("unimplemented")
}
