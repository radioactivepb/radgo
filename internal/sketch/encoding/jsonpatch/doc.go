// Package jsonpatch changes JSON documents with JSON Patch (RFC 6902)
// and JSON Merge Patch (RFC 7396), and creates such patches from two
// versions of a document.
//
// EXPERIMENTAL, WORK IN PROGRESS: this package is an API sketch. Its
// functions are unimplemented: they panic or return an "unimplemented"
// error (see Status below). Do not use it yet.
//
// # When to use it
//
// Use it to apply a patch someone sent you (an HTTP PATCH request with
// media type application/json-patch+json or
// application/merge-patch+json, a config overlay), to describe the
// change between two documents as a patch, or to compare two JSON
// documents by value (Equal).
//
// Which kind of patch:
//
//   - JSON Patch (Patch, ApplyJSON, Diff) is a list of operations (add,
//     remove, replace, move, copy, test) on paths. It can do anything,
//     including insert into or remove from the middle of an array, set a
//     value to null, and check a value before changing it (test). Choose
//     it when changes must be exact or conditional.
//   - JSON Merge Patch (MergePatch, MergePatchJSON, CreateMergePatch) is
//     a partial document: its members replace the target's, and a null
//     member deletes one. It is simpler to write but cannot set a value
//     to null and replaces arrays whole. Choose it for "update these
//     fields" requests on object-shaped resources.
//
// When not to use it:
//
//   - To edit a JSON or JSONC file a person maintains, keeping its
//     comments, member order, white space and number spelling: use
//     encoding/jsonc. This package rewrites the document compactly.
//   - To update Go structs: decode the request into the struct with
//     encoding/json, or apply the patch to the JSON and decode the result.
//     This package does not use reflection.
//   - To read one value by path: use encoding/jsonpointer.
//   - Kubernetes strategic merge patch and non-standard JSON Patch
//     extensions (negative indices, creating missing parents) are not
//     supported; RFC 6902 makes them errors, and so does this package.
//
// # Quick start
//
//	doc := []byte(`{"name": "radlib", "version": 3, "tags": ["go"]}`)
//	patch := []byte(`[
//		{"op": "test", "path": "/version", "value": 3},
//		{"op": "replace", "path": "/version", "value": 4},
//		{"op": "add", "path": "/tags/-", "value": "json"}
//	]`)
//	out, err := jsonpatch.ApplyJSON(doc, patch, nil) // nil: safe default limits
//	if errors.Is(err, jsonpatch.ErrTestFailed) {
//		return err // version was not 3: nothing was changed
//	}
//	if err != nil {
//		return err
//	}
//	fmt.Println(string(out)) // {"name":"radlib","version":4,"tags":["go","json"]}
//
// For a merge patch, MergePatchJSON(doc, []byte(`{"version": 4}`), nil).
//
// # Documents
//
// Functions come in two forms. The JSON text forms (ApplyJSON,
// Patch.ApplyJSON, MergePatchJSON, CreateMergePatchJSON, DiffJSON) take
// and return []byte; they keep every number exactly as written and the
// order of object members, and are the right choice in most programs.
// The tree forms (Patch.Apply, MergePatch, CreateMergePatch, Diff,
// Equal) take documents already decoded by encoding/json into an any:
// map[string]any, []any, string, float64 or json.Number, bool and nil
// (Go integer kinds and float32 are accepted as numbers). Their precision
// is whatever the caller's decoder kept: decode with Decoder.UseNumber,
// and DecodePatch with Options.UseNumber, to keep large numbers exact.
// Paths are jsonpointer.Pointer values.
//
// # Atomicity
//
// Applying a patch is all or nothing (RFC 6902 section 5): the input is
// never modified, and on any error no result is returned. A result
// shares no maps or slices with the inputs, so either may be changed
// afterwards.
//
// # Numbers and equality
//
// The test operation and Equal compare numbers by value (RFC 6902
// section 4.6): 1, 1.0 and 1e0 are equal. json.Number values are
// compared exactly as decimals however long they are, without ever
// expanding an exponent; when one side is a float64 the other is rounded
// to float64 first. Strings compare by bytes, objects ignore member
// order.
//
// # Duplicate member names
//
// RFC 8259 leaves objects with a repeated member name undefined. All
// JSON text input rejects them (names compared after unescaping) with a
// *SyntaxError wrapping ErrDuplicateKey, unless
// Options.AllowDuplicateKeys is set, in which case the last value wins.
// An operation with two "op" or two "path" members is always invalid.
// Decoded documents cannot hold duplicates; whatever the caller's
// decoder did is final.
//
// # Limits
//
// Everything is bounded by Options: a nil *Options gives defaults that
// are safe for untrusted input (10000 operations, nesting 1000, 4 Mi
// values per document, 8 MiB per text input, 64 Mi work units per call;
// see the DefaultMax constants). Zero or negative fields also mean the
// defaults. Going over a limit returns a *LimitError wrapping
// ErrTooLarge; the node limit also stops patches that grow a document
// exponentially by copying it into itself.
//
// # Errors
//
// A failing operation is an *OperationError giving its index, wrapping
// ErrInvalidPatch, ErrTestFailed, a *LimitError or a
// *jsonpointer.EvalError (so errors.Is(err, jsonpointer.ErrNotFound)
// works). Unreadable JSON text is a *SyntaxError with line and column.
// CreateMergePatch reports ErrNotRepresentable for a change no merge
// patch can express.
//
// # Concurrency
//
// The package keeps no state; every function is safe for concurrent use.
// Functions only read their inputs, so one Patch or document may be used
// by many goroutines at once as long as none modifies it.
//
// # Status
//
// Experimental: API sketch only. See DESIGN.md. No stub silently does
// nothing: every function and method that does real work (DecodePatch,
// ApplyJSON, Equal, Diff, DiffJSON, MergePatch, MergePatchJSON,
// CreateMergePatch, CreateMergePatchJSON, and Patch.Apply,
// Patch.ApplyJSON, Patch.Validate, Patch.MarshalJSON and
// Patch.UnmarshalJSON) returns an error matching errors.ErrUnsupported;
// none panics. Only the error types' methods are implemented.
// Conformance is planned against json-patch/json-patch-tests (tests.json
// and spec_tests.json, vendored in testdata), the RFC 6902 appendix A and
// RFC 7396 appendix A examples. It will build on
// encoding/internal/jsonscan, shared with encoding/jsonc.
package jsonpatch
