// Package eventloop schedules everything a web page does, following the
// HTML Standard's event loop (8.1.7 Event loops): it decides when parser
// input, network callbacks, input events, timers, promise callbacks and
// rendering run, and it runs them all on one goroutine so the DOM needs
// no locks. It is written for the niton browser engine but has no
// browser dependencies: it imports only the standard library (and
// radlib's internal/errs).
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// STATUS: API SKETCH. Most bodies panic with "sketch" or return an error
// matching errors.ErrUnsupported; DESIGN.md in this directory is the
// specification of intent and the review target. TaskSource,
// PriorityPolicy, VirtualClock, SystemClock and the owner check are
// implemented.
//
// # When to use it
//
// Use it to drive documents (web/dom), style (web/css/cascade), layout
// (web/layout) and, later, JavaScript (script/js) the way a browser
// does: tasks, microtasks, setTimeout, requestAnimationFrame,
// DOMContentLoaded and load in the order pages expect.
//
// Do not use it as a general Go job scheduler or worker pool. It runs
// one task at a time on one goroutine by design; for parallel work use
// goroutines and hand results back with Post. It does not fetch,
// parse, dispatch DOM events or manage session history; those packages
// call into it.
//
// # Words used in this package
//
//   - Task: a func() queued on a task queue. The loop runs one task per
//     turn, then a microtask checkpoint.
//   - Task source: the label of where a task came from ([TaskSource]).
//     Tasks of one source run in order; the [Policy] picks between
//     sources.
//   - Microtask: a func() that runs at the next microtask checkpoint,
//     right after the current task. Promise callbacks and
//     MutationObserver delivery are microtasks.
//   - Global: one Window (with its Document) or worker scope ([Global]).
//     Timers, animation frame callbacks and lifecycle state belong to it.
//   - Fully active: the document is the one currently shown in its frame
//     and so are its ancestors. Tasks of a document that is not fully
//     active are held until it is again.
//   - Rendering opportunity: a display refresh ([Frame]). At each one the
//     loop runs "update the rendering": resize and scroll events,
//     animation frame callbacks, style, layout, observers, paint.
//   - Owner: the goroutine running the loop. See Ownership below.
//
// # Quick start
//
// A window loop with one document, driven by a real clock:
//
//	loop := eventloop.New(eventloop.KindWindow, &eventloop.Options{
//		OnError: func(err error) { log.Print(err) },
//	})
//	g, err := loop.NewGlobal(doc, nil) // doc implements eventloop.Document
//	if err != nil { ... }
//
//	// On the loop goroutine (inside tasks): timers and microtasks.
//	g.SetTimeout(10*time.Millisecond, func() { fmt.Println("timeout") })
//	loop.QueueMicrotask(func() { fmt.Println("microtask") })
//
//	// From any goroutine: hand work to the loop.
//	go func() {
//		for chunk := range body {
//			if err := g.PostWait(ctx, eventloop.SourceNetworking, func() { parse(chunk) }); err != nil {
//				return
//			}
//		}
//		_ = g.PostWait(ctx, eventloop.SourceNetworking, func() { g.Lifecycle().ParserFinished() })
//	}()
//
//	err = loop.Run(ctx) // blocks; this goroutine is now the owner
//
// Tests use a [VirtualClock] and drive the loop by hand with
// [Loop.Step], [Loop.RunUntilIdle] and [Loop.Advance]; see the examples.
//
// # Ownership
//
// One goroutine owns each [Loop] at a time: the goroutine running
// [Loop.Run], or, in tests, the one calling [Loop.Step],
// [Loop.RunUntilIdle] and [Loop.Advance]. Every task, microtask, timer
// callback, animation frame callback and rendering hook runs on it, and
// everything that touches the loop's documents must too. Other goroutines
// (network readers, image decoders, the frame source) hand work in with
// [Loop.Post], [Global.Post], [Global.PostWait], [Loop.Frame] and
// [Loop.Wake], which are safe for concurrent use. The doc comment of
// every method says which side it belongs to; "owner-only" means the
// owner goroutine.
//
// Ownership moves only between turns: Run or Step called while no turn is
// in progress makes the caller the owner, so Run may be called again from
// another goroutine after an earlier Run returned (the caller provides
// the happens-before edge, for example by waiting for Run to return).
// Owner-only methods called between turns must come from the goroutine
// that runs the loop next.
//
// Misuse is a programmer error and panics with an error wrapping
// [ErrWrongGoroutine]. An always-on atomic turn flag catches Run, Step,
// RunUntilIdle or Advance called while a turn is in progress (re-entry
// from a task, or a second driver). The full check, which compares
// goroutine IDs read from the stack on every owner-only call, is on in
// builds with -race and with [Options.CheckOwner]. The loop's panic
// recovery never swallows these panics: it re-panics them.
//
// # Plugging in DOM, layout, paint and JavaScript
//
// Browser glue (not this package) connects the pieces; neither this
// package nor web/dom or script/js imports another. One web/dom Agent
// belongs to one Loop: the glue sets the agent's QueueMicrotask hook to
// [Loop.QueueMicrotask]. Documents appear to the loop as [Document];
// style, layout and paint as [StyleUpdater], [LayoutUpdater] and
// [Painter]; the DOM's rendering steps as [RenderSteps]; vsync as
// [FrameSource]; a JavaScript agent as [ScriptHost]. Without them the
// loop still runs Go tasks, timers and microtasks.
//
// # Status
//
// Experimental: an API sketch. Nothing is implemented beyond the pieces
// the STATUS line at the top names, PanicError.Error and Unwrap, and the
// String methods of ReadyState and LifecycleEvent: a Loop cannot run
// yet. Worker and worklet loops, bfcache, session history,
// parser-blocking scripts and the JavaScript engine glue are later work.
package eventloop

