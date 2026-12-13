package jsonpatch

import (
	"errors"
	"fmt"
	"strconv"

	"git.radon.win/radon/radlib-go/v2/internal/sketch/encoding/jsonpointer"
)

// errUnimplemented is returned by the sketch's stubs. It wraps
// errors.ErrUnsupported.
var errUnimplemented = fmt.Errorf("jsonpatch: not implemented: %w", errors.ErrUnsupported)

// Errors returned by the package, grouped as a set. Test with errors.Is,
// not ==: they usually arrive wrapped in an *OperationError, a
// *SyntaxError or a *LimitError. They are fixed values: do not reassign
// them.
//
// Pointer evaluation failures (a missing member, an index past the end,
// a malformed index, a token applied to a scalar, an unsupported Go
// type on a path) are *jsonpointer.EvalError values wrapping
// jsonpointer.ErrNotFound, ErrInvalidIndex, ErrNotContainer or
// ErrUnsupportedType, so errors.Is(err, jsonpointer.ErrNotFound) works on
// errors from this package. A Go value of an unsupported type that is
// not on a path (an operation's Value, a document scalar) is reported
// with jsonpointer.ErrUnsupportedType too.
var (
	// ErrInvalidPatch reports a malformed patch or operation: the patch
	// is not a JSON array; an operation is not an object; it does not
	// have exactly one "op" and exactly one "path" member (RFC 6902
	// section 4, enforced even with Options.AllowDuplicateKeys); "op" is
	// not one of the six operation names (including the empty Op of a
	// zero Operation); a member the operation defines ("path", and
	// "from" for move and copy, "value" for add, replace and test) is
	// missing or "path"/"from" is not a string holding a valid JSON
	// Pointer; a move's From is a proper prefix of its Path (a value
	// cannot move into itself); a remove's Path or a move's From is the
	// whole document, which would leave no document; or, in DecodePatch
	// without Options.UseNumber, a number in a value overflows float64.
	// Members an operation does not define are ignored whatever they
	// hold (RFC 6902 section 4): {"op":"add","from":5,"path":"/a",
	// "value":1} is valid.
	ErrInvalidPatch = errors.New("jsonpatch: invalid patch")

	// ErrTestFailed reports a test operation whose value is not equal,
	// by the rules of Equal, to the value at its path.
	ErrTestFailed = errors.New("jsonpatch: test failed")

	// ErrDuplicateKey reports an object in JSON text input with a member
	// name more than once, names compared after unescaping ("a" and
	// "\u0061" are the same), when Options.AllowDuplicateKeys is false.
	// It is returned as the Err of a *SyntaxError positioned at the
	// second occurrence. It is the same value as encoding/jsonc's and
	// encoding/jsonpointer's ErrDuplicateKey (all three come from one
	// shared scanner), so one errors.Is test matches any of them; its
	// message therefore has the neutral prefix "json:". (In this sketch
	// it is still a separate value; see DESIGN.md.)
	ErrDuplicateKey = errors.New("json: duplicate object member")

	// ErrTooLarge reports input or a result over a limit in Options. It
	// is returned wrapped in a *LimitError naming the limit.
	ErrTooLarge = errors.New("jsonpatch: too large")

	// ErrNotRepresentable reports, from CreateMergePatch, a target
	// document that no merge patch can produce from the source. RFC 7396
	// uses null to mean "remove", so a null member of dst can only be
	// kept, never written.
	ErrNotRepresentable = errors.New("jsonpatch: change not representable as a merge patch")
)

