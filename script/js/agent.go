package js

import "time"

// Limits bound what one agent may consume. A zero field means the
// documented default, never "unlimited", so Limits{} is safe for hostile
// code.
type Limits struct {
	// Steps is the work budget of each outermost entry: each call from Go
	// that is not nested inside a native function (Realm.Eval,
	// Realm.Call, Module.Evaluate, ...) and each job run by RunJobs starts
	// with this many steps. A step is charged at every function entry and
	// backward jump, and natives charge in proportion to their work
	// (Call.Charge). Running out terminates the entry with ErrStepLimit.
	// 0 means DefaultSteps; NoLimit disables the budget (use Interrupt
	// for a wall-clock bound); other negative values are invalid.
	Steps int64

	// HeapBytes bounds the agent's memory: large buffers exactly, the rest
	// estimated (DESIGN.md "Memory"). Going past it kills the agent with
	// ErrOutOfMemory. A single allocation the spec lets fail (an
	// ArrayBuffer, a string longer than MaxStringLength) that would go
	// past it throws a catchable RangeError instead and allocates
	// nothing. 0 means DefaultHeapBytes; negative values are invalid.
	HeapBytes int64

	// CallDepth bounds the frame stack: JavaScript frames plus native
	// re-entries (a native calling back into JS), on one counter. Past it
	// script gets a catchable RangeError. 0 means DefaultCallDepth; values
	// above MaxCallDepth or negative are invalid.
	CallDepth int
}

// Limit defaults and bounds.
const (
	DefaultSteps     = 1 << 32
	DefaultHeapBytes = 1 << 30
	DefaultCallDepth = 10_000
	// MaxCallDepth keeps the Go stack used by native re-entry far below
	// Go's default 1 GB maximum (DESIGN.md "Call stack").
	MaxCallDepth = 100_000
	// NoLimit disables Limits.Steps.
	NoLimit = -1
)

// AgentOptions configure NewAgent. The zero value is a valid agent with
// default limits and the default (fail-closed) host hooks.
type AgentOptions struct {
	Limits Limits
	Host   HostHooks

	// Wake, if set, is called from an arbitrary goroutine when work for
	// the agent arrives from outside it: a FinalizationRegistry cell or a
	// WeakMap was collected. The host should then call Poll on the agent's
	// goroutine. Wake must not block and must not call into the agent.
	Wake func()

	// Debug re-panics Go panics from the engine or from natives instead of
	// turning them into *InternalError. For tests.
	Debug bool
}

// Agent is one ECMAScript agent: one thread of JavaScript execution with
// its realms, job queue, limits and symbol registry. The package comment's
// "Agents and realms" section is the canonical description.
//
// Create agents with NewAgent; the zero Agent is not usable. An agent is
// used on one goroutine at a time; only Interrupt and Interrupted may be
// called from others. There is no Close: an agent and everything it owns
// is garbage-collected once unreachable. To stop one that is running, call
// Interrupt; a dead agent (Err non-nil) still answers every call with its
// error.
type Agent struct {
	_ [0]func() // not comparable, not copyable by value in practice
}

// NewAgent returns a new agent. It returns an error only for invalid
// Limits.
func NewAgent(opts AgentOptions) (*Agent, error) { panic("unimplemented") }

// NewRealm creates a realm in a (InitializeHostDefinedRealm): fresh
// intrinsics, a global object, and the global bindings of ECMA-262 2026.
// Intrinsics are made lazily on first use, so a realm is cheap (target:
// under 100 µs and 100 KiB; DESIGN.md "Realm cost").
func (a *Agent) NewRealm(opts RealmOptions) (*Realm, error) { panic("unimplemented") }

// Interrupt asks the agent to stop running JavaScript as soon as
// possible. It may be called from any goroutine at any time. The running
// entry, if any, unwinds without running catch or finally blocks and
// returns ErrInterrupted. The flag is sticky: every later entry fails at
// once with ErrInterrupted until ClearInterrupt, so a watchdog never
// loses a race with the start of the next entry.
//
// Interrupt is checked wherever steps are charged, including inside long
// natives (sort, join, JSON, RegExp), so its latency is bounded by the
// largest single charge (DESIGN.md "Limits").
func (a *Agent) Interrupt() { panic("unimplemented") }

// Interrupted reports whether the interrupt flag is set. Any goroutine.
func (a *Agent) Interrupted() bool { panic("unimplemented") }

// ClearInterrupt clears the interrupt flag. Agent goroutine only; it
// returns ErrAgentBusy if JavaScript is running.
func (a *Agent) ClearInterrupt() error { panic("unimplemented") }

// InterruptAfter calls Interrupt after d unless the returned stop
// function is called first. stop reports whether it prevented the
// interrupt. A convenience over time.AfterFunc for wall-clock limits.
func (a *Agent) InterruptAfter(d time.Duration) (stop func() bool) { panic("unimplemented") }

// Err returns the error that killed the agent (ErrOutOfMemory or an
// *InternalError), or nil while it is usable.
func (a *Agent) Err() error { panic("unimplemented") }

