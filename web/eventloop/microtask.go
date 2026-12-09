package eventloop

// QueueMicrotask appends fn to the loop's microtask queue (8.1.7.2,
// "queue a microtask"). It runs at the next microtask checkpoint: after
// the current task, or when the JavaScript stack empties ("clean up after
// running script"). A microtask queued by a microtask runs in the same
// checkpoint. This is how MutationObserver delivery, queueMicrotask() and,
// through ScriptHost glue, HostEnqueuePromiseJob reach the loop. It
// returns ErrClosed on a closed loop. Owner-only.
func (l *Loop) QueueMicrotask(fn func()) error { panic("sketch") }

// MicrotaskCheckpoint performs a microtask checkpoint (8.1.7.3, "perform a
// microtask checkpoint"). If a checkpoint is already running it returns
// at once. Otherwise it runs queued microtasks in FIFO order until the
// queue is empty or Options.MaxMicrotasks have run (then it reports
// ErrMicrotaskBudget and leaves the rest queued), then calls
// ScriptHost.NotifyRejectedPromises and ScriptHost.ClearKeptObjects.
// Panics in microtasks are recovered and reported as *PanicError with a
// zero Source; the checkpoint goes on. The loop calls it after every task
// and after each rendering step that runs callbacks; binding glue calls it
// when the JavaScript execution context stack becomes empty. Owner-only.
func (l *Loop) MicrotaskCheckpoint() { panic("sketch") }

// ScriptHost connects a JavaScript engine (script/js, not yet written) to
// the loop. The engine-to-host direction does not need this interface:
// glue implements the engine's HostEnqueuePromiseJob with
// Loop.QueueMicrotask, HostEnqueueFinalizationRegistryCleanupJob with
// Loop.Post(SourceJSEngine, ...), and HostEnqueueTimeoutJob with
// Loop.PostAfter. ScriptHost is the host-to-engine direction. Methods run
// on the loop goroutine except Interrupt.
type ScriptHost interface {
	// NotifyRejectedPromises runs "notify about rejected promises" for
	// every environment settings object of this loop, firing
	// unhandledrejection and rejectionhandled. Called at the end of each
	// microtask checkpoint.
	NotifyRejectedPromises()

	// ClearKeptObjects runs ECMAScript ClearKeptObjects (the WeakRef
	// kept list). Called at the end of each microtask checkpoint, after
	// NotifyRejectedPromises.
	ClearKeptObjects()

	// Interrupt asks running script to stop at its next safe point
	// (agent.Interrupt). The loop calls it from Run's cancellation path
	// and from Close, on any goroutine; it must be safe for concurrent
	// use and must not block.
	Interrupt()
}
