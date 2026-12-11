// Package jsonpointer parses, formats and evaluates JSON Pointers
// (RFC 6901): strings such as "/users/0/name" that name one value inside
// a JSON document.
//
// EXPERIMENTAL, WORK IN PROGRESS: this package is an API sketch. Its
// functions are unimplemented: they panic or return an "unimplemented"
// error (see Status below). Do not use it yet.
//
// # When to use it
//
// Use it to address a value in a JSON document by path: to read one
// value out of a decoded document (Pointer.Get) or out of JSON text
// without decoding the rest (Pointer.GetJSON), to resolve "$ref":
// "#/definitions/x" style references (ParseFragment), or to report where
// in a document something is (Pointer.String). Package
// encoding/jsonpatch uses it for the paths of JSON Patch operations.
//
// When not to use it:
//
//   - To change a document: this package only reads. Use
//     encoding/jsonpatch (JSON Patch and JSON Merge Patch), or
//     encoding/jsonc to edit JSON text while keeping its comments and
//     layout.
//   - To query with wildcards, filters or recursive descent: that is
//     JSONPath (RFC 9535), which this package does not implement.
//     Relative JSON Pointers ("1/name") are not supported either.
//   - To address fields of Go structs: there is no reflection here.
//     Decode into an any first (or marshal the struct and use GetJSON),
//     or simply use the struct's fields.
//
// # Quick start
//
//	var doc any
//	if err := json.Unmarshal([]byte(`{"users": [{"name": "Ann"}]}`), &doc); err != nil {
//		return err
//	}
//	p, err := jsonpointer.Parse("/users/0/name")
//	if err != nil {
//		return err // *jsonpointer.SyntaxError: not a valid pointer
//	}
//	name, err := p.Get(doc)
//	switch {
//	case errors.Is(err, jsonpointer.ErrNotFound):
//		// no such member or element
//	case err != nil:
//		return err // *jsonpointer.EvalError
//	}
//	fmt.Println(name) // Ann
//
// # Pointers
//
// A Pointer is an immutable list of reference tokens, stored unescaped.
// Parse reads the JSON string form, in which "~1" stands for "/" and
// "~0" for "~" ("/a~1b" is the one token "a/b"); ParseFragment reads the
// URI fragment form ("#/a~1b", percent-encoded, RFC 6901 section 6);
// String and Fragment write them back; New builds a pointer from
// unescaped tokens. Escape and Unescape convert one token. The zero
// Pointer is the whole-document pointer "", which names the document
// itself; "/" is different: it names the member "" of the top object.
//
// # Evaluation
//
// Pointer.Get walks a decoded document: the map[string]any, []any,
// string, float64 or json.Number, bool and nil values that encoding/json
// produces when decoding into an any, with or without
// Decoder.UseNumber (Go integer kinds and float32 are also accepted as
// numbers). Any other Go type where a token must be applied is an error
// wrapping ErrUnsupportedType. Pointer.GetJSON walks JSON text and
// returns the selected value's bytes, aliasing the input; it is bounded
// by Options (nil means safe defaults: 32 MiB, nesting 1000) and rejects
// an object that repeats the selected member name.
//
// Object members are matched by exact name, with no Unicode
// normalisation. Array elements are matched by index tokens written
// exactly as RFC 6901 section 4 says: "0" or digits without a leading
// zero; "01", "-1", "+1" and "1e0" are ErrInvalidIndex. The token "-"
// means "after the last element": it is accepted by Parse (JSON Patch
// uses it to append) but never names an existing value, so evaluating it
// is ErrNotFound, as is an index at or past the end.
//
// # Errors
//
// Malformed pointers and unreadable JSON text are *SyntaxError values
// with a byte offset. Evaluation failures are *EvalError values naming
// the failing token and wrapping ErrNotFound, ErrInvalidIndex,
// ErrNotContainer (a token applied to a scalar) or ErrUnsupportedType.
// GetJSON's limits are *LimitError values wrapping ErrTooLarge.
//
// # Concurrency and cost
//
// Pointer values may be shared freely and used from many goroutines;
// the package keeps no state. Get and GetJSON only read their inputs.
// Parse, Get and GetJSON take time linear in the size of their inputs.
//
// # Status
//
// Experimental: API sketch only. See DESIGN.md. No stub silently does
// nothing:
//
//   - Panic with "jsonpointer: unimplemented" (no error result): Escape,
//     Pointer.String, Pointer.Fragment, Pointer.Parent, Pointer.Last,
//     Pointer.Append, Pointer.AppendIndex, Pointer.Equal and
//     Pointer.HasPrefix. MustParse panics with the error from Parse.
//   - Return an error matching errors.ErrUnsupported: Parse,
//     ParseFragment, Unescape, ParseIndex, Get, Pointer.Get,
//     Pointer.GetJSON, Pointer.MarshalText and Pointer.UnmarshalText.
//   - EvalError.Error returns the fixed text "jsonpointer: evaluation
//     error (message not implemented)" instead of the planned message.
//   - Implemented: New, Pointer.Tokens, Pointer.Len, Pointer.Token,
//     Pointer.IsRoot, EvalError.Unwrap and the LimitError and SyntaxError
//     methods.
//
// Conformance is planned against the RFC 6901 section 5 examples and the
// pointer cases of json-patch/json-patch-tests.
package jsonpointer