// Default limits, used where the corresponding Options field is zero or
// negative. They are safe for untrusted input and generous for real
// documents, and consistent with each other: an input of DefaultMaxSize
// bytes cannot hold more than about DefaultMaxNodes values.
const (
	// DefaultMaxOperations is the most operations a patch may have.
	DefaultMaxOperations = 10000

	// DefaultMaxDepth is the deepest nesting of arrays and objects in any
	// document, value or result, in levels: a scalar at the top has
	// depth 0 and [[]] has depth 2. It matches encoding/jsonpointer,
	// encoding/jsonc, encoding/yaml and encoding/toml.
	DefaultMaxDepth = 1000

	// DefaultMaxNodes is the most values in any one document, operation
	// value or result: 4 Mi. Every value counts once, containers
	// included; member names do not count separately.
	DefaultMaxNodes = 1 << 22

	// DefaultMaxSize is the largest JSON text input, in bytes, for each
	// of the document and the patch: 8 MiB ("[0,0,...]" of that size is
	// 4 Mi values, which DefaultMaxNodes allows).
	DefaultMaxSize = 8 << 20

	// DefaultMaxWork is the most work units in one call: 64 Mi. A unit
	// is one value copied (including the copy of the input made at the
	// start), one value compared by a test or Equal, one value visited
	// by Diff or CreateMergePatch, or one array element shifted by an
	// insertion or removal.
	DefaultMaxWork = 1 << 26
)

// Options configures decoding, applying and creating patches. A nil
// *Options, the zero Options, and any zero or negative field mean the
// defaults; there is no value that removes a limit (set a large one).
// Functions copy what they need, so Options may be shared and changed
// after a call returns.
type Options struct {
	// MaxOperations limits the operations in a patch (decoded,
	// validated, applied or produced by Diff). Zero or negative means
	// DefaultMaxOperations.
	MaxOperations int

	// MaxDepth limits the nesting of documents, operation values and
	// results, in levels. Zero or negative means DefaultMaxDepth.
	MaxDepth int

	// MaxNodes limits the values in any one document, operation value or
	// result. It is checked as a running count while a result grows, so
	// repeated copies of a document into itself stop at the limit. Zero
	// or negative means DefaultMaxNodes.
	MaxNodes int

	// MaxSize limits each JSON text input, in bytes. Zero or negative
	// means DefaultMaxSize.
	MaxSize int64

	// MaxWork limits the work of one call, in the units described at
	// DefaultMaxWork. Zero or negative means DefaultMaxWork.
	MaxWork int64

	// AllowDuplicateKeys accepts objects with repeated member names in
	// JSON text input: the last value wins (as in encoding/json) and the
	// member keeps the position of its first occurrence. It never allows
	// a second "op" or "path" in an operation. False (the default)
	// rejects repeats with ErrDuplicateKey.
	AllowDuplicateKeys bool

	// UseNumber makes DecodePatch decode the numbers in operation values
	// as json.Number, keeping their text exactly, instead of float64, as
	// encoding/json's Decoder.UseNumber does. False (the default)
	// matches encoding/json's default, so values mix with documents the
	// caller decoded the usual way. The JSON text functions (ApplyJSON,
	// MergePatchJSON, CreateMergePatchJSON, DiffJSON) always keep number
	// text, whatever this says.
	UseNumber bool
}

// LimitError reports input or a result over a limit. It wraps
// ErrTooLarge. It is a plain value.
type LimitError struct {
	// Limit is the name of the Options field that applied:
	// "MaxOperations" (Max in operations), "MaxDepth" (nesting levels),
	// "MaxNodes" (values), "MaxSize" (bytes) or "MaxWork" (work units).
	Limit string
	// Max is the limit that applied, in the unit named above (the
	// default when the field was zero or negative).
	Max int64
}

// Error returns "jsonpatch: too large: over <Limit> (<Max> <unit>)", for
// example "jsonpatch: too large: over MaxNodes (4194304 values)".
func (e *LimitError) Error() string {
	return "jsonpatch: too large: over " + e.Limit + " (" + strconv.FormatInt(e.Max, 10) + " " +
		limitUnit(e.Limit) + ")"
}

// limitUnit returns the unit of the named limit, as documented at
// LimitError.Limit.
func limitUnit(limit string) string {
	switch limit {
	case "MaxOperations":
		return "operations"
	case "MaxDepth":
		return "levels"
	case "MaxNodes":
		return "values"
	case "MaxSize":
		return "bytes"
	case "MaxWork":
		return "work units"
	}
	return "units"
}

