package jsonc

import (
	"errors"
	"fmt"
	"strconv"
)

// Default limits, used when the corresponding [Options] field is zero or
// negative. They are exported so callers can name them.
const (
	// DefaultMaxSize is the default bound on the input, in bytes: 32 MiB.
	DefaultMaxSize = 32 << 20

	// DefaultMaxDepth is the default bound on the nesting of arrays and
	// objects, in levels: a scalar at the top level has depth 0 and "[[]]"
	// has depth 2. It matches encoding/yaml, encoding/toml and
	// encoding/jsonpatch.
	DefaultMaxDepth = 1000
)

// Sentinel errors for the conditions callers branch on. They are never
// returned bare: ErrTooLarge arrives wrapped in a *LimitError, and both
// arrive as the Err of a *SyntaxError, so test with errors.Is rather than
// ==. They are fixed values: do not reassign them.
var (
	// ErrTooLarge reports input over one of the limits in Options (MaxSize
	// or MaxDepth). Every *LimitError wraps it.
	ErrTooLarge = errors.New("jsonc: too large")

	// ErrDuplicateKey reports an object with two members whose keys are
	// equal after unescaping, when Options.AllowDuplicateKeys is false.
	// It is one value shared with encoding/jsonpointer and
	// encoding/jsonpatch, so errors.Is matches across the packages; its
	// message is therefore "json: duplicate object member", without this
	// package's name.
	ErrDuplicateKey = errors.New("json: duplicate object member")
)

// errUnimplemented is returned by every unimplemented function that has an
// error result. It wraps errors.ErrUnsupported.
var errUnimplemented = fmt.Errorf("jsonc: not implemented: %w", errors.ErrUnsupported)

// unimplemented is the panic value of every unimplemented function that
// has no error result, so that none of them can give a silent wrong answer.
const unimplemented = "jsonc: unimplemented"

// LimitError reports input over one of the limits in Options. It wraps
// ErrTooLarge, and is returned as the Err of a *SyntaxError that gives the
// position where the limit was crossed. The limits and their units:
//
//   - "MaxSize": bytes of input (for a Decoder, bytes of one value
//     together with the whitespace and comments before it);
//   - "MaxDepth": levels of array and object nesting.
//
// The type shape, field names and message form are shared with
// encoding/jsonpatch. A LimitError holds no reference to the input and is
// safe to read from several goroutines. The zero LimitError is never
// returned.
type LimitError struct {
	// Limit is the name of the Options field: "MaxSize" or "MaxDepth".
	Limit string
	// Max is the limit that applied, in the unit above, after a zero or
	// negative field was replaced by its default.
	Max int64
}

// Error returns "jsonc: too large: over <Limit> (<Max> <unit>)", such as
// "jsonc: too large: over MaxDepth (1000 levels)" or
// "jsonc: too large: over MaxSize (33554432 bytes)". An unknown Limit has
// no unit.
func (e *LimitError) Error() string {
	n := strconv.FormatInt(e.Max, 10)
	switch e.Limit {
	case "MaxSize":
		n += " bytes"
	case "MaxDepth":
		n += " levels"
	}
	return "jsonc: too large: over " + e.Limit + " (" + n + ")"
}

// Unwrap returns ErrTooLarge.
func (e *LimitError) Unwrap() error { return ErrTooLarge }

