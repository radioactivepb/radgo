package layout

// PaintPhase is a step of CSS 2 Appendix E painting within one
// stacking context. The paint emitter (web/layout/paint, which records
// displaylist commands; see DESIGN.md) turns each (fragment, phase)
// into commands under the chunk key NodeID<<4 | phase.
type PaintPhase uint8

const (
	// PhaseBackground: background colour, images and box-shadow, then
	// borders, of a block-level box, or the canvas for the root.
	PhaseBackground PaintPhase = iota
	// PhaseFloat: a float, painted as if it were a stacking context
	// without being one (Appendix E step 5).
	PhaseFloat
	// PhaseInlineBackground: backgrounds and borders of inline boxes
	// and atomic inlines' own painting, line by line.
	PhaseInlineBackground
	// PhaseSelection: selection highlight rects behind the text.
	PhaseSelection
	// PhaseText: text runs, then their decorations (underline and
	// overline before the text, line-through after, as CSS Text
	// Decoration 3 orders them).
	PhaseText
	// PhaseReplaced: a replaced element's content.
	PhaseReplaced
	// PhaseOutline: outlines, after all content of the stacking
	// context.
	PhaseOutline
	// PhaseCaret: the caret, last (Stage 1 draws it in the content
	// stream; a later compositor property can blink it without
	// repainting).
	PhaseCaret
)

// PaintVisitor receives the fragment tree in paint order from
// [Tree.Paint]. Calls nest: every Enter is matched by its Exit. Offsets
// are document coordinates of the fragment's border box, without any
// scroll offset applied (the emitter puts scrolled content in a
// displaylist layer whose Scroll offset is the [Tree.ScrollOffset]).
type PaintVisitor interface {
	// EnterStackingContext and ExitStackingContext bracket a stacking
	// context; its children come already sorted by z-index (negative,
	// then in-flow, then zero/auto positioned, then positive), so the
	// emitter only maps it to a layer or a PushLayer group when it has
	// opacity, blend, filter or a transform.
	EnterStackingContext(f *Fragment, origin Point)
	ExitStackingContext(f *Fragment)
	// EnterScroll and ExitScroll bracket a scroll container's
	// contents (not its own background and border, which come before
	// in the parent's sequence).
	EnterScroll(f *Fragment, origin Point, info *ScrollInfo)
	ExitScroll(f *Fragment)
	// EnterClip and ExitClip bracket content clipped by overflow:
	// hidden or clip without scrolling, by a border-box rounded clip
	// (border-radius), or by clip: rect().
	EnterClip(f *Fragment, clip Rect)
	ExitClip(f *Fragment)
	// Item paints one fragment in one phase.
	Item(f *Fragment, phase PaintPhase, origin Point)
}

// PaintOptions select optional painting for [Tree.Paint].
type PaintOptions struct {
	// Selection, when From != To, paints these selection rects.
	Selection struct{ From, To Position }
	// Caret, when Show is set, paints the caret at At.
	Caret struct {
		At   Position
		Show bool
	}
	// Dirty, when not empty, limits the walk to fragments whose ink
	// overflow intersects it (document coordinates); the emitter then
	// re-records only those chunks.
	Dirty Rect
}

// Paint walks the current fragment tree in paint order and calls v. It
// does not record anything itself, so it is the whole contract between
// layout and the display list: the oracle and GPU paths share it. It
// does nothing before the first successful Layout.
func (t *Tree) Paint(v PaintVisitor, opt PaintOptions) { panic("unimplemented") }
