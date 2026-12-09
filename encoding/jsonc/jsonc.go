package jsonc

import (
	"errors"
	"fmt"
)

// Default limits used when the corresponding [Options] field is zero.
const (
	// DefaultMaxSize is the default bound on the input, in bytes: 32 MiB.
	DefaultMaxSize = 32 << 20

	// DefaultMaxDepth is the default bound on the nesting of arrays and
	// objects. A scalar at the top level has depth 0; "[[]]" has depth 2.
	DefaultMaxDepth = 512
)

// Sentinel errors. Functions return them wrapped, so test with errors.Is.
var (
	// ErrTooLarge reports input over Options.MaxSize, or nesting over
	// Options.MaxDepth (through ErrTooDeep, which wraps it).
	ErrTooLarge = errors.New("jsonc: input too large")

	// ErrTooDeep reports arrays and objects nested deeper than
	// Options.MaxDepth. It wraps ErrTooLarge, so errors.Is(err, ErrTooLarge)
	// also matches. It is returned as the Err of a *SyntaxError.
	ErrTooDeep = fmt.Errorf("jsonc: nesting too deep: %w", ErrTooLarge)

	// ErrDuplicateKey reports an object with two members whose keys are
	// equal after unescaping, when Options.AllowDuplicateKeys is false. It
	// is returned as the Err of a *SyntaxError positioned at the second key.
	ErrDuplicateKey = errors.New("jsonc: duplicate object key")
)

// errUnimplemented is returned by every function of the sketch.
var errUnimplemented = errors.New("jsonc: not implemented")

// Options configure reading. A nil *Options and the zero Options both mean
// the defaults: JSONC with comments and trailing commas, unique keys, valid
// UTF-8, [DefaultMaxSize] and [DefaultMaxDepth]. Every zero field means the
// stricter or bounded choice; there is no setting that removes a limit.
//
// An Options value is only read, never modified, so one may be shared by
// concurrent calls.
type Options struct {
	// Strict accepts exactly RFC 8259 JSON: no comments, no trailing
	// commas and no byte order mark. False means JSONC.
	Strict bool

	// DisallowTrailingCommas rejects a comma after the last element of an
	// array or the last member of an object while still allowing comments
	// (node-jsonc-parser's default, allowTrailingComma: false). False
	// allows one trailing comma per array or object, as VS Code settings
	// and tsconfig do. Strict implies it.
	DisallowTrailingCommas bool

	// AllowDuplicateKeys accepts objects with repeated keys; encoding/json
	// then keeps the last value. False rejects them with a *SyntaxError
	// whose Err is ErrDuplicateKey (RFC 8259 section 4 says names SHOULD
	// be unique; a repeated setting is almost always a mistake).
	AllowDuplicateKeys bool

	// DisallowUnknownFields makes Unmarshal and Decoder.Decode fail when an
	// object key matches no field of the destination struct, as
	// json.Decoder.DisallowUnknownFields does. False ignores such keys.
	DisallowUnknownFields bool

	// UseNumber makes Unmarshal and Decoder.Decode store numbers in an
	// interface{} as json.Number instead of float64, as
	// json.Decoder.UseNumber does.
	UseNumber bool

	// MaxSize bounds the input in bytes: the whole document for Standardize,
	// Valid and Unmarshal, and each value with the whitespace and comments
	// before it for Decoder. Zero or negative means DefaultMaxSize.
	MaxSize int64

	// MaxDepth bounds the nesting of arrays and objects. Zero or negative
	// means DefaultMaxDepth. Values above encoding/json's own limit (10000)
	// are lowered to it.
	MaxDepth int
}

// SyntaxError reports input that is not valid JSONC (or not valid JSON when
// Options.Strict is set), or a nesting or duplicate-key violation found while
// scanning.
type SyntaxError struct {
	Offset int64  // byte offset of the offending byte, 0-based
	Line   int    // 1-based; LF, CR and CRLF each end a line
	Column int    // 1-based, in bytes from the start of the line
	Msg    string // description, lower case, without the position
	Err    error  // ErrTooDeep, ErrDuplicateKey or nil
}