// Unwrap returns ErrTooLarge.
func (e *LimitError) Unwrap() error { return ErrTooLarge }

// SyntaxError reports JSON text input (a document, a patch or a merge
// patch) that cannot be read: not exactly one valid RFC 8259 value,
// invalid UTF-8, a duplicate member name, or a limit hit while reading.
// It has the same shape as the SyntaxError of the repository's other
// JSON packages. It is a plain value holding no reference to the input.
type SyntaxError struct {
	// Offset is the byte offset, from 0, of the offending byte. For a
	// MaxSize error it is MaxSize, the first byte over the limit.
	Offset int64
	// Line is the 1-based line of Offset; LF, CR and CRLF each end a
	// line.
	Line int
	// Column is the 1-based column of Offset, in bytes from the start of
	// the line.
	Column int
	// Msg describes the problem, such as "invalid character '}' after
	// object key" or `duplicate member "a" (first at line 2, column 3)`.
	Msg string
	// Err is ErrDuplicateKey, a *LimitError (MaxSize, MaxDepth or
	// MaxNodes), or nil for other malformed input.
	Err error
}

// Error returns "jsonpatch: line L, column C: msg".
func (e *SyntaxError) Error() string {
	return "jsonpatch: line " + strconv.Itoa(e.Line) + ", column " + strconv.Itoa(e.Column) +
		": " + e.Msg
}

// Unwrap returns Err.
func (e *SyntaxError) Unwrap() error { return e.Err }

// Op is a JSON Patch operation name (RFC 6902 section 4). The zero Op ""
// is not a valid operation.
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

// Operation is one JSON Patch operation. The zero Operation has Op "",
// so applying or validating it fails with ErrInvalidPatch.
type Operation struct {
	// Op is the operation.
	Op Op

	// Path is the target location ("path"). The zero Pointer is the
	// whole document.
	Path jsonpointer.Pointer

	// From is the source location of a move or copy ("from"). It is
	// ignored for other operations.
	From jsonpointer.Pointer

	// Value is the value of an add, replace or test ("value"). It is
	// ignored for other operations. nil means JSON null. It must be a
	// JSON value as described at Patch.Apply (Go integer kinds and
	// float32 are accepted as numbers); any other Go type fails the
	// operation with jsonpointer.ErrUnsupportedType. Apply copies it and
	// never modifies it.
	Value any
}

// Patch is a JSON Patch document: operations applied in order.
//
// A Patch is a plain slice and may be built in Go as well as decoded.
// A nil or empty Patch is valid and changes nothing. Apply, ApplyJSON
// and Validate only read it, so one Patch may be used by many goroutines
// at once as long as none modifies it.
type Patch []Operation

// OperationError reports the operation of a patch that could not be
// decoded, validated or applied. It holds no reference to the document.
type OperationError struct {
	// Index is the operation's position in the patch, from 0. For
	// DecodePatch it is the position in the JSON array.
	Index int
	// Op is the operation's name, or "" if it could not be read.
	Op Op
	// Path is the operation's "path" in its JSON string form, or "" if it
	// could not be read (or is the whole document).
	Path string
	// Err is the reason: ErrInvalidPatch, ErrTestFailed or
	// jsonpointer.ErrUnsupportedType (possibly wrapped with detail), a
	// *LimitError, or a *jsonpointer.EvalError.
	Err error
}

// Error returns "jsonpatch: operation <i> (<op> <path>): <reason>", for
// example `jsonpatch: operation 2 (test /a): jsonpatch: test failed`.
func (e *OperationError) Error() string {
	return "jsonpatch: operation " + strconv.Itoa(e.Index) + " (" + string(e.Op) + " " + e.Path +
		"): " + e.Err.Error()
}

// Unwrap returns Err.
func (e *OperationError) Unwrap() error { return e.Err }

