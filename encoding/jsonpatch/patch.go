package jsonpatch

import (
	"errors"
	"fmt"
	"strconv"

	"git.radon.win/radon/radlib-go/encoding/jsonpointer"
)

// errUnimplemented is returned by the sketch's stubs.
var errUnimplemented = errors.New("jsonpatch: unimplemented")

// Errors returned by the package, grouped as a set. Pointer evaluation
// failures (a missing member, an index past the end, a bad index token,
// a token applied to a scalar, an unsupported Go type) are
// *jsonpointer.EvalError values wrapping jsonpointer's sentinels, so
// errors.Is(err, jsonpointer.ErrNotFound) and friends work on errors from
// this package too.
var (
	// ErrInvalidPatch reports a malformed patch: the patch is not a JSON
	// array; an operation is not an object; "op", "path", "from" or
	// "value" is missing where the operation needs it or has the wrong
	// JSON type; "op" is unknown; "path" or "from" is not a valid JSON
	// Pointer; a move's "from" is a proper prefix of its "path" (a value
	// cannot move into itself); or a remove or move names the whole
	// document as its source, which would leave no document. Members an
	// operation does not define are ignored, as RFC 6902 section 4
	// requires.
	ErrInvalidPatch = errors.New("jsonpatch: invalid patch")

	// ErrTestFailed reports a test operation whose value is not equal,
	// by the rules of Equal, to the value at its path.
	ErrTestFailed = errors.New("jsonpatch: test failed")

	// ErrInvalidJSON reports JSON text input (a document, a patch or a
	// merge patch) that is not one valid JSON value or contains invalid
	// UTF-8. A *json.SyntaxError, when there is one, is wrapped as well.
	ErrInvalidJSON = errors.New("jsonpatch: invalid JSON")

	// ErrDuplicateKey reports an object in JSON text input with a member
	// name more than once, when Options.AllowDuplicateKeys is not set.
	// It wraps ErrInvalidJSON.
	ErrDuplicateKey = fmt.Errorf("%w: duplicate object member", ErrInvalidJSON)

	// ErrTooLarge reports input or a result over one of the limits in
	// Options. The error is a *LimitError naming the limit.
	ErrTooLarge = errors.New("jsonpatch: too large")

	// ErrNotRepresentable reports, from CreateMergePatch, a target
	// document that no merge patch can produce from the source: RFC 7396
	// uses null to mean "remove", so a member whose new value is null
	// cannot be written.
	ErrNotRepresentable = errors.New("jsonpatch: change not representable as a merge patch")
)

// Default limits, used where the corresponding Options field is zero.
// They are safe for untrusted input and generous for real documents.
const (
	// DefaultMaxOperations is the most operations a patch may have.
	DefaultMaxOperations = 10000

	// DefaultMaxDepth is the deepest nesting of arrays and objects in any
	// document, value or result, counting the root container as depth 1.
	// It matches encoding/yaml and encoding/toml.
	DefaultMaxDepth = 1000

	// DefaultMaxNodes is the most nodes in any one document, value or
	// result. Every value counts as one node (an object member counts
	// once, for its value).
	DefaultMaxNodes = 1 << 22

	// DefaultMaxInputSize is the largest JSON text input, in bytes, for
	// each of the document and the patch.
	DefaultMaxInputSize = 32 << 20

	// DefaultMaxWork is the most units of work in one call: one unit per
	// node copied (including the copy that keeps the input unchanged),
	// compared by a test or Equal, or visited by Diff, and per array
	// element shifted by an insertion or removal.
	DefaultMaxWork = 1 << 26
)

