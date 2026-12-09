package js

import "errors"

// Exception is a JavaScript throw that crossed into Go: from a script,
// from [Realm.Call], or from a native function that returns one.
//
// A native function throws by returning an *Exception; [Throw] and
// [Realm.ThrowError] make one. Script can catch it.
//
// When an exception reaches Go at an outermost entry, its message and
// stack are captured as Go strings. From then on Error and Stack are safe
// from any goroutine and never change, so an *Exception can be logged
// anywhere and kept after the agent is gone. Value is agent-owned like
// any Value. The zero Exception (&Exception{}) throws undefined.
type Exception struct {
	// Value is the thrown value. It may be any value, not only an Error
	// object.
	Value Value

	stack []StackFrame
	cause error
}

// Throw returns an error that throws v when a native function returns it.
// Use it for host values such as a DOMException wrapper.
func Throw(v Value) *Exception { return &Exception{Value: v} }

// Error describes the exception without running JavaScript, as
// "TypeError: message": for an Error object it uses its [[ErrorData]]
// kind and its own "message" data property if that is a string, and
// otherwise [Value.String]. See Exception for when it is captured.
func (e *Exception) Error() string { panic("unimplemented") }

// Unwrap returns the parse error (a *parser.SyntaxError or
// *parser.LimitError) when the exception is a SyntaxError or RangeError
// made from one by [Realm.Eval], eval or Function, and nil otherwise.
func (e *Exception) Unwrap() error { return e.cause }

// Stack returns the frames captured when the value was thrown, innermost
// first. It is empty for a throw from Go before any JS frame ran. It does
// not read the "stack" property.
func (e *Exception) Stack() []StackFrame { return e.stack }

// StackFrame is one frame of a captured stack.
type StackFrame struct {
	Function string // function name, "" if anonymous
	Script   string // CompileOptions.Name of the script or module
	Line     int    // 1-based; 0 for native frames
	Column   int    // 1-based, in UTF-16 code units
	Native   bool
}

// ErrorKind selects a native error constructor.
type ErrorKind uint8

// Native error kinds. The zero value is ErrorKindError (plain Error).
const (
	ErrorKindError ErrorKind = iota
	ErrorKindEval
	ErrorKindRange
	ErrorKindReference
	ErrorKindSyntax
	ErrorKindType
	ErrorKindURI
	ErrorKindAggregate
)

// Termination and misuse errors. They are returned by errors.Is-comparable
// values and are never visible to script: no catch or finally block runs
// for them (like V8's TerminateExecution).
var (
	// ErrInterrupted: Agent.Interrupt was called. Sticky until
	// Agent.ClearInterrupt.
	ErrInterrupted = errors.New("js: interrupted")
	// ErrStepLimit: the entry used up Limits.Steps.
	ErrStepLimit = errors.New("js: step limit exceeded")
	// ErrOutOfMemory: the agent went past Limits.HeapBytes. The agent is
	// dead: every later entry returns ErrOutOfMemory.
	ErrOutOfMemory = errors.New("js: agent memory limit exceeded")

	// ErrWrongAgent: a value, object, class or module of one agent was
	// passed to another agent.
	ErrWrongAgent = errors.New("js: value belongs to another agent")
	// ErrAgentBusy: an entry from Go was detected while the agent was
	// already running on behalf of another caller (best effort; see
	// DESIGN.md "Concurrency").
	ErrAgentBusy = errors.New("js: agent in use")
	// ErrInvalidKey: the zero PropertyKey.
	ErrInvalidKey = errors.New("js: invalid property key")
	// ErrNilObject: a nil *Object where an object is required.
	ErrNilObject = errors.New("js: nil object")
	// ErrBigIntTooLarge: a Go integer bigger than MaxBigIntBits.
	ErrBigIntTooLarge = errors.New("js: BigInt too large")
	// ErrNotReady: a module operation in the wrong state (Link before
	// loading finished, Evaluate before Link).
	ErrNotReady = errors.New("js: module not in the required state")
	// ErrJobDone: Job.Run called a second time.
	ErrJobDone = errors.New("js: job already run")
)

// IsTermination reports whether err is or wraps ErrInterrupted,
// ErrStepLimit, ErrOutOfMemory, *HostError or *InternalError: an error a
// native function must return unchanged rather than handle.
func IsTermination(err error) bool { panic("unimplemented") }

// HostError is returned from the outermost entry when a native function
// returned an error that is neither an *Exception nor a termination error.
// The engine does not turn such errors into JS exceptions, so host error
// text never reaches script; the entry is terminated instead (uncatchable)
// and the agent stays usable.
type HostError struct {
	Err      error
	Function string // name of the native that returned it
}

// Error names the native and includes the wrapped error; it is for the
// host's logs only.
func (e *HostError) Error() string { return "js: native " + e.Function + ": " + e.Err.Error() }

// Unwrap returns Err.
func (e *HostError) Unwrap() error { return e.Err }

// InternalError reports a Go panic inside the engine or inside a native
// function: an engine or binding bug. The panic is recovered at the
// outermost entry and the agent is dead: every later entry returns the
// same *InternalError. (AgentOptions.Debug re-panics instead.)
type InternalError struct {
	Panic any
	Stack []byte
}

// Error says the agent was terminated; the panic value and stack are in
// the fields.
func (e *InternalError) Error() string { return "js: internal error (agent terminated)" }
