// Package jsonpointer parses, formats and evaluates JSON Pointers
// (RFC 6901).
//
// A Pointer is an immutable list of reference tokens. Parse reads the JSON
// string form ("/a~1b/0"), ParseFragment the URI fragment form
// ("#/a~1b/0", RFC 6901 section 6), and String and Fragment write them
// back. Escape and Unescape apply the "~0" and "~1" escapes to a single
// token. The zero Pointer is the whole-document pointer "".
//
// Pointer.Get evaluates a pointer against a decoded JSON value: the tree
// of map[string]any, []any, string, float64 or json.Number, bool and nil
// that encoding/json produces with or without Decoder.UseNumber. Any other
// Go type in the path is an error wrapping ErrUnsupportedType; the package
// does not use reflection on structs, and a json.RawMessage inside a tree
// is not decoded. GetJSON evaluates a pointer against encoded JSON text
// without decoding the whole document and returns the selected value's
// bytes, which alias the input.
//
// Array index tokens follow RFC 6901 section 4 strictly: decimal digits
// with no sign, no leading zeros (except "0" itself) and no exponent. The
// token "-" names the element after the last one; it is accepted by Parse
// but never selects a value, so Get reports it as ErrNotFound. Object
// member names are compared code point by code point with no Unicode
// normalisation.
//
//	p, err := jsonpointer.Parse("/users/0/name")
//	if err != nil {
//		return err
//	}
//	var doc any
//	if err := json.Unmarshal(data, &doc); err != nil {
//		return err
//	}
//	name, err := p.Get(doc) // errors.Is(err, jsonpointer.ErrNotFound) if absent
//
// Package encoding/jsonpatch builds JSON Patch (RFC 6902) and JSON Merge
// Patch (RFC 7396) on top of this package. Mutation lives there; this
// package only reads.
//
// Parse, Get and GetJSON take time linear in the size of their inputs and
// need no limits of their own; GetJSON relies on encoding/json's nesting
// limit (10000) for hostile documents. Callers reading untrusted input
// should bound its size.
//
// # Status
//
// Experimental: API sketch only; every function panics or returns an
// error wrapping errUnimplemented. See DESIGN.md. Conformance is planned
// against the RFC 6901 section 5 examples and the pointer cases of
// json-patch/json-patch-tests.
//
// Pointer values and the package functions are safe for concurrent use.
package jsonpointer
