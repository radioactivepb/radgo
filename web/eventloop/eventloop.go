// Package eventloop is an API sketch of the HTML Standard event loop
// (8.1.7 Event loops) for the niton browser engine: task sources and task
// queues, the microtask queue and microtask checkpoint, timers
// (8.6 Timers), animation frame callbacks, idle callbacks, the "update the
// rendering" steps, and the document loading tasks (readiness,
// DOMContentLoaded, load, unload, visibility).
//
// STATUS: API SKETCH. Most bodies panic with "sketch"; DESIGN.md in this
// directory is the specification of intent and the review target.
// TaskSource, PriorityPolicy and VirtualClock are implemented.
//
// # Ownership
//
// One goroutine owns each [Loop]: the goroutine that calls [Loop.Run], or,
// in tests, the one that calls [Loop.Step], [Loop.RunUntilIdle] and
// [Loop.Advance]. Every task, microtask, timer callback, animation frame
// callback and rendering hook runs on it, and everything that touches the
// loop's documents must too. Other goroutines (network readers, image
// decoders, the frame source) hand work in with [Loop.Post],
// [Global.Post] and [Loop.Frame], which are safe for concurrent use. The
// doc comment of every method says which side it belongs to. Calling an
// owner-only method from another goroutine is a programmer error: builds
// with -race, and loops created with [Options.CheckOwner], panic with a
// message wrapping [ErrWrongGoroutine].
//
// # Model
//
//	loop := eventloop.New(&eventloop.Options{Kind: eventloop.KindWindow})
//	g, _ := loop.NewGlobal(doc)              // one per Window
//	g.SetTimeout(func() { ... }, 10*time.Millisecond)
//	go func() { g.Post(eventloop.SourceNetworking, parseChunk) }()
//	err := loop.Run(ctx)
//
// Without a JavaScript engine, Go functions are the tasks, microtasks and
// callbacks. The engine plugs in through [ScriptHost] and by queueing its
// promise jobs with [Loop.QueueMicrotask]. DOM, style, layout and paint
// plug in through [Document], [RenderSteps], [StyleUpdater],
// [LayoutUpdater] and [Painter]. The package imports only the standard
// library; it does not import radui-go or the display list.
//
// # Status
//
// Experimental: an API sketch. Nothing is implemented beyond the types
// named above; worker and worklet loops, bfcache, session history,
// parser-blocking scripts and the JavaScript engine glue are later work.
package eventloop

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Errors returned or wrapped by this package. Compare with errors.Is.
var (
	// ErrClosed is returned by Run, Step, Post and the other entry points
	// once the loop is closed, and by every method of a zero Loop.
	ErrClosed = errors.New("eventloop: loop closed")

	// ErrBadSource is returned when a TaskSource is zero or unknown.
	ErrBadSource = errors.New("eventloop: invalid task source")

	// ErrQueueFull is returned by Post when the loop already holds
	// Options.MaxPending tasks. The caller should wait for an earlier
	// task to run (for example, post the next body chunk from the task
	// that parsed the previous one) instead of retrying in a busy loop.
	ErrQueueFull = errors.New("eventloop: task queue full")

	// ErrTooManyCallbacks is returned when a Global already holds
	// Options.MaxCallbacks timers, animation frame callbacks or idle
	// callbacks.
	ErrTooManyCallbacks = errors.New("eventloop: too many callbacks")

	// ErrMicrotaskBudget is reported to Options.OnError when one
	// microtask checkpoint ran Options.MaxMicrotasks microtasks. The rest
	// stay queued and run at the next checkpoint.
	ErrMicrotaskBudget = errors.New("eventloop: microtask budget exceeded")

	// ErrNotVirtual is returned by Advance when the loop's clock is not
	// a *VirtualClock.
	ErrNotVirtual = errors.New("eventloop: clock is not virtual")

	// ErrGlobalClosed is returned by Global methods after Global.Close.
	ErrGlobalClosed = errors.New("eventloop: global closed")

	// ErrUnsupported is returned for features this loop kind does not
	// have yet, such as animation frames on a worker global. It wraps
	// errors.ErrUnsupported.
	ErrUnsupported = fmt.Errorf("eventloop: %w", errors.ErrUnsupported)

	// ErrWrongGoroutine is wrapped by the panic value raised when an
	// owner-only method is called from another goroutine while owner
	// checks are on. It is never returned as an error.
	ErrWrongGoroutine = errors.New("eventloop: called off the loop goroutine")
)

