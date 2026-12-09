package eventloop

import (
	"context"
	"time"
)

// Global is the loop-side state of one global object: a Window (with its
// Document) or, later, a WorkerGlobalScope. It holds the map of active
// timers, the animation frame callbacks, the idle callbacks and the
// document's loading state. Create it with Loop.NewGlobal; a zero Global
// is closed and its methods return ErrGlobalClosed. Methods are
// owner-only unless their doc says otherwise.
type Global struct {
	_ [0]func()
}

// NewGlobal registers a global with the loop. doc is the Window's
// Document, or nil for a worker global. The global's time origin (the
// zero of animation frame timestamps) is the clock's time now. It returns
// ErrClosed on a closed loop. Owner-only.
//
// Stage 1 has one Global per Document. The initial about:blank document,
// whose Window is reused by the next document, is an open question.
func (l *Loop) NewGlobal(doc Document) (*Global, error) { panic("sketch") }

// Document returns the global's document, or nil for a worker global or
// a zero Global. Safe for concurrent use.
func (g *Global) Document() Document { panic("sketch") }

// Loop returns the loop that owns g. Safe for concurrent use.
func (g *Global) Loop() *Loop { panic("sketch") }

// TimeOrigin returns the global's time origin by the loop's clock. Safe
// for concurrent use.
func (g *Global) TimeOrigin() time.Time { panic("sketch") }

// Context returns a context cancelled when g is closed (its document is
// unloaded or destroyed, or the loop closes). Pass it to fetches started
// for the document so they abort with it. Safe for concurrent use.
func (g *Global) Context() context.Context { panic("sketch") }

// Post queues fn as a task on src associated with g's document; it is
// Loop.Post(src, g.Document(), fn) and also returns ErrGlobalClosed after
// Close. Fetch callbacks ("queue a fetch task") and parser input use it.
// Safe for concurrent use.
func (g *Global) Post(src TaskSource, fn func()) error { panic("sketch") }

// Close removes g from its loop: its context is cancelled, its queued
// and held tasks are discarded, and its timers, animation frame callbacks
// and idle callbacks are dropped. Close is idempotent. Owner-only.
func (g *Global) Close() { panic("sketch") }

// TimerID identifies an active timer within one Global (the "map of
// active timers" key, 8.6 Timers). IDs are positive; zero is never used.
type TimerID int32

// SetTimeout runs the timer initialization steps (8.6) with repeat false:
// after delay, fn is queued on SourceTimer for g's document. A negative
// delay is treated as zero. If the current task is a timer task whose
// nesting level is above 5, a delay under 4 ms becomes 4 ms; the new
// timer's nesting level is the current one plus one (zero outside timer
// tasks). Timers with equal deadlines run in the order they were set. If
// the ID is cleared before the queued task runs, fn does not run. It
// returns ErrTooManyCallbacks or ErrGlobalClosed. Owner-only.
//
// The JavaScript glue converts the millisecond argument to a WebIDL long
// first, so out-of-range values wrap as they do in browsers.
func (g *Global) SetTimeout(fn func(), delay time.Duration) (TimerID, error) { panic("sketch") }

// SetInterval is SetTimeout with repeat true: after fn runs, the timer is
// set again with the same ID and delay (and the nesting rule applied
// again), unless fn cleared it. Owner-only.
func (g *Global) SetInterval(fn func(), delay time.Duration) (TimerID, error) { panic("sketch") }

// ClearTimer removes id from the map of active timers; it serves both
// clearTimeout and clearInterval, which share one ID space. Unknown IDs,
// zero and negative IDs are ignored. Owner-only.
func (g *Global) ClearTimer(id TimerID) { panic("sketch") }

// FrameCallbackID identifies an animation frame callback within one
// Global. IDs start at 1 and increase.
type FrameCallbackID uint32

// RequestAnimationFrame adds fn to the global's map of animation frame
// callbacks (Animation frames, 8.10) and makes the loop want a frame.
// At the next rendering update for g's document, fn is called with the
// frame timestamp, measured from TimeOrigin. Callbacks added while
// callbacks run wait for the following frame. It returns
// ErrTooManyCallbacks or ErrGlobalClosed, and ErrUnsupported on a worker
// global until worker rendering exists. Owner-only.
func (g *Global) RequestAnimationFrame(fn func(ts time.Duration)) (FrameCallbackID, error) {
	panic("sketch")
}

// CancelAnimationFrame removes id from the map. A callback cancelled by
// an earlier callback in the same frame does not run. Unknown IDs are
// ignored. Owner-only.
func (g *Global) CancelAnimationFrame(id FrameCallbackID) { panic("sketch") }

// IdleCallbackID identifies an idle callback within one Global. IDs
// start at 1 and increase.
type IdleCallbackID uint32

// IdleDeadline is passed to idle callbacks (requestIdleCallback). The
// zero IdleDeadline has no time remaining and did not time out.
type IdleDeadline struct {
	// DidTimeout is true when the callback runs because its timeout
	// passed, not because the loop was idle.
	DidTimeout bool
	end        time.Time
	clock      Clock
}

// TimeRemaining returns the time left in the idle period, never negative
// and never more than 50 ms. It is zero for a zero IdleDeadline.
func (d IdleDeadline) TimeRemaining() time.Duration { panic("sketch") }

// RequestIdleCallback queues fn to run in an idle period: when no other
// queue has a runnable task and the next frame and timer are far enough
// away. A positive timeout makes fn run as a SourceIdle task once it
// passes even if the loop never idles; zero means no timeout. It returns
// ErrTooManyCallbacks or ErrGlobalClosed. Owner-only.
func (g *Global) RequestIdleCallback(fn func(IdleDeadline), timeout time.Duration) (IdleCallbackID, error) {
	panic("sketch")
}

// CancelIdleCallback removes id. Unknown IDs are ignored. Owner-only.
func (g *Global) CancelIdleCallback(id IdleCallbackID) { panic("sketch") }
