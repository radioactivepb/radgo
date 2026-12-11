package eventloop

import (
	"context"
	"time"
)

// Global is the loop-side state of one global object: a Window with its
// Document, or later a WorkerGlobalScope. It holds the document's held
// tasks, the map of active timers, the animation frame callbacks, the
// idle callbacks and the document lifecycle. Create it with
// Loop.NewGlobal; it lives until Global.Close or Loop.Close. A zero
// Global is closed and its methods return ErrGlobalClosed. Methods are
// owner-only unless their doc says otherwise.
type Global struct {
	_ [0]func()
}

// NewGlobal registers a global with the loop. doc is the Window's
// Document, or nil for a worker global. parent is the Global of the
// document that contains this one in a frame (an iframe's parent), or
// nil for a top-level document; it fixes the tree order in which the
// rendering update visits documents (parents before children). The new
// global starts fully active, visible, with ReadyStateLoading and its
// time origin (the zero of animation frame timestamps) at the clock's
// current time. It returns ErrClosed on a closed loop, ErrGlobalClosed
// if parent is closed, and ErrUnsupported for a parent on another loop.
// Owner-only.
//
// Stage 1 has one Global per Document. The initial about:blank document,
// whose Window is reused by the next document, is an open question.
func (l *Loop) NewGlobal(doc Document, parent *Global) (*Global, error) { return nil, errUnimplemented }

// Document returns the global's document, or nil for a worker global or
// a zero Global. Safe for concurrent use.
func (g *Global) Document() Document { panic("sketch") }

// Parent returns the parent Global given to NewGlobal, or nil. Safe for
// concurrent use.
func (g *Global) Parent() *Global { panic("sketch") }

// Loop returns the loop that owns g, or nil for a zero Global. Safe for
// concurrent use.
func (g *Global) Loop() *Loop { panic("sketch") }

// TimeOrigin returns the global's time origin by the loop's clock. Safe
// for concurrent use.
func (g *Global) TimeOrigin() time.Time { panic("sketch") }

// Context returns a context cancelled when g closes (its document is
// unloaded or destroyed, or the loop closes). Pass it to work that must
// not outlive the document, such as subresource fetches. Storing a
// context in a struct departs from API.md's context rule on purpose:
// the context here is the document's lifetime, which the caller cannot
// know. Safe for concurrent use.
func (g *Global) Context() context.Context { panic("sketch") }

// SetFullyActive records whether g's document is fully active: it is the
// active document of its navigable and every ancestor document is too.
// Navigation code pushes this when it changes; the loop never asks the
// document. While false, g's tasks are held (not run, not dropped) and
// its timers keep counting; when true again, held tasks become runnable
// in their original order. Owner-only.
func (g *Global) SetFullyActive(active bool) { panic("sketch") }

// FullyActive returns the value last set by SetFullyActive (true for a
// new Global, false for a zero or closed one). Owner-only.
func (g *Global) FullyActive() bool { panic("sketch") }

// Post queues fn as a task on src associated with g's document (8.1.7.2,
// "queue a global task"). Held while the document is not fully active;
// discarded unrun if g closes first, which the loop checks again when the
// task is dequeued. Fetch callbacks ("queue a fetch task") and parser
// input use it. It counts against Options.MaxPending (or InputReserve for
// SourceUserInteraction) and MaxPendingPerGlobal, and returns
// ErrQueueFull, ErrBadSource, ErrGlobalClosed or ErrClosed. It never
// blocks. Safe for concurrent use.
func (g *Global) Post(src TaskSource, fn func()) error { return errUnimplemented }

// PostWait is Post that waits for room instead of returning ErrQueueFull.
// It returns when the task is queued (nil), when ctx is done (an error
// wrapping ctx.Err()), or with ErrBadSource, ErrGlobalClosed or
// ErrClosed. It must not be called on the loop goroutine, where it would
// wait for itself; there it panics with ErrWrongGoroutine. Safe for
// concurrent use from other goroutines.
func (g *Global) PostWait(ctx context.Context, src TaskSource, fn func()) error {
	return errUnimplemented
}

// PostAfter is Loop.PostAfter for a task associated with g's document.
// The due task is queued internally and never refused by MaxPending. It
// returns ErrBadSource or ErrGlobalClosed. Owner-only, and so is cancel.
func (g *Global) PostAfter(delay time.Duration, src TaskSource, fn func()) (cancel func() bool, err error) {
	return nil, errUnimplemented
}

