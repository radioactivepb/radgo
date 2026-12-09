package jsonpointer

import (
	"errors"
	"strconv"
)

// errUnimplemented is returned by the sketch's stubs.
var errUnimplemented = errors.New("jsonpointer: unimplemented")

// Errors reported by evaluation, grouped as a set. Every evaluation
// failure is an *EvalError whose Err is, or wraps, one of these, so test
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

	// ErrInvalidJSON reports GetJSON input that is not exactly one valid
	// JSON value (RFC 8259) or that contains invalid UTF-8. The wrapping
	// error's message gives the byte offset of the problem.
	ErrInvalidJSON = errors.New("jsonpointer: invalid JSON document")

	// ErrDuplicateKey reports, from GetJSON, an object on the evaluated
	// path that has the selected member name more than once, names being
	// compared after unescaping ("a" and "a" are the same name).
	// RFC 8259 leaves the meaning of such an object undefined, so GetJSON
	// refuses to pick one. Repeats of other names are not checked.
	ErrDuplicateKey = errors.New("jsonpointer: duplicate object member")

	// ErrTooLarge reports GetJSON input nested deeper than MaxDepth.
	ErrTooLarge = errors.New("jsonpointer: document too large")
)

// MaxDepth is the deepest nesting of arrays and objects GetJSON reads,
// counting the outermost container as depth 1. It matches
// encoding/jsonpatch's DefaultMaxDepth.
const MaxDepth = 1000

// SyntaxError reports a malformed pointer or token. It is a plain value
// holding no reference to the input.
type SyntaxError struct {
	// Offset is the byte offset, from 0, of the problem in the string
	// given to Parse, ParseFragment, Unescape or UnmarshalText (for
	// ParseFragment, in the fragment including its "#").
	Offset int
	// Msg describes the problem, such as `"~" not followed by "0" or
	// "1"` or `pointer does not start with "/"`.
	Msg string
}

// Error returns "jsonpointer: offset N: msg", for example
// `jsonpointer: offset 3: "~" not followed by "0" or "1"`.
func (e *SyntaxError) Error() string {
	return "jsonpointer: offset " + strconv.Itoa(e.Offset) + ": " + e.Msg
}

// EvalError reports a pointer that could not be evaluated against a
// document. It is a plain value holding no reference to the document.
type EvalError struct {
	// Pointer is the pointer being evaluated, in its JSON string form.
	Pointer string
	// TokenIndex is the position, from 0, in the pointer's tokens of the
	// token that failed. For ErrInvalidJSON and ErrTooLarge from GetJSON
	// it is -1, since no token is at fault.
	TokenIndex int
	// Err is ErrNotFound, ErrInvalidIndex, ErrNotContainer,
	// ErrUnsupportedType, ErrInvalidJSON, ErrDuplicateKey or ErrTooLarge,
	// possibly wrapped with detail.
	Err error
}

// Error returns "jsonpointer: <pointer>: <reason>", for example
// `jsonpointer: /a/b: token 1 "b": jsonpointer: value not found`.
func (e *EvalError) Error() string { return "jsonpointer: " + e.Pointer + ": " + e.Err.Error() }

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
func ParseFragment(s string) (Pointer, error) {
	return Pointer{}, errUnimplemented
}

// Escape returns token with each "~" written as "~0" and each "/" as
// "~1", the form a token takes after a "/" in a pointer's string form.
func Escape(token string) string {
	panic("unimplemented")
}

// Unescape decodes "~1" to "/" and "~0" to "~" in one escaped token. It
// returns a *SyntaxError if a "~" is not followed by "0" or "1". A "/"
// in token is kept as is (Parse splits on "/" before unescaping).
func Unescape(token string) (string, error) {
	return "", errUnimplemented
}

// ParseIndex parses an array index token (RFC 6901 section 4): "0", or a
// digit 1-9 followed by decimal digits.
//
// It returns an error wrapping ErrInvalidIndex for any other spelling,
// including "-", a sign, a leading zero, an exponent and the empty
// token. A well-formed index too large for an int returns an error
// wrapping ErrNotFound, because no array can have that element.
func ParseIndex(token string) (int, error) {
	return 0, errUnimplemented
}

// String returns the pointer's JSON string form, such as "/a~1b/0". The
// whole-document pointer is "". Parse(p.String()) is Equal to p, and for
// every string s that Parse accepts, the result's String() is s.
func (p Pointer) String() string {
	panic("unimplemented")
}

// Fragment returns the pointer's URI fragment form: "#" followed by the
// JSON string form with every byte that RFC 3986 does not allow in a
// fragment percent-encoded (non-ASCII is always encoded), such as
// "#/c%25d". The whole-document pointer is "#".
func (p Pointer) Fragment() string {
	panic("unimplemented")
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
func (p Pointer) Parent() Pointer {
	panic("unimplemented")
}

// Last returns the last token of p, or "" for the whole-document pointer;
// use IsRoot to tell that apart from a last token that is "".
func (p Pointer) Last() string {
	panic("unimplemented")
}

// Append returns a new pointer: p followed by the given unescaped tokens.
// It does not modify p.
func (p Pointer) Append(tokens ...string) Pointer {
	panic("unimplemented")
}

// AppendIndex returns a new pointer: p followed by the decimal array
// index i. It panics if i is negative.
func (p Pointer) AppendIndex(i int) Pointer {
	panic("unimplemented")
}

// Equal reports whether p and q have the same tokens.
func (p Pointer) Equal(q Pointer) bool {
	panic("unimplemented")
}

// HasPrefix reports whether q's tokens are a prefix of p's, so that p
// names q's target or a value inside it. Every pointer has the
// whole-document pointer as a prefix, and every pointer is a prefix of
// itself. The comparison is by whole tokens: "/ab" does not have "/a" as
// a prefix.
func (p Pointer) HasPrefix(q Pointer) bool {
	panic("unimplemented")
}

// MarshalText returns the JSON string form, so a Pointer field encodes
// as a JSON string with encoding/json. It never fails.
func (p Pointer) MarshalText() ([]byte, error) {
	return nil, errUnimplemented
}

// UnmarshalText parses b as Parse does and stores the result in *p. On
// error *p is unchanged. It does not retain b.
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
func (p Pointer) Get(doc any) (any, error) {
	return nil, errUnimplemented
}

// GetJSON evaluates p against the JSON text data and returns the bytes of
// the value it points at, without surrounding white space. The result is
// a subslice of data (it aliases data; copy it before changing data).
// The whole-document pointer returns all of data minus surrounding white
// space.
//
// GetJSON first checks that data is exactly one valid JSON value in
// valid UTF-8, nested at most MaxDepth deep, and returns an *EvalError
// (TokenIndex -1) wrapping ErrInvalidJSON or ErrTooLarge otherwise. It
// then reads the containers on the path, skipping other values without
// decoding them. Member names are compared after unescaping; a lone
// UTF-16 surrogate escape in a name decodes to U+FFFD, as in
// encoding/json. Besides Get's errors other than ErrUnsupportedType, it
// returns an *EvalError wrapping ErrDuplicateKey if an object on the path
// has the selected name more than once.
//
// GetJSON does not modify or retain data and takes time linear in
// len(data).
func (p Pointer) GetJSON(data []byte) ([]byte, error) {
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