// PanicError reports a panic recovered from a task, microtask or callback.
// The loop passes it to Options.OnError and keeps running; with no
// OnError, Run, Step and RunUntilIdle stop and return it.
type PanicError struct {
	Source TaskSource // the task source; zero for a microtask
	Value  any        // the value passed to panic
	Stack  []byte     // the stack of the panicking goroutine
}

// Error returns "eventloop: panic in <source> task: <value>".
func (e *PanicError) Error() string {
	return fmt.Sprintf("eventloop: panic in %v task: %v", e.Source, e.Value)
}

// Unwrap returns Value if it is an error, else nil.
func (e *PanicError) Unwrap() error {
	err, _ := e.Value.(error)
	return err
}

// LongTask describes a task that ran longer than Options.LongTask, as the
// Long Tasks API reports it. Times come from the loop's Clock.
type LongTask struct {
	Source   TaskSource
	Doc      Document // nil for tasks not associated with a document
	Start    time.Time
	Duration time.Duration // the task plus its microtask checkpoint
}

// Kind is the kind of event loop (8.1.7.1 Definitions).
type Kind uint8

// Event loop kinds. The zero Kind is invalid: New with it returns a
// closed loop.
const (
	// KindWindow is the loop of a similar-origin window agent. It owns
	// documents and has rendering opportunities.
	KindWindow Kind = iota + 1
	// KindWorker is the loop of a dedicated, shared or service worker
	// agent: no documents and no rendering. Sketched only; see DESIGN.md.
	KindWorker
	// KindWorklet is the loop of a worklet agent. Not implemented.
	KindWorklet
)

// Default limits used when the matching Options field is zero.
const (
	DefaultMaxPending    = 1 << 16
	DefaultMaxCallbacks  = 1 << 16
	DefaultMaxMicrotasks = 1 << 20
	DefaultLongTask      = 50 * time.Millisecond
)

// Options configures a Loop. The zero Options, and a nil *Options, give a
// loop with Kind zero, which is closed; set Kind.
type Options struct {
	// Kind is the loop kind. Zero makes New return a closed loop.
	Kind Kind

	// Clock supplies the time. Nil means SystemClock. Pass a
	// *VirtualClock for deterministic tests.
	Clock Clock

	// Policy chooses which task queue to service. Nil means a zero
	// *PriorityPolicy.
	Policy Policy

	// Rendering holds the rendering hooks of a window loop. A nil
	// Rendering, or one with a nil Frames, means the loop never has a
	// rendering opportunity. Ignored for other kinds.
	Rendering *Rendering

	// Script connects a JavaScript engine. Nil means no engine: the
	// checkpoint skips the rejected-promise and kept-objects steps.
	Script ScriptHost

	// OnError receives panics recovered from tasks and callbacks
	// (*PanicError), errors returned by rendering hooks, and
	// ErrMicrotaskBudget. It runs on the loop goroutine. Nil means the
	// first such error stops Run, Step and RunUntilIdle, which return it.
	OnError func(error)

	// OnLongTask is called on the loop goroutine after any task that ran
	// longer than LongTask. Nil means no reports.
	OnLongTask func(LongTask)

	// LongTask is the long-task threshold. Zero means DefaultLongTask.
	LongTask time.Duration

	// MaxPending bounds the tasks queued across all queues. Zero means
	// DefaultMaxPending.
	MaxPending int

	// MaxCallbacks bounds, per Global, the active timers, animation frame
	// callbacks and idle callbacks, each counted separately. Zero means
	// DefaultMaxCallbacks.
	MaxCallbacks int

	// MaxMicrotasks bounds the microtasks run in one checkpoint. Zero
	// means DefaultMaxMicrotasks.
	MaxMicrotasks int

	// CheckOwner turns on the owner-goroutine check in builds without
	// -race (it is always on with -race). It costs a stack read per
	// owner-only call.
	CheckOwner bool
}

