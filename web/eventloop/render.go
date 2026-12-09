package eventloop

import "time"

// Frame is one rendering opportunity, normally one display refresh
// (vsync). The zero Frame is not valid; Loop.Frame rejects it.
type Frame struct {
	// Seq numbers frames from one source; it must increase. Paint
	// passes it on so the display-list transaction can carry it beside
	// its own epoch.
	Seq uint64
	// Time is the frame's target time by the loop's clock. Animation
	// frame callbacks receive it relative to each Global's TimeOrigin.
	Time time.Time
	// Interval is the refresh interval; zero means unknown (60 Hz is
	// assumed for idle-period sizing).
	Interval time.Duration
}

// FrameSource supplies rendering opportunities, typically from radui's
// window vsync or a timer. The loop calls SetNeedsFrames on its own
// goroutine; the source delivers frames by calling Loop.Frame from any
// goroutine for as long as frames are wanted. A headless loop or a test
// calls Loop.Frame itself.
type FrameSource interface {
	// SetNeedsFrames reports whether the loop has anything to render
	// (animation frame callbacks, invalidated style, layout or paint).
	// A source may keep delivering frames after false; extra frames are
	// dropped cheaply.
	SetNeedsFrames(need bool)
}

// Frame delivers a rendering opportunity. If the loop wants a frame and
// no rendering task is queued, it queues one on SourceRendering; a frame
// that arrives while one is queued replaces it (frames coalesce, the
// newest wins). Frame returns ErrClosed on a closed loop and ErrBadSource
// for a zero Frame. It is safe for concurrent use.
func (l *Loop) Frame(f Frame) error { panic("sketch") }

// SetNeedsRendering marks doc as needing a rendering update (its DOM,
// style or layout changed), so the loop asks the FrameSource for frames.
// A nil doc marks every document of the loop. Owner-only.
func (l *Loop) SetNeedsRendering(doc Document) { panic("sketch") }

// RenderStep names one step of "update the rendering" (8.1.7.3) that the
// loop delegates to RenderSteps. The constants are in the order the loop
// runs them for each document.
type RenderStep uint8

// Rendering steps run through RenderSteps.RunStep, in this order. The
// animation frame callbacks, style, layout and paint steps are not here:
// the loop runs the callbacks itself and calls StyleUpdater,
// LayoutUpdater and Painter for the others.
const (
	// StepReveal: reveal the document (view transitions; no-op in
	// Stage 1).
	StepReveal RenderStep = iota + 1
	// StepAutofocus: flush autofocus candidates.
	StepAutofocus
	// StepResize: run the resize steps (fire resize at the Window).
	StepResize
	// StepScroll: run the scroll steps (pending scroll and scrollend
	// events).
	StepScroll
	// StepMediaQueries: evaluate media queries and report changes
	// (MediaQueryList change events).
	StepMediaQueries
	// StepAnimations: update animations and send events (Web
	// Animations).
	StepAnimations
	// StepFullscreen: run the fullscreen steps.
	StepFullscreen
	// (the loop runs the animation frame callbacks here)

	// StepResizeObservers: gather and broadcast active resize
	// observations. The loop repeats style, layout and this step while
	// RunStep reports more observations, as the spec's loop does.
	StepResizeObservers
	// StepPaintTiming: mark paint timing (first paint, first
	// contentful paint).
	StepPaintTiming
	// StepIntersectionObservers: run the update intersection
	// observations steps, after layout and before paint.
	StepIntersectionObservers
)

// RenderSteps runs the DOM-side rendering steps for one document. web/dom
// (or niton glue) implements it. RunStep runs on the loop goroutine; the
// loop performs a microtask checkpoint after each step. For
// StepResizeObservers, more reports whether observations were delivered
// and style and layout must run again; it is ignored for other steps.
// Unknown steps must be ignored, so steps can be added. A non-nil error
// is reported to Options.OnError and the update continues.
type RenderSteps interface {
	RunStep(doc Document, step RenderStep, f Frame) (more bool, err error)
}

// StyleUpdater recalculates style for a document (web/css/cascade glue
// over web/dom). It runs on the loop goroutine. An error is reported to
// Options.OnError and the document skips layout and paint this frame.
type StyleUpdater interface {
	UpdateStyle(doc Document) error
}

// LayoutUpdater lays out a document after style (web/layout). It runs on
// the loop goroutine. An error is reported to Options.OnError and the
// document skips paint this frame.
type LayoutUpdater interface {
	UpdateLayout(doc Document) error
}

// Painter paints a laid-out document: it records the changed pictures
// and layers as an image/gfx/displaylist Transaction and commits it to
// the compositor, which applies it to its Scene. The loop does not see
// display-list types. Paint runs on the loop goroutine and must not wait
// for the GPU; committing hands the transaction off. An error is reported
// to Options.OnError.
type Painter interface {
	Paint(doc Document, f Frame) error
}

// Rendering groups the rendering hooks of a window loop. Nil fields skip
// their steps, except Frames: without it the loop never renders. The loop
// copies the struct in New.
type Rendering struct {
	Frames FrameSource
	Steps  RenderSteps
	Style  StyleUpdater
	Layout LayoutUpdater
	Paint  Painter
}

// UpdateStyleAndLayout runs style and layout for doc now, outside a
// frame, for APIs that need fresh layout (getComputedStyle, offsetWidth,
// hit testing). It returns the hook's error and does nothing for a doc
// not fully active. Owner-only.
func (l *Loop) UpdateStyleAndLayout(doc Document) error { panic("sketch") }
