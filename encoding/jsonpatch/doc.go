// Package jsonpatch applies and creates JSON Patch documents (RFC 6902)
// and JSON Merge Patch documents (RFC 7396).
//
// A Patch is a list of Operations (add, remove, replace, move, copy,
// test) whose paths are jsonpointer.Pointers. DecodePatch reads one from
// JSON; Patch.Apply applies it to a decoded document (the map[string]any,
// []any, string, float64 or json.Number, bool and nil tree that
// encoding/json produces) and ApplyJSON to JSON text. MergePatch applies
// a merge patch and CreateMergePatch makes one from two documents. Diff
// makes a JSON Patch from two documents. Equal compares two documents by
// the rules of RFC 6902 section 4.6, which the test operation uses.
//
//	out, err := jsonpatch.ApplyJSON(doc, []byte(`[
//		{"op": "test", "path": "/version", "value": 3},
//		{"op": "replace", "path": "/version", "value": 4},
//		{"op": "add", "path": "/tags/-", "value": "new"}
//	]`), nil)
//
// # Atomicity
//
// Applying a patch is all or nothing (RFC 6902 section 5): Apply never
// modifies the document it is given, and on any error it returns a nil
// result. The result of a successful Apply shares no maps or slices with
// the input document or the patch, so either may be changed afterwards.
//
// # Numbers
//
// The test operation and Equal compare numbers by value: 1, 1.0, 1e0 and
// 10E-1 are equal, and so are 0 and -0. json.Number values are compared
// exactly as decimals, however long, so 9007199254740993 and
// 9007199254740992 differ even though both round to the same float64; a
// float64 is compared by its exact binary value. No comparison expands an
// exponent into digits, so "1e999999999" costs no more than "1". The JSON
// text forms (ApplyJSON, MergePatchJSON, CreateMergePatchJSON, DiffJSON)
// decode numbers as json.Number internally, so every number in the output
// is written exactly as it appeared in the input. For decoded documents,
// precision is whatever the caller's decoder kept: decode with
// Decoder.UseNumber, and DecodePatch with Options.UseNumber, to keep big
// numbers exact.
//
// # Duplicate member names
//
// RFC 8259 leaves objects with repeated member names undefined. The JSON
// text forms and DecodePatch reject them with an error wrapping
// ErrDuplicateKey, unless Options.AllowDuplicateKeys is set, in which case
// the last value wins (as in encoding/json) and the member keeps the
// position of its first occurrence. A decoded document cannot hold
// duplicates; whatever the caller's decoder did is final.
//
// # Member order
//
// The JSON text forms keep the order of object members in the input
// document; members that an operation adds go at the end of their object.
// Patch.Apply works on Go maps, which have no order.
//
// # Limits
//
// Everything that reads a document or patch is bounded by Options, whose
// zero values mean the DefaultMax constants, which are safe for untrusted
// input: the number of operations, the nesting depth, the number of nodes
// in any document (input, value or result; copy can double a document per
// operation), the size of JSON text input, and the total work of one call
// (nodes copied, compared or shifted in arrays). Going over a limit
// returns a *LimitError wrapping ErrTooLarge. A cyclic Go value (a map
// that contains itself) fails the depth limit.
//
// # Not supported
//
// Negative array indices, creating missing parents on add, and other
// extensions found in some JSON Patch libraries are not supported: they
// are errors, as RFC 6902 requires. Kubernetes strategic merge patch is
// out of scope. The output of the JSON text forms is compact, escapes no
// HTML characters and does not keep the input's white space or string
// escapes.
//
// # Status
//
// Experimental: API sketch only; every function panics or returns an
// error wrapping errUnimplemented. See DESIGN.md. Conformance is planned
// against json-patch/json-patch-tests (tests.json and spec_tests.json),
// the RFC 6902 appendix A and RFC 7396 appendix A examples.
//
// The package functions keep no state and are safe for concurrent use. A
// Patch may be applied by many goroutines at once as long as none
// modifies it.
package jsonpatch
