package jsonpointer

import (
	"errors"
	"fmt"
	"strconv"
)

// errUnimplemented is returned by the sketch's stubs that have an error
// result. It wraps errors.ErrUnsupported.
var errUnimplemented = fmt.Errorf("jsonpointer: not implemented: %w", errors.ErrUnsupported)

// unimplemented is the panic value of the stubs that have no error result.
const unimplemented = "jsonpointer: unimplemented"

// evalErrorText is what EvalError.Error returns until it formats the
// pointer, token and reason.
const evalErrorText = "jsonpointer: evaluation error (message not implemented)"

// Errors the package returns, grouped as a set. Evaluation failures are
// *EvalError values whose Err is, or wraps, one of the first four;
// GetJSON's errors about the JSON text are *SyntaxError values whose Err
// may be ErrDuplicateKey or a *LimitError (which wraps ErrTooLarge). Test
// with errors.Is, not ==. They are fixed values: do not reassign them.
var (
	// ErrNotFound reports a value that does not exist: a missing object
	// member, an array index at or past the end of the array (including
	// a well-formed index too large for an int), or the token "-", which
	// names the element after the last and so never exists.
	ErrNotFound = errors.New("jsonpointer: value not found")

	// ErrInvalidIndex reports a token applied to an array that is not
	// written as an array index: not all decimal digits, a leading zero
	// ("01", "00"), a sign ("-1", "+1"), an exponent ("1e0") or an empty
	// token. It does not wrap ErrNotFound: RFC 6901 section 4 makes a
	// malformed index an error of its own. Test for both if all you want
	// to know is whether a value is there.
	ErrInvalidIndex = errors.New("jsonpointer: invalid array index")

	// ErrNotContainer reports a token applied to a string, number,
	// boolean or null, which have no members. It does not wrap
	// ErrNotFound.
	ErrNotContainer = errors.New("jsonpointer: value is not an object or array")

	// ErrUnsupportedType reports a Go value on the evaluated path that is
	// not part of a JSON tree (see Pointer.Get for the accepted types),
	// such as a map[string]string, a struct or a json.RawMessage.
	ErrUnsupportedType = errors.New("jsonpointer: unsupported Go type in document")

	// ErrDuplicateKey reports, from GetJSON, an object on the evaluated
	// path that has the selected member name more than once, names being
	// compared after unescaping ("a" and "\u0061" are the same name),
	// when Options.AllowDuplicateKeys is false. RFC 8259 leaves the
	// meaning of such an object undefined, so GetJSON refuses to pick
	// one. Repeats of other names are not checked. It is returned as the
	// Err of a *SyntaxError positioned at the second occurrence.
	// It is the same value as encoding/jsonc's and encoding/jsonpatch's
	// ErrDuplicateKey (all three come from one shared scanner), so one
	// errors.Is test matches any of them; its message therefore has the
	// neutral prefix "json:". (In this sketch it is still a separate
	// value; see DESIGN.md.)
	ErrDuplicateKey = errors.New("json: duplicate object member")

	// ErrTooLarge reports GetJSON input over a limit in Options. It is
	// returned wrapped in a *LimitError naming the limit, itself the Err
	// of a *SyntaxError.
	ErrTooLarge = errors.New("jsonpointer: too large")
)

// Default limits for GetJSON, used where the Options field is zero or
// negative. GetJSON builds no tree, so the size limit is higher than
// encoding/jsonpatch's.
const (
	// DefaultMaxSize is the largest GetJSON input, in bytes: 32 MiB.
	DefaultMaxSize = 32 << 20

	// DefaultMaxDepth is the deepest nesting of arrays and objects
	// GetJSON reads, in levels: a scalar at the top has depth 0 and
	// "[[]]" has depth 2. It matches encoding/jsonpatch, encoding/yaml
	// and encoding/toml.
	DefaultMaxDepth = 1000
)

// Options bounds GetJSON for untrusted input. A nil *Options, the zero
// Options, and any zero or negative field mean the defaults; there is no
// value that removes a limit (set a large one). GetJSON copies what it
// needs, so the Options may be changed or shared after the call.
type Options struct {
	// MaxSize bounds the input in bytes. Zero or negative means
	// DefaultMaxSize.
	MaxSize int64

	// MaxDepth bounds the nesting of arrays and objects, in levels.
	// Zero or negative means DefaultMaxDepth.
	MaxDepth int

	// AllowDuplicateKeys lets GetJSON select from an object that repeats
	// the selected name; the last occurrence wins, as in encoding/json.
	// False (the default) fails with ErrDuplicateKey.
	AllowDuplicateKeys bool
}