// Error returns "jsonc: line L, column C: msg".
func (e *SyntaxError) Error() string {
	return fmt.Sprintf("jsonc: line %d, column %d: %s", e.Line, e.Column, e.Msg)
}

// Unwrap returns e.Err.
func (e *SyntaxError) Unwrap() error { return e.Err }

// DecodeError reports a failure of encoding/json after the input was
// validated and standardized: a value that does not fit its destination
// (*json.UnmarshalTypeError), an unknown field, or an error returned by a
// json.Unmarshaler or encoding.TextUnmarshaler. Err is the error from
// encoding/json, so errors.As(err, new(*json.UnmarshalTypeError)) still
// works.
type DecodeError struct {
	Offset int64 // byte offset in the original input, or -1 when unknown
	Line   int   // 1-based, or 0 when unknown
	Column int   // 1-based, in bytes, or 0 when unknown
	Err    error // the encoding/json error
}

// Error returns "jsonc: line L, column C: <encoding/json message>", or
// "jsonc: <encoding/json message>" when the position is unknown.
func (e *DecodeError) Error() string {
	if e.Line == 0 {
		return "jsonc: " + e.Err.Error()
	}
	return fmt.Sprintf("jsonc: line %d, column %d: %v", e.Line, e.Column, e.Err)
}

// Unwrap returns e.Err.
func (e *DecodeError) Unwrap() error { return e.Err }

// Standardize returns plain JSON for the JSONC document src, using the
// default options. It is Options{}.Standardize(src).
func Standardize(src []byte) ([]byte, error) { return Options{}.Standardize(src) }

// Valid reports whether src is one JSONC document under the default
// options, with nothing but whitespace and comments after it.
func Valid(src []byte) bool { return Options{}.Valid(src) }

// Unmarshal decodes the JSONC document data into v using the default
// options. It is Options{}.Unmarshal(data, v).
func Unmarshal(data []byte, v any) error { return Options{}.Unmarshal(data, v) }

// Standardize validates src as one JSONC document and returns a new slice
// of the same length holding plain RFC 8259 JSON:
//
//   - every byte of a comment becomes a space, except LF and CR inside
//     block comments, which are kept, so lines and byte offsets are
//     unchanged;
//   - each trailing comma becomes a space;
//   - a leading byte order mark becomes three spaces;
//   - every other byte is copied unchanged (strings and numbers are not
//     re-encoded, and whitespace is not removed).
//
// The output is accepted by json.Valid and, standardized again, is
// unchanged. src is not modified or retained.
//
// It returns a *SyntaxError for invalid input (its Err is ErrTooDeep or
// ErrDuplicateKey for those cases) and an error wrapping ErrTooLarge when
// len(src) exceeds MaxSize. On error the returned slice is nil.
func (o Options) Standardize(src []byte) ([]byte, error) {
	return nil, errUnimplemented
}

// Valid reports whether Standardize would succeed on src.
func (o Options) Valid(src []byte) bool { return false }

// Unmarshal validates and standardizes data as Standardize does, then
// decodes it into v with encoding/json, which must be a non-nil pointer.
// All of encoding/json's rules apply (struct tags, case-insensitive field
// matching, json.Unmarshaler, json.RawMessage); RawMessage values and the
// bytes passed to UnmarshalJSON are the standardized bytes, with comments
// already replaced by spaces.
//
// Errors: a *SyntaxError or ErrTooLarge as from Standardize (v is then not
// modified); a *DecodeError wrapping the encoding/json error when the value
// does not fit v (v may then be partly filled, as with json.Unmarshal); and
// *json.InvalidUnmarshalError, unwrapped, when v is not a non-nil pointer.
func (o Options) Unmarshal(data []byte, v any) error {
	return errUnimplemented
}