import (
	"context"
	"errors"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Errors returned or wrapped by this package. Compare with errors.Is.
var (
	// ErrClosed is returned by Run, Step, Post and the other entry points
	// once the loop is closed, and by every method of a zero Loop.
	ErrClosed = errors.New("eventloop: loop closed")

	// ErrBadSource is returned when a TaskSource is zero, unknown, or
	// SourceRendering (which only the loop queues).
	ErrBadSource = errors.New("eventloop: invalid task source")

	// ErrBadFrame is returned by Loop.Frame for a Frame with a zero Seq
	// or Time, or a Seq not greater than the previous one.
	ErrBadFrame = errors.New("eventloop: invalid frame")

	// ErrTooLarge is wrapped by every error that reports a limit.
	ErrTooLarge = errors.New("eventloop: limit exceeded")

	// ErrQueueFull is returned by Post when the external task budget is
	// used up (Options.MaxPending, MaxPendingPerGlobal or InputReserve),
	// and by QueueMicrotask when Options.MaxMicrotaskQueue microtasks are
	// queued. It wraps ErrTooLarge. Producers should use Global.PostWait
	// or the one-task-in-flight pattern (DESIGN.md section 3) rather than
	// retry in a busy loop.
	ErrQueueFull = fmt.Errorf("%w: task queue full", ErrTooLarge)

	// ErrTooManyCallbacks is returned when a Global already holds
	// Options.MaxCallbacks timers, animation frame callbacks or idle
	// callbacks. It wraps ErrTooLarge.
	ErrTooManyCallbacks = fmt.Errorf("%w: too many callbacks", ErrTooLarge)

	// ErrMicrotaskBudget is reported to Options.OnError when one
	// checkpoint without a ScriptHost ran Options.MaxMicrotasks Go
	// microtasks; the rest stay queued for the next checkpoint. (With a
	// ScriptHost the bound is Options.ScriptTimeout.) It wraps
	// ErrTooLarge.
	ErrMicrotaskBudget = fmt.Errorf("%w: microtask budget exceeded", ErrTooLarge)

	// ErrStepLimit is returned by RunUntilIdle and Advance after
	// Options.MaxIdleSteps steps without reaching idle (a task that keeps
	// re-posting itself). It wraps ErrTooLarge.
	ErrStepLimit = fmt.Errorf("%w: loop did not become idle", ErrTooLarge)

	// ErrScriptTimeout is reported to Options.OnError when the
	// ScriptTimeout watchdog interrupted script in a task or a microtask
	// checkpoint. The loop keeps running.
	ErrScriptTimeout = errors.New("eventloop: script timed out")

	// ErrNotVirtual is returned by Advance when the loop's clock is not
	// a *VirtualClock.
	ErrNotVirtual = errors.New("eventloop: clock is not virtual")

	// ErrGlobalClosed is returned by Global methods after Global.Close
	// and by every method of a zero Global.
	ErrGlobalClosed = errors.New("eventloop: global closed")

	// ErrUnsupported is returned for features this loop kind does not
	// have yet, such as animation frames on a worker global. It wraps
	// errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("eventloop: unsupported operation")

	// ErrWrongGoroutine is wrapped by the panic value raised when an
	// owner-only method is called off the owner goroutine, or a driver
	// method (Run, Step, RunUntilIdle, Advance) is called during a turn.
	// It is never returned as an error.
	ErrWrongGoroutine = errors.New("eventloop: called off the loop goroutine")
)

// PanicError reports a panic recovered from a task, microtask or callback.
// The loop passes it to Options.OnError and keeps running; with no
// OnError, Run, Step and RunUntilIdle stop and return it. Panics wrapping
// ErrWrongGoroutine are not recovered.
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
	Source   TaskSource    // the task's source
	Global   *Global       // nil for tasks posted with Loop.Post
	Start    time.Time     // when the task started
	Duration time.Duration // the task plus its microtask checkpoint
}