// LimitError reports input over a limit. It wraps ErrTooLarge. It is a
// plain value.
type LimitError struct {
	// Limit is the name of the Options field: "MaxSize" (Max in bytes)
	// or "MaxDepth" (Max in nesting levels).
	Limit string
	// Max is the limit that applied, in the unit named above.
	Max int64
}

// Error returns "jsonpointer: too large: over <Limit> (<Max> <unit>)",
// for example "jsonpointer: too large: over MaxDepth (1000 levels)".
func (e *LimitError) Error() string {
	unit := "bytes"
	if e.Limit == "MaxDepth" {
		unit = "levels"
	}
	return "jsonpointer: too large: over " + e.Limit + " (" + strconv.FormatInt(e.Max, 10) + " " +
		unit + ")"
}

// Unwrap returns ErrTooLarge.
func (e *LimitError) Unwrap() error { return ErrTooLarge }

// SyntaxError reports a malformed pointer or token (from Parse,
// ParseFragment, Unescape and UnmarshalText), or
// JSON text that GetJSON cannot read. It has the same shape as the
// SyntaxError of the repository's other JSON packages. It is a plain
// value holding no reference to the input.
type SyntaxError struct {
	// Offset is the byte offset, from 0, of the offending byte: in the
	// pointer string (for ParseFragment, in the fragment including its
	// "#"), or in GetJSON's data. For a MaxSize error it is MaxSize, the
	// first byte over the limit.
	Offset int64
	// Line is the 1-based line of Offset; LF, CR and CRLF each end a
	// line. A pointer string is always line 1.
	Line int
	// Column is the 1-based column of Offset, in bytes from the start of
	// the line.
	Column int
	// Msg describes the problem, such as `"~" not followed by "0" or
	// "1"`, `pointer does not start with "/"` or `invalid character '}'
	// after object key`.
	Msg string
	// Err is ErrDuplicateKey, a *LimitError, or nil.
	Err error
}

// Error returns "jsonpointer: line L, column C: msg", for example
// `jsonpointer: line 1, column 4: "~" not followed by "0" or "1"`.
func (e *SyntaxError) Error() string {
	return "jsonpointer: line " + strconv.Itoa(e.Line) + ", column " + strconv.Itoa(e.Column) +
		": " + e.Msg
}

// Unwrap returns Err.
func (e *SyntaxError) Unwrap() error { return e.Err }

// EvalError reports a pointer that could not be evaluated against a
// document. It is a plain value holding no reference to the document.
type EvalError struct {
	// Pointer is the pointer being evaluated, in its JSON string form.
	Pointer string
	// TokenIndex is the position, from 0, in the pointer's tokens of the
	// token that failed.
	TokenIndex int
	// Err is ErrNotFound, ErrInvalidIndex, ErrNotContainer or
	// ErrUnsupportedType, possibly wrapped with detail.
	Err error
}

// Error will return "jsonpointer: <pointer>: token <i> <token>: <reason>",
// for example `jsonpointer: /a/b: token 1 "b": value not found`.
// Not implemented yet: it returns the fixed text evalErrorText.
func (e *EvalError) Error() string {
	return evalErrorText
}

// Unwrap returns Err.
func (e *EvalError) Unwrap() error { return e.Err }

// Pointer is a parsed JSON Pointer: a list of unescaped reference tokens.
//
// The zero Pointer is the whole-document pointer "" and is ready to use.
// A Pointer is immutable: methods that derive a new pointer copy the
// tokens, so a Pointer may be shared, stored and used from many
// goroutines at once. Pointers cannot be compared with == or used as map
// keys (they hold a slice); use Equal to compare them and String() as a
// map key (the string form is unique for each pointer).
type Pointer struct {
	tokens []string
}

// New returns the pointer with the given unescaped reference tokens. It
// copies tokens; later changes to the caller's slice do not affect the
// pointer. New() is the whole-document pointer. Every string is a valid
// token, including "", "-" and strings holding "/" or "~".
func New(tokens ...string) Pointer {
	return Pointer{tokens: append([]string(nil), tokens...)}
}

