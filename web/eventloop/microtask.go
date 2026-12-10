package eventloop

// QueueMicrotask appends fn to the microtask queue ("queue a microtask",
// 8.1.7.2). A microtask is a callback that runs at the next microtask
// checkpoint: right after the current task, or earlier when script
// finishes and the JavaScript stack is empty. Microtasks run in FIFO
// order, and a microtask queued by a microtask runs in the same
// checkpoint. MutationObserver delivery (dom.Agent.QueueMicrotask glue)
// and queueMicrotask() use it.
//
// There is one microtask queue per loop. Without a ScriptHost the loop
// keeps it. With a ScriptHost the queue is the JavaScript agent's job
// queue: QueueMicrotask hands fn to ScriptHost.EnqueueMicrotask, so Go
// microtasks and promise jobs share one FIFO and keep their relative
// order.
//
// It returns ErrQueueFull (wrapping ErrTooLarge) when
// Options.MaxMicrotaskQueue microtasks are queued, ErrClosed on a closed
// loop, or the ScriptHost's error. fn is retained until it runs or the
// loop closes. Owner-only.
func (l *Loop) QueueMicrotask(fn func()) error { return errUnimplemented }

// MicrotaskCheckpoint performs a microtask checkpoint (8.1.7.3, "perform a
// microtask checkpoint"). If a checkpoint is already running on this loop
// it returns at once (checkpoints never nest). Otherwise, in order:
//
//  1. Without a ScriptHost: run queued Go microtasks in FIFO order until
//     the queue is empty or Options.MaxMicrotasks have run; over the
//     budget, report ErrMicrotaskBudget and leave the rest for the next
//     checkpoint. With a ScriptHost: call RunJobs, which first polls
//     work from other goroutines and then drains the agent's job queue
//     (promise jobs and Go microtasks together). A watchdog calls
//     Interrupt if RunJobs runs longer than Options.ScriptTimeout; a
//     termination error from RunJobs is reported to Options.OnError and
//     the remaining jobs stay queued.
//  2. ScriptHost.NotifyRejectedPromises (unhandledrejection events).
//  3. ScriptHost.ClearKeptObjects (WeakRef targets may be collected).
//
// Panics in Go microtasks are recovered and reported as *PanicError with
// a zero Source; the checkpoint goes on. The loop calls it after every
// task and after each rendering step that runs callbacks; binding glue
// calls it in "clean up after running script" when the JavaScript stack
// becomes empty. Owner-only.
func (l *Loop) MicrotaskCheckpoint() { panic("sketch") }

// Wake asks the owner goroutine to run a turn soon, which polls the
// ScriptHost (ScriptHost.Poll) before picking a task. Wire the JavaScript
// agent's AgentOptions.Wake to it: the engine calls Wake from garbage
// collector goroutines when FinalizationRegistry or WeakMap work
// arrives. Wake never blocks and does nothing on a closed loop. Safe for
// concurrent use.
func (l *Loop) Wake() { panic("sketch") }

// ScriptHost connects a JavaScript engine to the loop. The method names
// are those of script/js's *Agent (RunJobs, EnqueueMicrotask, Poll,
// ClearKeptObjects, Interrupt, ClearInterrupt), so binding glue is a thin
// adapter; NotifyRejectedPromises is HTML's and lives in the glue, which
// collects rejections from the engine's PromiseRejectionTracker hook.
//
// The engine owns the single microtask FIFO; the loop decides when it
// drains. All methods run on the loop goroutine except Interrupt. The
// loop never calls ScriptHost methods re-entrantly from inside RunJobs.
//
// Promise jobs check "can run script" themselves, in the engine's
// HostHooks.RunJob glue: a job for a document that is not fully active,
// or with scripting disabled, is skipped there. The loop does not filter
// microtasks by document.
type ScriptHost interface {
	// EnqueueMicrotask appends fn to the agent's job queue. The glue
	// picks the realm (see DESIGN.md, open questions) and wraps fn as a
	// func() error that returns nil.
	EnqueueMicrotask(fn func()) error

	// RunJobs runs jobs until the queue is empty, polling first. It
	// returns the first termination error (interrupt, step limit) and
	// leaves the remaining jobs queued.
	RunJobs() error

	// Poll moves work that arrived from other goroutines into the agent
	// (FinalizationRegistry cleanups, which the glue's EnqueueCleanupJob
	// hook posts as SourceJSEngine tasks). Called at the start of a turn
	// after Wake.
	Poll()

	// NotifyRejectedPromises runs HTML's "notify about rejected promises"
	// for every environment settings object of this loop.
	NotifyRejectedPromises()

	// ClearKeptObjects runs ECMAScript ClearKeptObjects.
	ClearKeptObjects()

	// Interrupt asks running script to stop at its next safe point. The
	// flag is sticky until ClearInterrupt. The loop calls it from the
	// ScriptTimeout watchdog, Run's cancellation path and Close, on any
	// goroutine; it must be safe for concurrent use and must not block.
	Interrupt()

	// ClearInterrupt clears the interrupt flag. The loop calls it on the
	// owner goroutine before the next task after an interrupt, so an
	// interrupt stops only the script in progress (the page stays
	// usable). After Close the flag is left set.
	ClearInterrupt() error
}