// Options configures decoding, applying and creating patches. A nil
// *Options, or the zero Options, means all defaults.
type Options struct {
	// MaxOperations limits the operations in a patch. Zero means
	// DefaultMaxOperations.
	MaxOperations int

	// MaxDepth limits the nesting depth of documents, operation values
	// and results. Zero means DefaultMaxDepth.
	MaxDepth int

	// MaxNodes limits the node count of any one document, operation
	// value or result. Zero means DefaultMaxNodes.
	MaxNodes int

	// MaxInputSize limits each JSON text input, in bytes. Zero means
	// DefaultMaxInputSize.
	MaxInputSize int

	// MaxWork limits the total work of one call; see DefaultMaxWork.
	// Zero means DefaultMaxWork.
	MaxWork int64

	// AllowDuplicateKeys accepts objects with repeated member names in
	// JSON text input; the last value wins. False (the default) rejects
	// them with ErrDuplicateKey.
	AllowDuplicateKeys bool

	// UseNumber makes DecodePatch (and Patch.UnmarshalJSON does not see
	// it: that always uses defaults) decode operation values' numbers as
	// json.Number instead of float64, as encoding/json's
	// Decoder.UseNumber does. False (the default) matches encoding/json's
	// default, so values mix with trees the caller decoded the usual way.
	// The JSON text forms (ApplyJSON, MergePatchJSON, ...) always use
	// json.Number internally whatever this says.
	UseNumber bool
}

// LimitError reports input or a result over a limit. It wraps
// ErrTooLarge.
type LimitError struct {
	// Limit is the name of the Options field, such as "MaxNodes".
	Limit string
	// Max is the limit that applied.
	Max int64
}

// Error returns the error message, such as
// "jsonpatch: too large: over MaxNodes (4194304)".
func (e *LimitError) Error() string {
	return "jsonpatch: too large: over " + e.Limit + " (" + strconv.FormatInt(e.Max, 10) + ")"
}

// Unwrap returns ErrTooLarge.
func (e *LimitError) Unwrap() error { return ErrTooLarge }

// Op is a JSON Patch operation name (RFC 6902 section 4).
type Op string

// The six operations of RFC 6902 section 4.
const (
	OpAdd     Op = "add"     // section 4.1
	OpRemove  Op = "remove"  // section 4.2
	OpReplace Op = "replace" // section 4.3
	OpMove    Op = "move"    // section 4.4
	OpCopy    Op = "copy"    // section 4.5
	OpTest    Op = "test"    // section 4.6
)

// Operation is one JSON Patch operation.
type Operation struct {
	// Op is the operation.
	Op Op

	// Path is the target location ("path").
	Path jsonpointer.Pointer

	// From is the source location of a move or copy ("from"). It is
	// ignored for other operations.
	From jsonpointer.Pointer

	// Value is the value of an add, replace or test ("value"). It is
	// ignored for other operations. nil means JSON null. It should be a
	// tree of the types encoding/json decodes into an any; a value of any
	// other type (an int, a struct) is converted when the operation is
	// applied by encoding it with encoding/json and decoding it with
	// UseNumber, and an error from that conversion fails the operation
	// with ErrInvalidPatch.
	Value any
}

// Patch is a JSON Patch document: operations applied in order.
//
// A Patch is a plain slice and may be built in Go as well as decoded.
// Apply only reads it, so one Patch may be applied by many goroutines at
// once as long as none modifies it.
type Patch []Operation

// OperationError reports the operation of a patch that could not be
// decoded or applied.
type OperationError struct {
	// Index is the operation's position in the patch, from 0.
	Index int
	// Op is the operation's name, or "" if it could not be read.
	Op Op
	// Path is the operation's "path" in its JSON string form, or "" if it
	// could not be read.
	Path string
	// Err is the reason: an error wrapping ErrInvalidPatch,
	// ErrTestFailed or ErrTooLarge, or a *jsonpointer.EvalError.
	Err error
}

// Error returns the error message, such as
// `jsonpatch: operation 2 (test /a): jsonpatch: test failed`.
func (e *OperationError) Error() string {
	return "jsonpatch: operation " + strconv.Itoa(e.Index) + " (" + string(e.Op) + " " + e.Path + "): " + e.Err.Error()
}

// Unwrap returns Err.
func (e *OperationError) Unwrap() error { return e.Err }