// RunJobs drains the agent's own FIFO job queue, including jobs queued
// while it runs. The queue is used only for the hooks left nil:
// HostHooks.EnqueuePromiseJob, EnqueueCleanupJob, EnqueueTimeoutJob. An
// embedder that sets all three never needs RunJobs. It calls Poll first.
//
// Each job is an outermost entry with its own step budget. RunJobs returns
// the first termination error and leaves the remaining jobs queued; it
// returns nil when the queue is empty. Script exceptions do not stop it:
// promise jobs turn them into rejections. It returns ErrAgentBusy if
// JavaScript is running (jobs run only on an empty stack). Agent goroutine
// only.
func (a *Agent) RunJobs() error { panic("unimplemented") }

// PendingJobs returns the number of jobs on the agent's own queue (0 when
// the host owns the queue). Agent goroutine only.
func (a *Agent) PendingJobs() int { panic("unimplemented") }

// ClearKeptObjects empties the WeakRef kept-alive list
// (ClearKeptObjects), letting WeakRef targets that were only kept for the
// current synchronous run be collected. The host calls it at the end of
// each microtask checkpoint; web/eventloop does so through its
// ScriptHost.ClearKeptObjects. Agent goroutine only.
func (a *Agent) ClearKeptObjects() { panic("unimplemented") }

// Poll moves work that arrived from other goroutines into the agent. It
// queues FinalizationRegistry cleanup jobs (through
// HostHooks.EnqueueCleanupJob, or the own queue), queues timeout jobs that
// are due when EnqueueTimeoutJob is nil, and drops entries of collected
// WeakMaps from keys that are still alive. Call it after
// AgentOptions.Wake fires and at Agent.NextTimeout. It runs no
// JavaScript. Agent goroutine only.
func (a *Agent) Poll() { panic("unimplemented") }

// NextTimeout returns when the earliest timeout job the agent holds
// becomes due, and false if it holds none (always false when
// HostHooks.EnqueueTimeoutJob is set). Agent goroutine only.
func (a *Agent) NextTimeout() (time.Time, bool) { panic("unimplemented") }

// NewSymbol returns a new symbol with the given description.
func (a *Agent) NewSymbol(description string) *Symbol { panic("unimplemented") }

// WellKnownSymbol returns the agent's well-known symbol w, or nil for an
// invalid w.
func (a *Agent) WellKnownSymbol(w WellKnown) *Symbol { panic("unimplemented") }

// CurrentRealm returns the realm of the running execution context, or
// nil when no JavaScript is running.
func (a *Agent) CurrentRealm() *Realm { panic("unimplemented") }

// ActiveScriptOrModule returns the HostDefined value of the active
// script or module (GetActiveScriptOrModule) and true, or nil and false
// if there is none.
func (a *Agent) ActiveScriptOrModule() (hostDefined any, ok bool) { panic("unimplemented") }

// TopmostScriptContext returns the topmost execution context that has a
// script or module, for HTML's incumbent settings object algorithm, or
// the zero ScriptContext.
func (a *Agent) TopmostScriptContext() ScriptContext { panic("unimplemented") }

// ScriptContext is a handle to an execution context on the agent's frame
// stack. It is valid only while that context is on the stack; the zero
// value means none.
type ScriptContext struct {
	f *frame
}

type frame struct{}

// IsZero reports whether s names no context.
func (s ScriptContext) IsZero() bool { return s.f == nil }

// Realm returns the context's realm.
func (s ScriptContext) Realm() *Realm { panic("unimplemented") }

// SkipIncumbent returns HTML's skip-when-determining-incumbent counter of
// the context.
func (s ScriptContext) SkipIncumbent() int { panic("unimplemented") }

// AddSkipIncumbent adds delta to the counter ("prepare to run a
// callback" adds 1, "clean up after running a callback" adds -1).
func (s ScriptContext) AddSkipIncumbent(delta int) { panic("unimplemented") }

// Usage is a snapshot of an agent's resource use.
type Usage struct {
	// HeapBytes is the current estimate compared with Limits.HeapBytes.
	HeapBytes int64
	// TrackedBytes is the exactly accounted part (large buffers).
	TrackedBytes int64
	// Steps is the number of steps used by the current entry (0 when
	// idle).
	Steps int64
	// Realms is the number of realms not yet collected.
	Realms int
}

// Usage returns current resource use. Agent goroutine only.
func (a *Agent) Usage() Usage { panic("unimplemented") }

// NewWindowProxy returns a WindowProxy exotic object (HTML 7.2.3)
// with no Window yet. Until SetWindowProxyTarget is called, every
// internal method on it throws TypeError. A WindowProxy belongs to the
// agent, not to a realm: navigation points it at the new realm's Window.
func (a *Agent) NewWindowProxy() *Object { panic("unimplemented") }

// SetWindowProxyTarget sets wp's [[Window]] to window, a platform object
// of a [Global] class (the global object that RealmOptions.CreateGlobal
// returns; it may be called from inside CreateGlobal). It returns
// ErrWrongAgent, or an error if wp is not a WindowProxy or window is not
// an instance of a [Global] class.
func (a *Agent) SetWindowProxyTarget(wp, window *Object) error { panic("unimplemented") }