// Close removes g from its loop: its contexts are cancelled, its queued
// and held tasks are discarded, its timers, animation frame callbacks and
// idle callbacks are dropped, and it leaves the rendering update. Child
// globals are not closed with it; navigation closes them first. Close is
// idempotent. Owner-only.
func (g *Global) Close() { panic("sketch") }

// TimerID identifies an active timer within one Global (the key of the
// "map of active timers", 8.6 Timers). IDs are positive; zero is never
// used. setTimeout and setInterval share one ID space.
type TimerID int32

// SetTimeout runs the timer initialization steps (8.6) with repeat false:
// after delay, fn is queued on SourceTimer for g's document. A negative
// delay is treated as zero. Nesting: if the current task is a timer task
// whose nesting level is above 5, a delay under 4 ms becomes 4 ms; the
// new timer's level is the current task's level plus one (a microtask or
// a non-timer task counts as level 0). Timers with equal deadlines run
// in the order they were set. If the ID is cleared before the queued
// task runs, fn does not run. IDs count up from 1 and skip IDs in use
// when they wrap. It returns ErrTooManyCallbacks (wrapping ErrTooLarge)
// or ErrGlobalClosed. fn is retained until it runs or is cleared.
// Owner-only.
//
// The JavaScript glue converts the millisecond argument with WebIDL long
// first, so out-of-range values wrap as they do in browsers.
func (g *Global) SetTimeout(delay time.Duration, fn func()) (TimerID, error) {
	return 0, errUnimplemented
}

// SetInterval is SetTimeout with repeat true: after fn runs, the timer is
// set again with the same ID and delay, and the nesting rule applies
// again, unless fn cleared it. Owner-only.
func (g *Global) SetInterval(delay time.Duration, fn func()) (TimerID, error) {
	return 0, errUnimplemented
}

// ClearTimer removes id from the map of active timers; it serves both
// clearTimeout and clearInterval. Unknown, zero and negative IDs are
// ignored. Owner-only.
func (g *Global) ClearTimer(id TimerID) { panic("sketch") }

// SetTimerAlignment turns on background timer throttling for g: while
// its document is hidden, timer deadlines are rounded up to the next
// multiple of align (Chrome uses 1 s). Zero, the default, turns it off.
// Visible documents are never throttled. Owner-only.
func (g *Global) SetTimerAlignment(align time.Duration) { panic("sketch") }

// FrameCallbackID identifies an animation frame callback within one
// Global. IDs start at 1 and increase.
type FrameCallbackID uint32

// RequestAnimationFrame adds fn to the global's map of animation frame
// callbacks (Animation frames, 8.10) and makes the loop want a frame. In
// the next rendering update that includes g's document, fn is called
// with the frame time as a duration since TimeOrigin. Callbacks added
// while callbacks run wait for the following frame. It returns
// ErrTooManyCallbacks, ErrGlobalClosed, or ErrUnsupported on a worker
// global. fn is retained until it runs or is cancelled. Owner-only.
func (g *Global) RequestAnimationFrame(fn func(ts time.Duration)) (FrameCallbackID, error) {
	return 0, errUnimplemented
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
// and never more than 50 ms. It is zero for a zero IdleDeadline and when
// DidTimeout is true.
func (d IdleDeadline) TimeRemaining() time.Duration { panic("sketch") }

// RequestIdleCallback queues fn to run in an idle period: when no other
// queue has a runnable task and the next frame and timer are far enough
// away, it runs as a SourceIdle task. A positive timeout makes fn run
// once it passes even if the loop never idles; such a call is queued on
// SourceTimer, so it gets timer priority, not idle priority. Zero means
// no timeout. It returns ErrTooManyCallbacks or ErrGlobalClosed. fn is
// retained until it runs or is cancelled. Owner-only.
func (g *Global) RequestIdleCallback(timeout time.Duration, fn func(IdleDeadline)) (IdleCallbackID, error) {
	return 0, errUnimplemented
}

// CancelIdleCallback removes id. Unknown IDs are ignored. Owner-only.
func (g *Global) CancelIdleCallback(id IdleCallbackID) { panic("sketch") }