// DecodePatch decodes a JSON Patch document. Values are decoded as
// encoding/json does, into float64 numbers unless opt.UseNumber is set.
// opt may be nil.
//
// It returns an error wrapping ErrInvalidJSON (or ErrDuplicateKey) for
// text that is not valid JSON, a *LimitError for input over MaxInputSize,
// MaxOperations, MaxDepth or MaxNodes, an error wrapping ErrInvalidPatch
// if the document is not an array, and an *OperationError wrapping
// ErrInvalidPatch for a malformed operation. A successfully decoded patch
// may still fail when applied (a missing target, a failed test, a move
// into its own descendant). The result does not alias data.
func DecodePatch(data []byte, opt *Options) (Patch, error) {
	return nil, errUnimplemented
}

// MarshalJSON encodes the patch as a JSON array of operation objects with
// members in the order "op", "from", "path", "value", writing "from" only
// for move and copy and "value" only for add, replace and test. Values
// that are not JSON trees are encoded with encoding/json.
func (p Patch) MarshalJSON() ([]byte, error) {
	return nil, errUnimplemented
}

// UnmarshalJSON decodes the patch as DecodePatch does with default
// Options.
func (p *Patch) UnmarshalJSON(data []byte) error {
	return errUnimplemented
}

// Validate checks what can be checked without a document: every Op is
// known, Values convert, no move has From as a proper prefix of Path, no
// remove or move uses the whole document as its source, and the patch is
// within MaxOperations, MaxDepth and MaxNodes. It returns the error Apply
// would return for the first such problem, or nil. opt may be nil.
func (p Patch) Validate(opt *Options) error {
	return errUnimplemented
}

// Apply applies the patch to doc and returns the result. doc is a tree of
// the types encoding/json decodes into an any; Apply does not modify it.
// The result shares no maps or slices with doc or with the patch's
// values. opt may be nil.
//
// The operations behave as RFC 6902 section 4 says: add replaces an
// existing member and inserts into arrays (index "-" appends); remove and
// replace need an existing target; move and copy need an existing source,
// and move to its own location changes nothing; test compares with Equal.
// A path of "" replaces, copies or tests the whole document.
//
// On any error Apply returns a nil result and an *OperationError (or a
// *LimitError for an input document over the limits), and doc is
// unchanged. Errors wrap ErrInvalidPatch, ErrTestFailed, ErrTooLarge,
// or a *jsonpointer.EvalError wrapping jsonpointer.ErrNotFound,
// ErrInvalidIndex, ErrNotContainer or ErrUnsupportedType.
func (p Patch) Apply(doc any, opt *Options) (any, error) {
	return nil, errUnimplemented
}

// ApplyJSON applies the patch to the JSON text doc and returns the result
// as compact JSON. Numbers in doc are written back exactly as they were,
// and object members keep their order (see the package doc). Besides
// Apply's errors, it returns errors wrapping ErrInvalidJSON or
// ErrDuplicateKey for bad input and a *LimitError for input over
// MaxInputSize. opt may be nil. The result does not alias doc.
func (p Patch) ApplyJSON(doc []byte, opt *Options) ([]byte, error) {
	return nil, errUnimplemented
}

// ApplyJSON decodes patch with DecodePatch, numbers kept as json.Number,
// and applies it to doc with Patch.ApplyJSON. opt may be nil.
func ApplyJSON(doc, patch []byte, opt *Options) ([]byte, error) {
	o := Options{}
	if opt != nil {
		o = *opt
	}
	o.UseNumber = true
	p, err := DecodePatch(patch, &o)
	if err != nil {
		return nil, err
	}
	return p.ApplyJSON(doc, opt)
}

// Equal reports whether a and b are equal by the rules of RFC 6902
// section 4.6: same JSON type; strings with the same code points; numbers
// with the same value (see the package doc: json.Number exactly, float64
// by its exact value, mixed forms compared by value); arrays of the same
// length with equal elements in order; objects with the same member names
// and equal values; true, false and null equal only themselves.
//
// It returns an error wrapping jsonpointer.ErrUnsupportedType for a Go
// type that is not part of a JSON tree, an invalid json.Number or a
// non-finite float64, and a *LimitError past MaxDepth or MaxWork. opt may
// be nil.
func Equal(a, b any, opt *Options) (bool, error) {
	return false, errUnimplemented
}
