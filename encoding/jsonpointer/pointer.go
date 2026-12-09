package jsonpointer

import (
	"errors"
	"strconv"
)

// errUnimplemented is returned by the sketch's stubs.
var errUnimplemented = errors.New("jsonpointer: unimplemented")

// Errors reported by evaluation. Every evaluation failure is an
// *EvalError whose Err is, or wraps, one of these, so both errors.Is and
// errors.As work.
var (
	// ErrNotFound reports an object member that does not exist, an array
	// index at or past the end of the array, or the token "-", which
	// names the element after the last and so never exists.
	ErrNotFound = errors.New("jsonpointer: value not found")

	// ErrInvalidIndex reports a token applied to an array that is not a
	// valid array index: not all decimal digits, a leading zero ("01"),
	// a sign ("-1", "+1"), an exponent ("1e0") or an empty token. It does
	// not wrap ErrNotFound: RFC 6901 section 4 makes it an error
	// condition of its own.
	ErrInvalidIndex = errors.New("jsonpointer: invalid array index")

	// ErrNotContainer reports a token applied to a string, number,
	// boolean or null. It does not wrap ErrNotFound.
	ErrNotContainer = errors.New("jsonpointer: value is not an object or array")

	// ErrUnsupportedType reports a Go value in the path that is not one
	// of the types encoding/json decodes into an any: map[string]any,
	// []any, string, float64, json.Number, bool or nil. A NaN or infinite
	// float64 is also unsupported.
	ErrUnsupportedType = errors.New("jsonpointer: unsupported Go type in document")

	// ErrInvalidJSON reports GetJSON input that is not a single valid
	// JSON value (RFC 8259) or that contains invalid UTF-8.
	ErrInvalidJSON = errors.New("jsonpointer: invalid JSON document")

	// ErrDuplicateKey reports, from GetJSON, an object on the evaluated
	// path that has the selected member name more than once. RFC 8259
	// leaves the meaning of such an object undefined, so GetJSON refuses
	// to pick one. Duplicates of other names are not checked.
	ErrDuplicateKey = errors.New("jsonpointer: duplicate object member")
)

// SyntaxError reports a malformed pointer or token.
type SyntaxError struct {
	// Offset is the byte offset of the problem in the string given to
	// Parse, ParseFragment or Unescape (for ParseFragment, in the
	// fragment including its "#").
	Offset int
	// Msg describes the problem, such as `"~" not followed by "0" or
	// "1"` or "pointer does not start with \"/\"".
	Msg string
}

// Error returns the error message.
func (e *SyntaxError) Error() string {
	return "jsonpointer: offset " + strconv.Itoa(e.Offset) + ": " + e.Msg
}

// EvalError reports a pointer that could not be evaluated against a
// document.
type EvalError struct {
	// Pointer is the pointer being evaluated, in its JSON string form.
	Pointer string
	// Token is the index in Pointer.Tokens of the token that failed.
	Token int
	// Err is ErrNotFound, ErrInvalidIndex, ErrNotContainer,
	// ErrUnsupportedType or ErrDuplicateKey, possibly wrapped with
	// detail.
	Err error
}

// Error returns the error message, which names the pointer, the failing
// token and the reason, such as
// `jsonpointer: /a/b: token 1 "b": value not found`.
func (e *EvalError) Error() string { return "jsonpointer: " + e.Pointer + ": " + e.Err.Error() }

// Unwrap returns Err.
func (e *EvalError) Unwrap() error { return e.Err }

// Pointer is a parsed JSON Pointer: a list of unescaped reference tokens.
//
// The zero Pointer is the whole-document pointer "" and is ready to use.
// A Pointer is immutable: methods that derive a new pointer copy the
// tokens, so a Pointer may be shared and used concurrently. Pointers are
// not comparable with ==; use Equal.
type Pointer struct {
	tokens []string
}

// New returns the pointer with the given unescaped reference tokens. It
// copies tokens. New() is the whole-document pointer. Any string is a
// valid token, including "" and "-".
func New(tokens ...string) Pointer {
	return Pointer{tokens: append([]string(nil), tokens...)}
}

// Parse parses the JSON string form of a pointer (RFC 6901 section 3):
// either "" or a sequence of "/" followed by a token, with "~1" decoded
// to "/" and "~0" to "~". It returns a *SyntaxError if s is not empty and
// does not start with "/", if a "~" is not followed by "0" or "1", or if
// s is not valid UTF-8. Parse does not check array indices; they are
// checked when the pointer is evaluated.
func Parse(s string) (Pointer, error) {
	return Pointer{}, errUnimplemented
}

// MustParse is like Parse but panics if s is not a valid pointer. It is
// meant for pointers written as literals.
func MustParse(s string) Pointer {
	p, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return p
}

