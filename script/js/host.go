package js

import "time"

// HostHooks are the host-defined operations of ECMA-262 (and HTML's
// versions of them). Every field is optional; a nil field has the
// documented default, chosen to fail closed: with the zero HostHooks no
// module can be imported and nothing leaves the agent.
//
// The agent keeps the hooks for its whole life; they are read once at
// NewAgent, so changing the struct afterwards has no effect. All hooks are
// called on the agent goroutine, during an entry, and may call back into
// the agent. A hook that returns an error may return an
// *Exception (thrown into script) or a termination error; any other error
// terminates the entry as a *HostError, as for natives.
type HostHooks struct {
	// LoadImportedModule is HostLoadImportedModule. The host resolves
	// req and calls req.Finish exactly once, now or later from the agent
	// goroutine (typically from a task after a fetch). The engine asks at
	// most once per (referrer, specifier, attributes) and caches the
	// answer, as the spec requires. nil: every import fails with a
	// TypeError.
	LoadImportedModule func(req *ModuleRequest)

	// SupportedImportAttributes is HostGetSupportedImportAttributes. nil
	// means ["type"].
	SupportedImportAttributes []string

	// PromiseRejectionTracker is HostPromiseRejectionTracker (HTML's
	// unhandledrejection bookkeeping). nil: no tracking.
	PromiseRejectionTracker func(p *Object, op RejectionOperation)

	// GetImportMetaProperties and FinalizeImportMeta are the two
	// import.meta hooks. nil: import.meta is an empty null-prototype
	// object.
	GetImportMetaProperties func(m *Module) ([]ImportMetaProperty, error)
	FinalizeImportMeta      func(meta *Object, m *Module) error

	// EnsureCanCompileStrings is HostEnsureCanCompileStrings: eval,
	// Function, and the other dynamic-function constructors call it
	// before parsing. Return an *Exception (CSP: an EvalError) to refuse.
	// nil: allowed.
	EnsureCanCompileStrings func(req CompileStringsRequest) error

	// MakeJobCallback is HostMakeJobCallback. HTML records the incumbent
	// settings object and the active script here; the result is kept in
	// JobCallback.HostDefined. nil: HostDefined is nil.
	MakeJobCallback func(callback *Object) (hostDefined any)

	// CallJobCallback is HostCallJobCallback. It must call call exactly
	// once, between HTML's "prepare to run a callback" and "clean up after
	// running a callback" for jc.HostDefined, and return its result. nil:
	// call directly.
	CallJobCallback func(jc JobCallback, call func() (Value, error)) (Value, error)

	// EnqueuePromiseJob is HostEnqueuePromiseJob. When set, the host
	// owns the microtask queue: every promise job is handed to it, the
	// agent's own queue stays empty, and the host later calls job.Run on
	// the agent goroutine. With web/eventloop the glue is
	//
	//	EnqueuePromiseJob: func(j *js.Job) {
	//		loop.QueueMicrotask(func() { runJob(j) }) // prepare to run script, j.Run(), clean up
	//	}
	//
	// so promise jobs, queueMicrotask and MutationObserver share one FIFO,
	// and the loop's checkpoint calls Agent.ClearKeptObjects. HTML's
	// checks (scripting enabled, document fully active) go in runJob,
	// which may drop a job by never running it. nil: jobs go on the
	// agent's own FIFO queue, drained by Agent.RunJobs (simple embedders,
	// the test262 runner).
	EnqueuePromiseJob func(job *Job)

	// EnqueueCleanupJob is HostEnqueueFinalizationRegistryCleanupJob,
	// called from Agent.Poll. HTML (web/eventloop) posts a task on the JS
	// engine task source that calls job.Run. nil: the job goes on the
	// agent's own queue.
	EnqueueCleanupJob func(job *Job)

	// EnqueueTimeoutJob is HostEnqueueTimeoutJob (Atomics.waitAsync
	// timeouts): run job no earlier than delay from now. web/eventloop:
	// Loop.PostAfter. nil: the agent keeps the job and Poll queues it
	// once it is due; Agent.NextTimeout tells the host when to Poll.
	EnqueueTimeoutJob func(job *Job, delay time.Duration)

	// HasSourceTextAvailable is HostHasSourceTextAvailable for
	// Function.prototype.toString. nil: source is available.
	HasSourceTextAvailable func(fn *Object) bool

	// Now returns the time for Date.now and new Date(). Browsers coarsen
	// it. nil: time.Now.
	Now func() time.Time

	// Location is the local time zone of Date. nil: time.Local.
	Location *time.Location

	// Random returns 64 random bits for Math.random. nil: a per-agent
	// ChaCha8 generator seeded from crypto/rand.
	Random func() uint64
}

// RejectionOperation is the operation argument of
// HostPromiseRejectionTracker. The zero value is never passed.
type RejectionOperation uint8

// Rejection operations.
const (
	RejectionReject RejectionOperation = iota + 1 // rejected with no handler
	RejectionHandle                               // handler added later
)

// ImportMetaProperty is one property HostGetImportMetaProperties adds.
type ImportMetaProperty struct {
	Key   PropertyKey
	Value Value
}

// CompileStringsRequest describes a dynamic compile for
// HostEnsureCanCompileStrings. It is valid only during the hook call; Args
// alias the caller's frame.
type CompileStringsRequest struct {
	CalleeRealm *Realm
	// Kind is "eval", "Function", "GeneratorFunction",
	// "AsyncFunction" or "AsyncGeneratorFunction".
	Kind string
	// Direct is true for a direct eval.
	Direct bool
	// Parameters and Body are the strings Function was given, or Body
	// alone for eval. CodeString is the full source text to be parsed.
	Parameters []string
	Body       string
	CodeString string
	// Args are the original argument values, before ToString, for
	// Trusted Types.
	Args []Value
}

// JobCallback is the spec's JobCallback Record, made by the engine with
// HostHooks.MakeJobCallback and passed back to CallJobCallback. Callback
// is never nil there. It belongs to its agent.
type JobCallback struct {
	Callback    *Object
	HostDefined any
}