// Options configure reading: which extensions are accepted, how keys and
// unknown fields are treated, how numbers are stored, and the limits.
// The package-level functions use the defaults; for other settings call
// the same function as a method on an *Options, for example
// (&jsonc.Options{UseNumber: true}).Unmarshal(data, &v), or pass it to
// NewDecoder. The methods have pointer receivers and a nil *Options means
// the defaults, so var o *jsonc.Options; o.Unmarshal(data, &v) works. A
// nil *Options and the zero Options both mean the defaults: JSONC with comments
// and trailing commas, unique keys, valid UTF-8, a non-empty document,
// [DefaultMaxSize] and [DefaultMaxDepth]. Every zero field means the
// stricter or bounded choice, and a zero or negative limit means its
// default; there is no setting that removes a limit.
//
// Methods read the options during the call and do not retain the
// pointer; NewDecoder copies them. An Options value is never modified, so
// one may be shared by concurrent calls. The meaning of the fields (nil,
// zero or negative limit means the default; *LimitError naming the field)
// is shared with encoding/jsonpatch.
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
	// whose Err is ErrDuplicateKey, positioned at the second key, whose
	// message names the key and the first occurrence:
	//
	//	duplicate key "a" (first at line 2, column 3)
	//
	// prefixed, as for every SyntaxError, with "jsonc: line L, column C: ".
	//
	// Keys are compared after unescaping exactly as encoding/json unescapes
	// them: "a" equals "a", and a lone surrogate escape equals U+FFFD,
	// so {"\ud800":1,"\udc00":2} is a duplicate. Keys that differ only in
	// case ({"k":1,"K":2}) are not duplicates here, although encoding/json
	// stores both in the same struct field (it matches field names
	// case-insensitively); the last one wins.
	//
	// Note that the default refuses files that VS Code and tsc load (they
	// keep the last value and at most warn).
	AllowDuplicateKeys bool

	// AllowEmpty accepts a document that is empty or holds only whitespace
	// and comments. Unmarshal then leaves v unchanged, and Standardize
	// returns the input with its comments blanked, which is not valid JSON.
	// False rejects such a document with a *SyntaxError. A Decoder ignores
	// this field: an empty stream is io.EOF.
	AllowEmpty bool

	// DisallowUnknownFields makes Unmarshal and Decoder.Decode fail when an
	// object key matches no field of the destination struct, as
	// json.Decoder.DisallowUnknownFields does. False ignores such keys.
	DisallowUnknownFields bool

	// UseNumber makes Unmarshal and Decoder.Decode store numbers in an
	// interface{} as json.Number instead of float64, as
	// json.Decoder.UseNumber does.
	UseNumber bool

	// MaxSize bounds the input in bytes: the whole document for Standardize,
	// StandardizeInPlace, Valid and Unmarshal, and for a Decoder each value
	// together with the whitespace and comments before it (including bytes
	// read ahead by More). Zero or negative means DefaultMaxSize. Going
	// over it returns a *SyntaxError whose Err is a *LimitError with Limit
	// "MaxSize".
	MaxSize int64

	// MaxDepth bounds the nesting of arrays and objects, in levels. Zero or
	// negative means DefaultMaxDepth. Values above encoding/json's own
	// limit (10000) are lowered to it, so our error is reported first.
	// Going over it returns a *SyntaxError whose Err is a *LimitError with
	// Limit "MaxDepth".
	MaxDepth int
}

// SyntaxError reports input that is not valid JSONC (or not valid JSON when
// Options.Strict is set), a duplicate key, or a limit exceeded. Every error
// found while scanning, before encoding/json runs, is a *SyntaxError, and
// nothing has been decoded into the destination when one is returned.
//
// It is returned as a pointer and is a plain value: it holds no reference
// to the input, and reading it from several goroutines is safe. The zero
// SyntaxError is never returned.
type SyntaxError struct {
	Offset int64  // byte offset of the offending byte, 0-based
	Line   int    // 1-based; LF, CR and CRLF each end a line
	Column int    // 1-based, in bytes from the start of the line
	Msg    string // description, lower case, without the position
	Err    error  // a *LimitError, ErrDuplicateKey, or nil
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
// json.Unmarshaler or encoding.TextUnmarshaler.
//
// Offset is the start of the offending value in the original input (for a
// Decoder, counted from the start of the stream). encoding/json reports how
// many bytes it had read instead (just after a scalar, just after the "{" or
// "[" of a container, or after the following delimiter for a number that
// overflows); the start is recovered from that position.
//
// encoding/json gives no position for unknown fields, errors from
// json.Unmarshaler and encoding.TextUnmarshaler, or a malformed value in a
// field tagged ",string" (such as a json.Number or int read from a
// string); Offset is then -1 and Line and Column are 0.
//
// Err is the encoding/json error. A *json.UnmarshalTypeError is replaced by
// a copy whose Offset equals e.Offset, so both agree; the error encoding/json
// returned is not modified. errors.As(err, new(*json.UnmarshalTypeError))
// finds the copy.
//
// It holds no reference to the input; reading it from several goroutines
// is safe. The zero DecodeError is never returned.
type DecodeError struct {
	Offset int64 // byte offset of the value, or -1 when unknown
	Line   int   // 1-based, or 0 when unknown
	Column int   // 1-based, in bytes, or 0 when unknown
	Err    error // the encoding/json error (see above)
}

// Error returns "jsonc: line L, column C: <encoding/json message>", or
// "jsonc: <encoding/json message>" when the position is unknown. It panics
// if e.Err is nil, which never happens for errors this package returns.
func (e *DecodeError) Error() string {
	if e.Line == 0 {
		return "jsonc: " + e.Err.Error()
	}
	return fmt.Sprintf("jsonc: line %d, column %d: %v", e.Line, e.Column, e.Err)
}

// Unwrap returns e.Err.
func (e *DecodeError) Unwrap() error { return e.Err }

// Standardize returns plain JSON for the JSONC document src using the
// default options. It is (*Options)(nil).Standardize(src): see that method
// for the output, errors and ownership. Safe for concurrent use.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func Standardize(src []byte) ([]byte, error) {
	return (*Options)(nil).Standardize(src)
}