// DecodePatch decodes a JSON Patch document and validates it with
// Validate, so a structural mistake (a move into its own descendant, a
// remove of the whole document) fails here without a document. Values
// are decoded as encoding/json decodes into an any: float64 numbers
// unless opt.UseNumber is set. opt may be nil.
//
// Errors, in the order they are checked: a *SyntaxError for text that is
// not valid JSON, has a duplicate member name (Err ErrDuplicateKey) or
// is over MaxSize, MaxDepth or MaxNodes (Err a *LimitError); an error
// wrapping ErrInvalidPatch if the document is not an array; a
// *LimitError over MaxOperations; and an *OperationError wrapping
// ErrInvalidPatch for a malformed operation, including a number that
// overflows float64 (such as 1e400) when UseNumber is false. A decoded
// patch can still fail when applied (a missing target, a failed test).
//
// The result does not alias data. Safe for concurrent use.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func DecodePatch(data []byte, opt *Options) (Patch, error) {
	return nil, errUnimplemented
}

// MarshalJSON encodes the patch as a JSON array of operation objects with
// members in the order "op", "from", "path", "value", writing "from" only
// for move and copy and "value" only for add, replace and test. A nil
// Patch encodes as []. It fails with an error wrapping ErrInvalidPatch
// for an unknown Op and jsonpointer.ErrUnsupportedType for a Value of an
// unsupported type. Numbers are written as described at ApplyJSON.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (p Patch) MarshalJSON() ([]byte, error) {
	return nil, errUnimplemented
}

// UnmarshalJSON decodes the patch as DecodePatch does with default
// Options and stores it in *p. Following encoding/json's convention, the
// JSON literal null leaves *p unchanged and returns nil; use DecodePatch
// to reject null. On error *p is unchanged. It does not retain data.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (p *Patch) UnmarshalJSON(data []byte) error {
	return errUnimplemented
}

// Validate checks what can be checked without a document: the patch has
// at most MaxOperations operations; every Op is one of the six; every
// Value is a supported JSON value within MaxDepth and MaxNodes; no move
// has From as a proper prefix of Path; and no remove or move takes the
// whole document as its source. It returns the error Apply would return
// for the first problem (an *OperationError or *LimitError), or nil.
// opt may be nil. Safe for concurrent use.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (p Patch) Validate(opt *Options) error {
	return errUnimplemented
}

// Apply applies the patch to doc and returns the result. opt may be nil.
//
// doc and every operation Value are JSON values as encoding/json's
// Unmarshal into an any produces them, with or without
// Decoder.UseNumber: objects map[string]any, arrays []any, and scalars
// string, float64, json.Number, bool or nil. Go integer kinds and
// float32 are also accepted as numbers and copied unchanged; a nil
// map[string]any or []any counts as an empty object or array. Any other
// Go type, a NaN or infinite float, or a json.Number that is not a valid
// JSON number fails with jsonpointer.ErrUnsupportedType.
//
// Apply first validates the patch (see Validate) and copies doc,
// checking MaxDepth, MaxNodes and MaxWork (a Go value that contains
// itself fails MaxDepth). It then applies each operation in order to the
// copy, as RFC 6902 section 4 says:
//
//   - add: on an object, adds the member or replaces its value; on an
//     array, inserts before the element at the index, where the index
//     may equal the length or be "-" to append. An index past the
//     length is jsonpointer.ErrNotFound. The parent must exist. Path ""
//     replaces the whole document.
//   - remove: the target must exist; array elements after it shift down.
//   - replace: the target must exist; its value is replaced.
//   - move: equivalent to remove at From then add at Path, with Path
//     evaluated after the removal: on ["x","y","z"], moving /0 to /2
//     gives ["y","z","x"] and moving /0 to /3 fails. From must exist even
//     when it equals Path, which then changes nothing.
//   - copy: From must exist; a copy of its value is added at Path as add
//     does.
//   - test: the value at Path must exist and be Equal to Value; else
//     ErrTestFailed.
//
// The patch is atomic (RFC 6902 section 5): doc is never modified, and
// on any error Apply returns a nil result and doc is as it was. The
// result shares no maps or slices with doc or with the patch's values,
// so any of them may be changed afterwards. A nil or empty patch returns
// a copy of doc.
//
// Errors: an *OperationError for the failing operation, wrapping
// ErrInvalidPatch, ErrTestFailed, jsonpointer.ErrUnsupportedType, a
// *LimitError (MaxNodes or MaxWork reached while applying it) or a
// *jsonpointer.EvalError (jsonpointer.ErrNotFound, ErrInvalidIndex,
// ErrNotContainer); or a bare *LimitError for a patch over MaxOperations
// or a doc over the limits.
//
// Safe for concurrent use, including on the same doc and Patch, while
// nobody modifies them.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (p Patch) Apply(doc any, opt *Options) (any, error) {
	return nil, errUnimplemented
}