// Kind is the kind of event loop (8.1.7.1 Definitions). The zero Kind is
// invalid: New with it returns a closed loop.
type Kind uint8

// Event loop kinds.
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
	DefaultMaxPending          = 1 << 16
	DefaultMaxPendingPerGlobal = 1 << 12
	DefaultInputReserve        = 1 << 10
	DefaultMaxCallbacks        = 1 << 16
	DefaultMaxMicrotasks       = 1 << 20
	DefaultMaxMicrotaskQueue   = 1 << 20
	DefaultMaxIdleSteps        = 1 << 20
	DefaultLongTask            = 50 * time.Millisecond
	DefaultScriptTimeout       = 10 * time.Second
)

// Options configures a Loop. A nil *Options means all defaults.
type Options struct {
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

	// OnError receives, on the loop goroutine, panics recovered from
	// tasks and callbacks (*PanicError), errors returned by rendering
	// hooks, termination errors from ScriptHost.RunJobs,
	// ErrMicrotaskBudget and ErrScriptTimeout. Nil means: a *PanicError
	// (a Go bug) stops Run, Step and RunUntilIdle, which return it; every
	// other error is dropped and the loop goes on, since pages can cause
	// them.
	OnError func(error)

	// OnLongTask is called on the loop goroutine after any task that ran
	// longer than LongTask. Nil means no reports.
	OnLongTask func(LongTask)

	// LongTask is the long-task threshold. Zero means DefaultLongTask.
	LongTask time.Duration

	// MaxPending bounds the externally posted tasks queued across all
	// queues, except SourceUserInteraction (see InputReserve). Tasks the
	// loop queues itself (due timers, lifecycle events, rendering) are
	// never counted or refused. Zero means DefaultMaxPending.
	MaxPending int

	// MaxPendingPerGlobal bounds the externally posted tasks queued for
	// one Global, so one document cannot use up MaxPending. Zero means
	// DefaultMaxPendingPerGlobal.
	MaxPendingPerGlobal int

	// InputReserve is a separate budget for SourceUserInteraction posts,
	// so input still gets in when MaxPending is used up. Zero means
	// DefaultInputReserve.
	InputReserve int

	// MaxCallbacks bounds, per Global, the active timers, animation frame
	// callbacks and idle callbacks, each counted separately. Zero means
	// DefaultMaxCallbacks.
	MaxCallbacks int

	// MaxMicrotasks bounds the Go microtasks run in one checkpoint when
	// there is no ScriptHost. Over it the loop reports
	// ErrMicrotaskBudget and leaves the rest for the next checkpoint.
	// Zero means DefaultMaxMicrotasks.
	MaxMicrotasks int

	// ScriptTimeout is the wall-clock limit, by the loop's Clock, for one
	// task or one microtask checkpoint while a ScriptHost is set. When it
	// passes, a watchdog calls ScriptHost.Interrupt (the hung-script
	// path), and the loop reports ErrScriptTimeout and calls
	// ClearInterrupt before the next task. Zero means
	// DefaultScriptTimeout.
	ScriptTimeout time.Duration

	// MaxMicrotaskQueue bounds the microtask queue length. Zero means
	// DefaultMaxMicrotaskQueue.
	MaxMicrotaskQueue int

	// MaxIdleSteps bounds the steps one RunUntilIdle (or one stop of
	// Advance) takes. Zero means DefaultMaxIdleSteps.
	MaxIdleSteps int

	// CheckOwner turns on the goroutine-ID owner check in builds without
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

// New returns a loop of the given kind configured by opt; nil means all
// defaults. New copies opt. A loop whose kind is zero or unknown is
// returned closed.
func New(kind Kind, opt *Options) *Loop { panic("sketch") }

// Kind returns the loop kind, or zero for a zero Loop. Safe for
// concurrent use.
func (l *Loop) Kind() Kind { panic("sketch") }

// Clock returns the loop's clock. Safe for concurrent use.
func (l *Loop) Clock() Clock { panic("sketch") }

// Run makes the calling goroutine the owner and runs the processing model
// (8.1.7.3) until ctx is done or Close is called. It blocks while there
// is nothing to do. On ctx cancellation it calls ScriptHost.Interrupt,
// lets the current task finish, and returns an error wrapping ctx.Err();
// the loop stays usable and Run may be called again, from any goroutine.
// After Close it tears down on its own goroutine and returns nil. It
// returns ErrClosed if the loop was already closed, and a *PanicError when
// Options.OnError is nil. Calling Run during a turn panics (see the
// package doc).
func (l *Loop) Run(ctx context.Context) error { return errUnimplemented }

// Step runs one turn on the calling goroutine, which becomes the owner:
// it reads the clock and queues the timers due at that time, picks one
// runnable task with the Policy, runs it, and performs a microtask
// checkpoint. It never blocks and never moves a VirtualClock. It reports
// whether a task ran. Errors are as for Run.
func (l *Loop) Step() (bool, error) { return false, errUnimplemented }

// RunUntilIdle calls Step until no task is runnable and no timer is due
// at the clock's current time. It returns the number of tasks run. It
// stops with ErrStepLimit after Options.MaxIdleSteps steps, and early
// with an error as Run does.
func (l *Loop) RunUntilIdle() (int, error) { return 0, errUnimplemented }

// Advance moves the loop's *VirtualClock forward by d. It stops at each
// timer deadline in deadline order, sets the clock to it and calls
// RunUntilIdle, then sets the clock to the end time and calls RunUntilIdle
// once more. It returns the total tasks run, ErrNotVirtual if the clock is
// not virtual, or an error as for RunUntilIdle. A negative d is treated
// as zero. Advance drives the loop, so it obeys the same rule as Step.
func (l *Loop) Advance(d time.Duration) (int, error) { return 0, errUnimplemented }

// Close closes the loop. From any goroutine it only marks the loop
// closed, cancels every Global's contexts, calls ScriptHost.Interrupt and
// wakes the owner; later Post calls return ErrClosed. The owner then
// tears down between tasks: queued tasks and microtasks are discarded
// without running, timers and callbacks are dropped, and Run returns nil.
// If no Run is active, the next Run or Step does the teardown and returns
// ErrClosed. Close is idempotent and always returns nil.
func (l *Loop) Close() error { return errUnimplemented }

// Post queues fn as a task, not associated with any document, on the
// queue for src (8.1.7.2 Queuing tasks). Tasks for a document go through
// Global.Post. Post never blocks and never runs fn itself. It returns
// ErrBadSource, ErrQueueFull or ErrClosed. Safe for concurrent use.
func (l *Loop) Post(src TaskSource, fn func()) error { return errUnimplemented }

// PostAfter runs "run steps after a timeout" (8.6 Timers) for a task not
// associated with a document: after delay on the loop's clock, fn is
// queued on src. Calls with equal deadlines are queued in call order. The
// returned cancel removes the pending step, or the queued task if it has
// not run, and reports whether fn was prevented from running. Loop
// queueing is internal, so the due task is never refused by MaxPending.
// It returns ErrBadSource or ErrClosed. Owner-only, and so is cancel.
func (l *Loop) PostAfter(delay time.Duration, src TaskSource, fn func()) (cancel func() bool, err error) {
	return nil, errUnimplemented
}

// CurrentSource returns the task source of the task now running:
// SourceRendering during the rendering update, zero between tasks and
// inside microtasks (a microtask is not part of its task for timer
// nesting). Owner-only.
func (l *Loop) CurrentSource() TaskSource { panic("sketch") }

// errUnimplemented is returned by sketch stubs that have an error
// result. It matches errors.ErrUnsupported (errors.Is).
var errUnimplemented = errs.Unsupported("eventloop: not implemented")
