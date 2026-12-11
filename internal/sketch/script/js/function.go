package js

// NativeFunc is a function written in Go. It runs on the agent goroutine.
//
// It returns the result, or an error to throw:
//   - an *Exception throws its value (Throw, Realm.ThrowError);
//   - a termination error (IsTermination) received from a call back into
//     JavaScript must be returned unchanged. Termination is sticky until
//     the outermost entry returns, so a native that drops it cannot keep
//     running script: its next call fails again;
//   - any other error terminates the entry as a *HostError (it is not
//     shown to script, so host error text never leaks).
//
// A NativeFunc must not panic; a panic is an engine or binding bug and
// kills the agent (*InternalError). It must not keep c after it returns.
type NativeFunc func(c *Call) (Value, error)

// FunctionSpec describes a built-in function object (CreateBuiltinFunction).
// NewFunction copies it and keeps only the funcs. The zero FunctionSpec is
// rejected (Call is required).
type FunctionSpec struct {
	// Name is the "name" property (SetFunctionName). For symbol-named
	// methods, set Symbol instead; the name becomes "[description]".
	Name   string
	Symbol WellKnown
	// Prefix is "get", "set" or "" (SetFunctionName's prefix).
	Prefix string
	// Length is the "length" property.
	Length int
	// Call runs for [[Call]]. Required: NewFunction fails without it.
	Call NativeFunc
	// Construct, if set, makes the function a constructor and runs for
	// [[Construct]]; Call.NewTarget is non-nil there. It must return an
	// object. nil: not a constructor.
	Construct NativeFunc
	// Proto is [[Prototype]]; nil means %Function.prototype% of the realm.
	Proto *Object
}

// NewFunction returns a built-in function of r whose [[Realm]] is r. It
// fails if spec.Call is nil, if both Name and Symbol are set, or if Proto
// belongs to another agent.
func (r *Realm) NewFunction(spec FunctionSpec) (*Object, error) { panic("unimplemented") }

// Call is the context of one native function invocation. It is valid only
// until the native returns; the engine reuses it.
type Call struct {
	_ [0]func()
}

// Realm returns the function's [[Realm]], which is the current realm
// while it runs.
func (c *Call) Realm() *Realm { panic("unimplemented") }

// Agent returns the agent.
func (c *Call) Agent() *Agent { panic("unimplemented") }

// Callee returns the function object being called.
func (c *Call) Callee() *Object { panic("unimplemented") }

// This returns the this value, unconverted (sloppy-mode boxing does not
// apply to built-ins).
func (c *Call) This() Value { panic("unimplemented") }

// NewTarget returns new.target for [[Construct]], or nil for [[Call]].
func (c *Call) NewTarget() *Object { panic("unimplemented") }

// NumArgs returns the number of arguments passed.
func (c *Call) NumArgs() int { panic("unimplemented") }

// Arg returns argument i, or undefined if fewer were passed.
func (c *Call) Arg(i int) Value { panic("unimplemented") }

// Args returns the arguments. The slice aliases the frame stack: it is
// valid only until the native calls back into JavaScript or returns. Copy
// it to keep it.
func (c *Call) Args() []Value { panic("unimplemented") }

// Charge charges n steps of work to the running entry and checks the
// interrupt flag. A native whose work grows with its input calls it at
// least once per 4,096 units of work, so Interrupt latency stays bounded.
// It returns a termination error to be returned unchanged, or nil.
func (c *Call) Charge(n int64) error { panic("unimplemented") }

// Alloc charges n bytes of memory the native is about to allocate for
// script-visible data that the engine does not allocate itself. It returns
// ErrOutOfMemory (now terminal) if that passes Limits.HeapBytes.
func (c *Call) Alloc(n int64) error { panic("unimplemented") }
