package js

// RealmOptions configure Agent.NewRealm. The zero value makes a realm with
// an ordinary global object and no Intl. NewRealm calls CreateGlobal and
// InstallIntl once, synchronously, on the calling goroutine, and keeps
// neither function.
type RealmOptions struct {
	// CreateGlobal, if set, makes the global object and the global this
	// value once the realm's intrinsics exist (InitializeHostDefinedRealm
	// steps 7-8). A browser defines its Window class in r, creates the
	// Window instance as global, and returns the WindowProxy (made with
	// Agent.NewWindowProxy and pointed at global) as thisValue. A nil
	// thisValue means global. nil CreateGlobal: an ordinary object whose
	// prototype is %Object.prototype%, and this is that object.
	CreateGlobal func(r *Realm) (global, thisValue *Object, err error)

	// Intl, if set, installs ECMA-402 in the realm. nil: there is no Intl
	// global, and toLocaleString, localeCompare, toLocaleUpperCase and
	// friends use ECMA-262's implementation-defined fallbacks.
	Intl IntlProvider

	// HostDefined is the realm's [[HostDefined]] (HTML: its settings
	// object).
	HostDefined any
}

// IntlProvider plugs ECMA-402 into a realm. It is the hook that keeps
// Intl out of the core: a later package (script/js/intl, on radlib's intl/
// and unicode/ packages) implements it with the public API only.
type IntlProvider interface {
	// InstallIntl defines the Intl object on r's global object and
	// replaces the locale-sensitive methods (String.prototype.localeCompare,
	// Number.prototype.toLocaleString, Date.prototype.toLocale*String,
	// Array.prototype.toLocaleString, ...) through r.Intrinsic. It runs
	// once during NewRealm, after the global bindings exist.
	InstallIntl(r *Realm) error
}

// Realm is a realm: intrinsics, a global object and a global environment.
// It belongs to one agent. The zero Realm is not usable.
//
// Methods that operate on objects take the realm as the current realm when
// they are called from Go with no JavaScript running: errors they throw are
// made from its intrinsics. Inside a native, use Call.Realm.
//
// A realm lives as long as anything references it: its global object,
// its functions and objects whose prototypes are its intrinsics. There is
// no Close. Methods follow the agent rule (package comment, "Concurrency").
// The package comment's "Agents and realms" section is the canonical
// description.
type Realm struct {
	_ [0]func()
}

// Agent returns r's agent.
func (r *Realm) Agent() *Agent { panic("unimplemented") }

// HostDefined returns RealmOptions.HostDefined.
func (r *Realm) HostDefined() any { panic("unimplemented") }

// GlobalObject returns the global object.
func (r *Realm) GlobalObject() *Object { panic("unimplemented") }

// GlobalThis returns the global this value (the WindowProxy in a
// browser).
func (r *Realm) GlobalThis() *Object { panic("unimplemented") }

// Intrinsic returns one of r's intrinsic objects, creating it if needed,
// or nil for an unknown id.
func (r *Realm) Intrinsic(id IntrinsicID) *Object { panic("unimplemented") }

// IntrinsicID names an intrinsic object (ECMA-262 table 6). The list
// grows add-only as hosts and the Intl provider need more.
type IntrinsicID uint16

// Intrinsics reachable from Go. The zero value is invalid.
const (
	_ IntrinsicID = iota
	IntrinsicObject
	IntrinsicObjectPrototype
	IntrinsicFunction
	IntrinsicFunctionPrototype
	IntrinsicArray
	IntrinsicArrayPrototype
	IntrinsicString
	IntrinsicStringPrototype
	IntrinsicNumber
	IntrinsicNumberPrototype
	IntrinsicBigIntPrototype
	IntrinsicDate
	IntrinsicDatePrototype
	IntrinsicError
	IntrinsicErrorPrototype
	IntrinsicPromise
	IntrinsicPromisePrototype
	IntrinsicIteratorPrototype
	IntrinsicAsyncIteratorPrototype
	IntrinsicArrayIteratorPrototype
	IntrinsicMap
	IntrinsicSet
	IntrinsicArrayBuffer
	IntrinsicUint8Array
	IntrinsicJSON
	IntrinsicThrowTypeError
)

// Eval compiles src as a classic script named name and runs it in r, as
// CompileScript followed by EvalScript. A parse error is returned as an
// *Exception holding a SyntaxError from r whose Unwrap gives the
// *parser.SyntaxError with its position (a *parser.LimitError becomes a
// RangeError).
func (r *Realm) Eval(src, name string) (Value, error) { panic("unimplemented") }

// EvalScript runs s in r (ScriptEvaluation). hostDefined becomes the
// Script Record's [[HostDefined]], which dynamic import() and
// ActiveScriptOrModule report. It returns the completion value, or an
// *Exception (including the SyntaxErrors of GlobalDeclarationInstantiation,
// such as a let that clashes with an earlier script), or a termination
// error.
func (r *Realm) EvalScript(s *Script, hostDefined any) (Value, error) { panic("unimplemented") }

// ThrowError returns an *Exception holding a new error of the given kind
// from r with message msg. A native returns it to throw.
func (r *Realm) ThrowError(kind ErrorKind, msg string) *Exception { panic("unimplemented") }

// NewError returns a new error object of the given kind from r, not
// thrown. AggregateError gets an empty errors array.
func (r *Realm) NewError(kind ErrorKind, msg string) *Object { panic("unimplemented") }

// ParseJSON is JSON.parse without a reviver, for hosts (Response.json(),
// JSON modules). Errors are SyntaxError exceptions from r.
func (r *Realm) ParseJSON(text string) (Value, error) { panic("unimplemented") }

// --- Abstract operations. Each may run JavaScript (valueOf, toString,
// getters, Proxy traps) unless it says otherwise.

// ToPrimitive is the spec's ToPrimitive.
func (r *Realm) ToPrimitive(v Value, hint PreferredType) (Value, error) { panic("unimplemented") }

// PreferredType is the hint of ToPrimitive.
type PreferredType uint8

// Hints. The zero value is no hint ("default").
const (
	HintDefault PreferredType = iota
	HintString
	HintNumber
)

// ToNumber is the spec's ToNumber. A BigInt or Symbol throws TypeError.
func (r *Realm) ToNumber(v Value) (float64, error) { panic("unimplemented") }

// ToNumeric is the spec's ToNumeric: a Number or a BigInt value.
func (r *Realm) ToNumeric(v Value) (Value, error) { panic("unimplemented") }

// ToBigInt is the spec's ToBigInt.
func (r *Realm) ToBigInt(v Value) (Value, error) { panic("unimplemented") }

// ToString is the spec's ToString, returned as WTF-8. A Symbol throws
// TypeError.
func (r *Realm) ToString(v Value) (string, error) { panic("unimplemented") }

// ToStringValue is ToString returning a String value, which keeps UTF-16
// and ropes without converting to Go.
func (r *Realm) ToStringValue(v Value) (Value, error) { panic("unimplemented") }

// ToObject is the spec's ToObject. undefined and null throw TypeError.
func (r *Realm) ToObject(v Value) (*Object, error) { panic("unimplemented") }

// ToPropertyKey is the spec's ToPropertyKey.
func (r *Realm) ToPropertyKey(v Value) (PropertyKey, error) { panic("unimplemented") }

// LooselyEquals is the == operator. document.all == null is true.
func (r *Realm) LooselyEquals(a, b Value) (bool, error) { panic("unimplemented") }

// InstanceOf is the instanceof operator.
func (r *Realm) InstanceOf(v, target Value) (bool, error) { panic("unimplemented") }