// Parse parses the JSON string form of a pointer (RFC 6901 section 3):
// either "" (the whole document) or a sequence of "/" each followed by a
// token, in which "~1" decodes to "/" and "~0" to "~". "/" alone is a
// pointer with one empty token, which names the member "" of an object.
//
// It returns a *SyntaxError if s is not empty and does not start with
// "/", if a "~" is not followed by "0" or "1", or if s is not valid UTF-8
// (RFC 6901 section 3 defines a pointer as a Unicode string). It does
// not check array indices, because "01" is a fine object member name;
// indices are checked when the pointer is evaluated. The result does not
// alias s. Parse takes time and memory linear in len(s).
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func Parse(s string) (Pointer, error) {
	return Pointer{}, errUnimplemented
}

// MustParse is like Parse but panics with Parse's error if s is not a
// valid pointer. Use it for pointers written as literals.
func MustParse(s string) Pointer {
	p, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return p
}

// ParseFragment parses the URI fragment identifier form of a pointer
// (RFC 6901 section 6): "#" followed by the percent-encoded UTF-8 of the
// JSON string form, as in "#/c%25d" for the token "c%d". It
// percent-decodes the text after "#", then parses the result as Parse
// does. "#" alone is the whole-document pointer.
//
// It returns a *SyntaxError if s does not start with "#", has a
// malformed percent escape, decodes to invalid UTF-8, contains a
// character that RFC 3986 section 3.5 does not allow in a fragment
// (outside a percent escape), or fails Parse.
//
// To evaluate the fragment of a net/url URL u, pass
// "#" + u.EscapedFragment().
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func ParseFragment(s string) (Pointer, error) {
	return Pointer{}, errUnimplemented
}

// Escape returns token with each "~" written as "~0" and each "/" as
// "~1", the form a token takes after a "/" in a pointer's string form.
//
// Not implemented yet: it panics with "jsonpointer: unimplemented".
func Escape(token string) string {
	panic(unimplemented)
}

// Unescape decodes "~1" to "/" and "~0" to "~" in one escaped token. It
// returns a *SyntaxError if a "~" is not followed by "0" or "1". A "/"
// in token is kept as is (Parse splits on "/" before unescaping).
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func Unescape(token string) (string, error) {
	return "", errUnimplemented
}

// ParseIndex parses an array index token (RFC 6901 section 4): "0", or a
// digit 1-9 followed by decimal digits.
//
// It returns an error wrapping ErrInvalidIndex for any other spelling,
// including "-", a sign, a leading zero, an exponent and the empty
// token. A well-formed index too large for an int returns an error
// wrapping ErrNotFound, because no array can have that element; Get,
// GetJSON and encoding/jsonpatch report it the same way.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func ParseIndex(token string) (int, error) {
	return 0, errUnimplemented
}

// String returns the pointer's JSON string form, such as "/a~1b/0". The
// whole-document pointer is "". Parse(p.String()) is Equal to p, and for
// every string s that Parse accepts, the result's String() is s.
//
// Not implemented yet: it panics with "jsonpointer: unimplemented".
func (p Pointer) String() string {
	panic(unimplemented)
}

// Fragment returns the pointer's URI fragment form: "#" followed by the
// JSON string form with every byte that RFC 3986 does not allow in a
// fragment percent-encoded (non-ASCII is always encoded), such as
// "#/c%25d". The whole-document pointer is "#".
//
// Not implemented yet: it panics with "jsonpointer: unimplemented".
func (p Pointer) Fragment() string {
	panic(unimplemented)
}

// Tokens returns a copy of the pointer's unescaped reference tokens,
// which the caller may modify. It returns nil for the whole-document
// pointer.
func (p Pointer) Tokens() []string { return append([]string(nil), p.tokens...) }

// Len returns the number of reference tokens; 0 for the whole-document
// pointer.
func (p Pointer) Len() int { return len(p.tokens) }

// Token returns the i'th unescaped reference token, counting from 0. It
// panics if i is not in [0, Len()).
func (p Pointer) Token(i int) string { return p.tokens[i] }

// IsRoot reports whether p is the whole-document pointer "".
func (p Pointer) IsRoot() bool { return len(p.tokens) == 0 }

// Parent returns p without its last token. The parent of the
// whole-document pointer is itself.
//
// Not implemented yet: it panics with "jsonpointer: unimplemented".
func (p Pointer) Parent() Pointer {
	panic(unimplemented)
}

// Last returns the last token of p, or "" for the whole-document pointer;
// use IsRoot to tell that apart from a last token that is "".
//
// Not implemented yet: it panics with "jsonpointer: unimplemented".
func (p Pointer) Last() string {
	panic(unimplemented)
}