// ApplyJSON applies the patch to the JSON text doc and returns the result
// as compact JSON. opt may be nil.
//
// Numbers in doc are written back exactly as they were. Numbers in the
// patch's values are written as follows: json.Number as its text,
// integer kinds in decimal, float64 and float32 as encoding/json formats
// them (the shortest text that reads back as the same float64, or
// float32, value, with an
// exponent only below 1e-6 or from 1e21 up). Object members keep the
// order they have in doc; members an operation adds go at the end of
// their object. Strings are re-escaped with encoding/json's rules except
// that <, > and & are not escaped; the input's white space and escapes
// are not kept. A nil or empty patch returns doc re-encoded compactly.
//
// Besides Apply's errors, it returns a *SyntaxError for doc that is not
// valid JSON, has a duplicate member name (Err ErrDuplicateKey) or is
// over MaxSize, MaxDepth or MaxNodes (Err a *LimitError). On error the
// result is nil. The result does not alias doc; doc is not modified.
// Safe for concurrent use.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (p Patch) ApplyJSON(doc []byte, opt *Options) ([]byte, error) {
	return nil, errUnimplemented
}

// ApplyJSON decodes patch with DecodePatch, keeping number text, and
// applies it to doc with Patch.ApplyJSON: the usual way to serve an HTTP
// PATCH request with media type application/json-patch+json. opt may be
// nil; its UseNumber is ignored. It returns the errors of both.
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
// section 4.6, which the test operation uses: the same JSON type;
// strings with the same bytes; arrays of the same length with equal
// elements in order; objects with the same member names and equal
// values, in any order; true, false and null equal only themselves; and
// numbers with the same value, as follows.
//
// Two json.Number values (or integer kinds, or one of each) are compared
// exactly as decimals, however long: 1, 1.0, 1e0 and 10E-1 are equal,
// 9007199254740993 and 9007199254740992 are not, and 0 equals -0. No
// exponent is expanded into digits, so 1e999999999 costs no more than 1.
// A float32 is first turned into its shortest 32-bit decimal text
// (strconv.FormatFloat(f, 'g', -1, 32), so float32(0.1) is 0.1) and then
// treated as a json.Number, which is exactly what ApplyJSON writes for
// it. When either number is a float64, the other is first rounded to the
// nearest float64 (a json.Number too large becomes infinite and equals
// no float), and the two float64 values are compared: this is what a
// test sees when the document was decoded with float64 numbers and the
// patch with json.Number, or the other way round. Because of that
// rounding Equal is not transitive across forms: json.Number
// 9007199254740993 equals float64 9007199254740992, which equals
// json.Number 9007199254740992, but the two json.Numbers differ.
//
// a and b are values as described at Patch.Apply. Equal returns an error
// wrapping jsonpointer.ErrUnsupportedType for any other Go type, an
// invalid json.Number or a non-finite float, and a *LimitError past
// MaxDepth or MaxWork. opt may be nil. Equal does not modify a or b and
// is safe for concurrent use.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func Equal(a, b any, opt *Options) (bool, error) {
	return false, errUnimplemented
}