// ParseFragment parses the URI fragment identifier form of a pointer
// (RFC 6901 section 6): "#" followed by the percent-encoded UTF-8 of the
// JSON string form, as in "#/c%25d". It percent-decodes the fragment,
// then parses the result as Parse does. It returns a *SyntaxError if s
// does not start with "#", has a malformed percent escape, decodes to
// invalid UTF-8, or contains a character not allowed in a URI fragment
// (RFC 3986 section 3.5) other than in a percent escape.
//
// To evaluate the fragment of a net/url URL, pass "#" + u.EscapedFragment();
// u.Fragment is already decoded and loses the difference between "/" and
// "%2F" (which is the same pointer here, but not for every caller).
func ParseFragment(s string) (Pointer, error) {
	return Pointer{}, errUnimplemented
}

// Escape returns token with "~" written as "~0" and "/" as "~1", ready to
// follow a "/" in a pointer's string form.
func Escape(token string) string {
	panic("unimplemented")
}

// Unescape decodes "~1" to "/" and "~0" to "~" in an escaped token. It
// returns a *SyntaxError if a "~" is not followed by "0" or "1". It does
// not reject "/"; Parse splits on "/" before unescaping.
func Unescape(token string) (string, error) {
	return "", errUnimplemented
}

// ParseIndex parses an array index token (RFC 6901 section 4): "0", or a
// nonzero decimal digit followed by decimal digits. It returns an error
// wrapping ErrInvalidIndex for anything else, including "-", a sign, a
// leading zero, an exponent, an empty token, and a value that does not
// fit in an int.
func ParseIndex(token string) (int, error) {
	return 0, errUnimplemented
}

// String returns the pointer's JSON string form, such as "/a~1b/0". The
// whole-document pointer is "".
func (p Pointer) String() string {
	panic("unimplemented")
}

// Fragment returns the pointer's URI fragment form, such as "#/a~1b/0":
// "#" followed by the JSON string form with every byte outside RFC 3986's
// fragment characters percent-encoded. The whole-document pointer is "#".
func (p Pointer) Fragment() string {
	panic("unimplemented")
}

// Tokens returns a copy of the pointer's unescaped reference tokens. It
// returns nil for the whole-document pointer.
func (p Pointer) Tokens() []string { return append([]string(nil), p.tokens...) }

// Len returns the number of reference tokens.
func (p Pointer) Len() int { return len(p.tokens) }

// Token returns the i'th unescaped reference token. It panics if i is out
// of range.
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

// Append returns p followed by the given unescaped tokens. It does not
// modify p.
func (p Pointer) Append(tokens ...string) Pointer {
	panic("unimplemented")
}

// AppendIndex returns p followed by the decimal array index i. It panics
// if i is negative.
func (p Pointer) AppendIndex(i int) Pointer {
	panic("unimplemented")
}

// Equal reports whether p and q have the same tokens.
func (p Pointer) Equal(q Pointer) bool {
	panic("unimplemented")
}

// HasPrefix reports whether q's tokens are a prefix of p's, so that p
// points at q's target or inside it. Every pointer has the
// whole-document pointer as a prefix, and every pointer is a prefix of
// itself.
func (p Pointer) HasPrefix(q Pointer) bool {
	panic("unimplemented")
}

// MarshalText returns the JSON string form, so a Pointer encodes as a
// JSON string in encoding/json.
func (p Pointer) MarshalText() ([]byte, error) {
	return nil, errUnimplemented
}

// UnmarshalText parses the JSON string form as Parse does.
func (p *Pointer) UnmarshalText(b []byte) error {
	return errUnimplemented
}

// Get evaluates p against doc (RFC 6901 section 4) and returns the value
// it points at. doc is a tree of the types encoding/json decodes into an
// any; see the package doc. The whole-document pointer returns doc
// itself.
//
// Get returns an *EvalError wrapping ErrNotFound for a missing member, an
// array index at or past the end, or "-"; ErrInvalidIndex for a token on
// an array that is not a valid index; ErrNotContainer for a token on a
// scalar; and ErrUnsupportedType for any other Go type met on the path.
// The returned value aliases doc: changing a returned map or slice
// changes doc. Get does not modify doc.
func (p Pointer) Get(doc any) (any, error) {
	return nil, errUnimplemented
}

// GetJSON evaluates p against the JSON text data and returns the bytes of
// the value it points at, without leading or trailing white space. The
// result aliases data. The whole-document pointer returns data with
// surrounding white space removed.
//
// GetJSON first checks that data is one valid JSON value in valid UTF-8
// and returns an error wrapping ErrInvalidJSON otherwise. It then reads
// only the containers on the path, skipping other values without
// decoding them. Besides the errors Get returns, it returns an *EvalError
// wrapping ErrDuplicateKey if an object on the path has the selected
// member name more than once. It never returns ErrUnsupportedType.
func (p Pointer) GetJSON(data []byte) ([]byte, error) {
	return nil, errUnimplemented
}

// Get parses pointer with Parse and evaluates it against doc with
// Pointer.Get.
func Get(doc any, pointer string) (any, error) {
	p, err := Parse(pointer)
	if err != nil {
		return nil, err
	}
	return p.Get(doc)
}