// Append returns a new pointer: p followed by the given unescaped tokens.
// It does not modify p.
//
// Not implemented yet: it panics with "jsonpointer: unimplemented".
func (p Pointer) Append(tokens ...string) Pointer {
	panic(unimplemented)
}

// AppendIndex returns a new pointer: p followed by the decimal array
// index i. It panics if i is negative.
//
// Not implemented yet: it panics with "jsonpointer: unimplemented".
func (p Pointer) AppendIndex(i int) Pointer {
	panic(unimplemented)
}

// Equal reports whether p and q have the same tokens.
//
// Not implemented yet: it panics with "jsonpointer: unimplemented".
func (p Pointer) Equal(q Pointer) bool {
	panic(unimplemented)
}

// HasPrefix reports whether q's tokens are a prefix of p's, so that p
// names q's target or a value inside it. Every pointer has the
// whole-document pointer as a prefix, and every pointer is a prefix of
// itself. The comparison is by whole tokens: "/ab" does not have "/a" as
// a prefix.
//
// Not implemented yet: it panics with "jsonpointer: unimplemented".
func (p Pointer) HasPrefix(q Pointer) bool {
	panic(unimplemented)
}

// MarshalText returns the JSON string form, so a Pointer field encodes
// as a JSON string with encoding/json. It never fails.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (p Pointer) MarshalText() ([]byte, error) {
	return nil, errUnimplemented
}

// UnmarshalText parses b as Parse does and stores the result in *p. On
// error *p is unchanged. It does not retain b.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (p *Pointer) UnmarshalText(b []byte) error {
	return errUnimplemented
}

// Get evaluates p against doc (RFC 6901 section 4) and returns the value
// it points at. The whole-document pointer returns doc itself.
//
// doc is a decoded JSON value as encoding/json's Unmarshal into an any
// produces it, with or without Decoder.UseNumber: objects are
// map[string]any, arrays []any, and scalars string, float64,
// json.Number, bool or nil. Go integer kinds and float32 are also
// accepted as numbers. A nil map[string]any or []any counts as an empty
// object or array. Get only looks inside containers, so it does not
// check the scalars it passes by.
//
// For each token: on an object, the member with that exact name
// (compared byte by byte, no Unicode normalisation); on an array, the
// element whose index the token spells. Errors are an *EvalError
// wrapping ErrNotFound (missing member, index at or past the end, or
// "-"), ErrInvalidIndex (a token on an array that is not an index),
// ErrNotContainer (a token on a scalar) or ErrUnsupportedType (any other
// Go type met where a token must be applied).
//
// Get does not modify doc. The result aliases doc: changing a returned
// map or slice changes doc. Concurrent Gets on one document are safe
// while nobody modifies it. Get takes one lookup per token.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (p Pointer) Get(doc any) (any, error) {
	return nil, errUnimplemented
}

// GetJSON evaluates p against the JSON text data and returns the bytes of
// the value it points at, without surrounding white space. The result is
// a subslice of data (it aliases data; copy it before changing data).
// The whole-document pointer returns all of data minus surrounding white
// space. Use it to pull one value out of a large document without
// decoding the rest, or to read a number exactly as written. opt may be
// nil.
//
// GetJSON first checks that data is exactly one valid RFC 8259 JSON value
// in valid UTF-8, within opt's MaxSize and MaxDepth, and returns a
// *SyntaxError otherwise (its Err is a *LimitError for a limit). It then
// reads the containers on the path, skipping other values without
// decoding them. Member names are compared after unescaping; a lone
// UTF-16 surrogate escape in a name decodes to U+FFFD, as in
// encoding/json. An object on the path that repeats the selected name is
// a *SyntaxError whose Err is ErrDuplicateKey unless
// opt.AllowDuplicateKeys is set. Evaluation failures are the *EvalError
// values Get returns, except that ErrUnsupportedType cannot occur.
//
// GetJSON does not modify or retain data, takes time linear in
// len(data) and memory proportional to the nesting depth, and is safe
// for concurrent use.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (p Pointer) GetJSON(data []byte, opt *Options) ([]byte, error) {
	return nil, errUnimplemented
}

// Get parses pointer with Parse and evaluates it against doc with
// Pointer.Get. It returns Parse's *SyntaxError or Get's *EvalError.
func Get(doc any, pointer string) (any, error) {
	p, err := Parse(pointer)
	if err != nil {
		return nil, err
	}
	return p.Get(doc)
}