// StandardizeInPlace is Standardize writing into b itself, using the
// default options. It is (*Options)(nil).StandardizeInPlace(b): see that
// method.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func StandardizeInPlace(b []byte) error {
	return (*Options)(nil).StandardizeInPlace(b)
}

// Valid reports whether src is one JSONC document under the default
// options, with nothing but whitespace and comments after it. It is
// (*Options)(nil).Valid(src). src is not modified or retained. Safe for
// concurrent use.
//
// Not implemented yet: it panics with "jsonc: unimplemented".
func Valid(src []byte) bool { return (*Options)(nil).Valid(src) }

// Unmarshal decodes the JSONC document data into v using the default
// options, like json.Unmarshal. It is (*Options)(nil).Unmarshal(data, v):
// see that method for the rules, errors and ownership. Safe for concurrent
// use as long as concurrent calls do not share v.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func Unmarshal(data []byte, v any) error {
	return (*Options)(nil).Unmarshal(data, v)
}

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
// A nil o means the defaults. The output is accepted by json.Valid (except
// for an empty document under AllowEmpty) and, standardized again, is
// unchanged. src and *o are not modified or retained, and the result does
// not alias src; the caller owns it. Safe for concurrent use, including on
// the same src.
//
// Every error is a *SyntaxError, and the returned slice is then nil. Its
// Err is a *LimitError for MaxSize (checked before scanning; Offset is then
// MaxSize, the first byte over the limit) or MaxDepth (Offset is the
// bracket that crossed it), ErrDuplicateKey for a repeated key, and nil for
// other invalid input.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (o *Options) Standardize(src []byte) ([]byte, error) {
	return nil, errUnimplemented
}

// StandardizeInPlace validates b as Standardize does and, on success,
// overwrites its comments, trailing commas and byte order mark with spaces
// in place, allocating nothing beyond the duplicate-key sets. A nil o
// means the defaults. On error b is not modified (validation completes
// before the first write). Errors are those of Standardize. Neither b nor
// o is retained after the call returns. The caller must not read or write
// b from another goroutine during the call; calls on different buffers may
// run concurrently.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (o *Options) StandardizeInPlace(b []byte) error {
	return errUnimplemented
}

// Valid reports whether Standardize would succeed on src with these
// options (a nil o means the defaults), without allocating the output. It
// returns false for input longer than MaxSize. src and *o are not modified
// or retained. Safe for concurrent use.
//
// Not implemented yet: it panics with "jsonc: unimplemented".
func (o *Options) Valid(src []byte) bool { panic(unimplemented) }

// Unmarshal validates and standardizes data as Standardize does, then
// decodes it into v, which must be a non-nil pointer, with encoding/json:
// json.Unmarshal, or json.NewDecoder over the standardized bytes when
// UseNumber or DisallowUnknownFields is set (they exist only on
// json.Decoder). A nil o means the defaults. All of encoding/json's rules
// apply (struct tags, case-insensitive field matching, json.Unmarshaler,
// json.RawMessage); RawMessage values and the bytes passed to UnmarshalJSON
// are the standardized bytes, with comments already replaced by spaces.
//
// Errors: a *SyntaxError as from Standardize (v is then not modified); a
// *DecodeError wrapping the encoding/json error when the value does not fit
// v (v may then be partly filled, as with json.Unmarshal); and
// *json.InvalidUnmarshalError, unwrapped, when v is not a non-nil pointer.
//
// data and *o are not modified or retained, and nothing stored in v
// aliases data (strings and RawMessage values are copies). Safe for
// concurrent use as long as concurrent calls do not share v.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (o *Options) Unmarshal(data []byte, v any) error {
	return errUnimplemented
}
