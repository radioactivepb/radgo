package eventloop

import "time"

// Frame is one rendering opportunity, normally one display refresh
// (vsync). A Frame with a zero Seq or Time is invalid.
type Frame struct {
	// Seq numbers frames from one source; it must increase. Painter gets
	// it so the display-list transaction can carry it beside its own
	// epoch.
	Seq uint64
	// Time is the frame's target time by the loop's clock. Animation
	// frame callbacks receive it relative to each Global's TimeOrigin.
	Time time.Time
	// Interval is the refresh interval; zero means unknown, and 60 Hz
	// (16.7 ms) is assumed for idle-period sizing.
	Interval time.Duration
}

// FrameSource supplies rendering opportunities, typically from the
// window's vsync (an adapter in radui or niton) or a timer. The loop
// calls SetNeedsFrames on its own goroutine; the source delivers frames
// by calling Loop.Frame from any goroutine for as long as frames are
// wanted. A headless loop or a test calls Loop.Frame itself.
type FrameSource interface {
	// SetNeedsFrames reports whether the loop has anything to render
	// (animation frame callbacks, documents marked by SetNeedsRendering
	// or with pending style). A source may keep delivering frames after
	// false; the loop drops unwanted ones cheaply. Must not block.
	SetNeedsFrames(need bool)
}

// Frame delivers a rendering opportunity. If the loop wants a frame and
// no rendering task is queued, it queues one on SourceRendering; a frame
// that arrives while one is queued replaces it (frames coalesce, the
// newest wins). The rendering task is internal work and never refused by
// MaxPending. Frame returns ErrBadFrame for an invalid Frame or a Seq not
// above the last one, and ErrClosed on a closed loop. Safe for
// concurrent use.
func (l *Loop) Frame(f Frame) error { return errUnimplemented }

// SetNeedsRendering marks g's document as needing a rendering update (its
// DOM, style or layout changed), so the loop asks the FrameSource for
// frames. A nil g marks every document of the loop. Owner-only.
func (l *Loop) SetNeedsRendering(g *Global) { panic("sketch") }

// RenderStep names one step of "update the rendering" (8.1.7.3) that the
// loop delegates to RenderSteps. The constants are in the order the loop
// runs them; the loop runs each step for every document (in tree order)
// before it starts the next step.
type RenderStep uint8

// Rendering steps run through RenderSteps.RunStep, in this order. The
// steps the loop runs itself sit between them as noted: animation frame
// callbacks, style and layout (StyleUpdater, LayoutUpdater) and paint
// (Painter).
const (
	// StepReveal: reveal the document (view transitions; a no-op until
	// they exist).
	StepReveal RenderStep = iota + 1
	// StepAutofocus: flush autofocus candidates.
	StepAutofocus
	// StepResize: run the resize steps (resize at the Window).
	StepResize
	// StepScroll: run the scroll steps (pending scroll and scrollend
	// events).
	StepScroll
	// StepMediaQueries: evaluate media queries and report changes
	// (MediaQueryList change events).
	StepMediaQueries
	// StepAnimations: update animations and send events.
	StepAnimations
	// StepFullscreen: run the fullscreen steps.
	StepFullscreen
	// StepContextLost: canvas context lost and restored steps.
	StepContextLost

	// (the loop runs animation frame callbacks, then style and layout)

	// StepResizeObservers: gather and broadcast active resize
	// observations. While RunStep reports more for any document, the
	// loop runs style, layout and this step again for all documents.
	StepResizeObservers
	// StepFocusFixup: if the focused area is no longer focusable, run
	// the focusing steps for the viewport (blur).
	StepFocusFixup
	// StepViewTransitionOps: perform pending view transition operations
	// (a no-op until view transitions exist).
	StepViewTransitionOps
	// StepIntersectionObservers: run the update intersection observations
	// steps.
	StepIntersectionObservers
	// StepPaintTiming: record rendering time and mark paint timing
	// (first paint, first contentful paint).
	StepPaintTiming

	// (the loop calls Painter once for all documents)

	// StepTopLayerRemovals: process top layer removals (popovers and
	// dialogs leaving the top layer).
	StepTopLayerRemovals
)

// RenderSteps runs the DOM-side rendering steps for one document; web/dom
// or niton glue implements it. RunStep runs on the loop goroutine and
// may fire events and run script; the loop performs a microtask
// checkpoint after each call. For StepResizeObservers, more reports
// whether observations were delivered so style and layout must run
// again; it is ignored for other steps. Unknown steps must be ignored,
// so steps can be added. A non-nil error is reported to Options.OnError
// and the update continues; it never stops the loop.
type RenderSteps interface {
	RunStep(doc Document, step RenderStep, f Frame) (more bool, err error)
}

// StyleUpdater recomputes style for a document. Glue implements it by
// calling web/dom's Document.UpdateStyle(cascade, options) on the
// document behind doc. It runs on the loop goroutine. An error is
// reported to Options.OnError and that document skips layout and paint
// this frame.
type StyleUpdater interface {
	UpdateStyle(doc Document) error
}

// LayoutUpdater lays out a document after style (web/layout). It runs on
// the loop goroutine. An error is reported to Options.OnError and that
// document is left out of this frame's paint.
type LayoutUpdater interface {
	UpdateLayout(doc Document) error
}

// Painter paints all documents of one frame into one display-list
// transaction (image/gfx/displaylist): it records the changed pictures
// and layers of each document in docs (tree order, parents first; frames
// nest by the layout's iframe boxes) and commits a single Transaction to
// the compositor, so a frame is never shown half-updated. The loop does
// not see display-list types. Paint runs on the loop goroutine and must
// not wait for the GPU. docs is only valid during the call. An error is
// reported to Options.OnError.
type Painter interface {
	Paint(docs []Document, f Frame) error
}

// Rendering groups the rendering hooks of a window loop. Nil fields skip
// their steps, except Frames: without it the loop never renders. New
// copies the struct.
type Rendering struct {
	// Frames delivers rendering opportunities. Nil: the loop never
	// renders.
	Frames FrameSource
	// Steps runs the DOM-side steps (events, observers). Nil skips them.
	Steps RenderSteps
	// Style recomputes style. Nil skips style.
	Style StyleUpdater
	// Layout lays out after style. Nil skips layout.
	Layout LayoutUpdater
	// Paint records and commits the frame's display list. Nil skips
	// paint.
	Paint Painter
}

// UpdateStyleAndLayout runs style and layout for g's document now,
// outside a frame, for APIs that need current layout (getComputedStyle,
// offsetWidth, hit testing). It returns the hook's error, and nil
// without doing anything when the document is not fully active.
// Owner-only.
func (l *Loop) UpdateStyleAndLayout(g *Global) error { return errUnimplemented }