// Loop is one event loop. Create it with New; a zero Loop is closed and
// every method on it returns ErrClosed (or does nothing where there is no
// error result). Methods are owner-only unless their doc says they are
// safe for concurrent use.
type Loop struct {
	_ [0]func() // not comparable; fields come with the implementation
}

// New returns a loop configured by opt; nil means the zero Options. New
// copies opt. A loop whose Kind is zero or unknown is returned closed.
func New(opt *Options) *Loop { panic("sketch") }

// Kind returns the loop kind, or zero for a zero Loop. Safe for
// concurrent use.
func (l *Loop) Kind() Kind { panic("sketch") }

// Clock returns the loop's clock. Safe for concurrent use.
func (l *Loop) Clock() Clock { panic("sketch") }

// Run makes the calling goroutine the loop's owner and runs the
// processing model (8.1.7.3) until ctx is done or Close is called. It
// blocks while there is nothing to do. On ctx cancellation it calls
// ScriptHost.Interrupt, lets the current task finish, and returns an
// error wrapping ctx.Err(). After Close it returns nil. It returns
// ErrClosed if the loop was already closed, and the first error when
// Options.OnError is nil. Run must not be called again while it runs, nor
// from inside a task.
func (l *Loop) Run(ctx context.Context) error { panic("sketch") }

// Step runs one iteration of the processing model on the calling
// goroutine, which becomes the owner: it moves due timers to the timer
// queue, picks one runnable task with the Policy, runs it, and performs a
// microtask checkpoint. It never blocks and never reads the clock forward.
// It reports whether a task ran. Errors are as for Run.
func (l *Loop) Step() (bool, error) { panic("sketch") }

// RunUntilIdle calls Step until no task is runnable and no timer is due
// at the clock's current time. It returns the number of tasks run. It
// stops early, with the error, as Run does. Owner-only.
func (l *Loop) RunUntilIdle() (int, error) { panic("sketch") }

// Advance moves the loop's *VirtualClock forward by d. It stops at each
// timer deadline in deadline order, sets the clock to it and calls
// RunUntilIdle, then sets the clock to the end time and calls RunUntilIdle
// once more. It returns the total tasks run, ErrNotVirtual if the clock is
// not virtual, or an error as for Run. A negative d is treated as zero.
// Owner-only.
func (l *Loop) Advance(d time.Duration) (int, error) { panic("sketch") }

// Close stops the loop: Run returns nil after the current task, every
// Global is closed (its context cancelled, its timers and callbacks
// dropped), queued tasks and microtasks are discarded without running,
// and later Post calls return ErrClosed. Close is safe for concurrent use
// and idempotent; it always returns nil.
func (l *Loop) Close() error { panic("sketch") }

// Post queues a task that runs fn on the task queue for src (8.1.7.2
// Queuing tasks). doc associates the task with a document: while doc is
// not fully active the task is held in place and later tasks of the same
// source may run past it; when doc's Global closes, its held tasks are
// discarded. A nil doc means no document. Post never blocks and never
// runs fn itself. It returns ErrBadSource, ErrQueueFull or ErrClosed.
// Post is safe for concurrent use; doc is only stored, not called.
func (l *Loop) Post(src TaskSource, doc Document, fn func()) error { panic("sketch") }

// PostAfter runs the HTML "run steps after a timeout" algorithm (8.6
// Timers): after d on the loop's clock, it queues fn as a task on src for
// doc. Calls with equal deadlines are queued in call order. The returned
// cancel removes the pending step, or the queued task if it has not run;
// it reports whether fn was prevented from running. HostEnqueueTimeoutJob
// glue uses this. Owner-only, and so is cancel.
func (l *Loop) PostAfter(d time.Duration, src TaskSource, doc Document, fn func()) (cancel func() bool, err error) {
	panic("sketch")
}

// CurrentSource returns the task source of the task now running, or zero
// between tasks and during rendering. Owner-only.
func (l *Loop) CurrentSource() TaskSource { panic("sketch") }
