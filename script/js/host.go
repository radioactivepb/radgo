package js

import "time"

// HostHooks are the host-defined operations of ECMA-262 (and HTML's
// versions of them). Every field is optional; a nil field has the
// documented default, chosen to fail closed: with the zero HostHooks no
// module can be imported and nothing leaves the agent.
//
// All hooks are called on the agent goroutine, during an entry, and may
// call back into the agent. A hook that returns an error may return an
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

	// RunJob wraps each promise job taken from the queue, with the realm
	// that HostEnqueuePromiseJob was given (nil for none). HTML checks
	// that scripting is enabled and does "prepare to run script" and
	// "clean up after running script" around run; it may skip run (a
	// document that is not fully active) by returning nil without calling
	// it. nil: run directly.
	RunJob func(realm *Realm, run func() error) error

	// EnqueueCleanupJob is HostEnqueueFinalizationRegistryCleanupJob:
	// HTML queues a global task that calls run. nil: the cleanup becomes
	// an ordinary job on the agent's queue.
	EnqueueCleanupJob func(realm *Realm, run func() error)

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
// HostPromiseRejectionTracker.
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
// HostEnsureCanCompileStrings.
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

// JobCallback is the spec's JobCallback Record.
type JobCallback struct {
	Callback    *Object
	HostDefined any
}
