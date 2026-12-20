package jsonpatch_test

import (
	"encoding/json"
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/internal/sketch/encoding/jsonpatch"
	"git.radon.win/radon/radgo/radlib/internal/sketch/encoding/jsonpointer"
)

// The sketch's examples are compiled, not run: the functions are not
// implemented yet. Each ends with the output it will print, as a comment
// that becomes its "// Output:" block once the package is implemented.

func ExampleApplyJSON() {
	doc := []byte(`{"name": "radlib", "version": 3, "big": 12345678901234567890, "tags": ["go"]}`)
	patch := []byte(`[
		{"op": "test", "path": "/version", "value": 3.0},
		{"op": "replace", "path": "/version", "value": 4},
		{"op": "add", "path": "/tags/-", "value": "json"}
	]`)
	out, err := jsonpatch.ApplyJSON(doc, patch, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(string(out))
	// Expected output once implemented:
	// {"name":"radlib","version":4,"big":12345678901234567890,"tags":["go","json"]}
}

func ExampleApplyJSON_testFailed() {
	doc := []byte(`{"version": 5}`)
	patch := []byte(`[{"op": "test", "path": "/version", "value": 3}, {"op": "remove", "path": "/version"}]`)
	_, err := jsonpatch.ApplyJSON(doc, patch, nil)
	var oe *jsonpatch.OperationError
	if errors.As(err, &oe) {
		fmt.Println(oe.Index, errors.Is(err, jsonpatch.ErrTestFailed))
	}
	fmt.Println(err)
	// Expected output once implemented:
	// 0 true
	// jsonpatch: operation 0 (test /version): jsonpatch: test failed
}

func ExamplePatch_Apply() {
	var doc any
	if err := json.Unmarshal([]byte(`{"a": {"b": 1}, "list": ["x", "y", "z"]}`), &doc); err != nil {
		fmt.Println(err)
		return
	}
	p := jsonpatch.Patch{
		{Op: jsonpatch.OpMove, From: jsonpointer.MustParse("/list/0"), Path: jsonpointer.MustParse("/list/2")},
		{Op: jsonpatch.OpCopy, From: jsonpointer.MustParse("/a"), Path: jsonpointer.MustParse("/c")},
		{Op: jsonpatch.OpTest, Path: jsonpointer.MustParse("/c/b"), Value: 1}, // an int is a number
	}
	out, err := p.Apply(doc, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	b, _ := json.Marshal(out)
	fmt.Println(string(b))

	// A failing operation leaves doc unchanged and returns no result.
	_, err = jsonpatch.Patch{{Op: jsonpatch.OpRemove, Path: jsonpointer.MustParse("/a/x")}}.Apply(doc, nil)
	fmt.Println(errors.Is(err, jsonpointer.ErrNotFound))
	// Expected output once implemented:
	// {"a":{"b":1},"c":{"b":1},"list":["y","z","x"]}
	// true
}

func ExampleDecodePatch() {
	opt := &jsonpatch.Options{MaxOperations: 100, UseNumber: true}
	_, err := jsonpatch.DecodePatch([]byte(`[{"op": "remove", "op": "add", "path": "/a"}]`), opt)
	fmt.Println(errors.Is(err, jsonpatch.ErrDuplicateKey))

	_, err = jsonpatch.DecodePatch([]byte(`[{"op": "move", "from": "/a", "path": "/a/b"}]`), opt)
	fmt.Println(errors.Is(err, jsonpatch.ErrInvalidPatch))

	p, err := jsonpatch.DecodePatch([]byte(`[{"op": "add", "path": "/n", "value": 1e400, "from": 5}]`), opt)
	fmt.Println(len(p), err)
	// Expected output once implemented:
	// true
	// true
	// 1 <nil>
}

func ExampleMergePatchJSON() {
	doc := []byte(`{"title": "Goodbye!", "author": {"givenName": "John", "familyName": "Doe"}, "tags": ["example", "sample"]}`)
	patch := []byte(`{"title": "Hello!", "author": {"familyName": null}, "tags": ["example"], "phone": "+01"}`)
	out, err := jsonpatch.MergePatchJSON(doc, patch, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(string(out))
	// Expected output once implemented:
	// {"title":"Hello!","author":{"givenName":"John"},"tags":["example"],"phone":"+01"}
}

func ExampleCreateMergePatchJSON() {
	p, err := jsonpatch.CreateMergePatchJSON([]byte(`{"a": 1, "b": 2}`), []byte(`{"c": 3, "a": 1.0}`), nil)
	fmt.Println(string(p), err)

	_, err = jsonpatch.CreateMergePatchJSON([]byte(`{"a": 1}`), []byte(`{"a": {"b": null}}`), nil)
	fmt.Println(errors.Is(err, jsonpatch.ErrNotRepresentable))
	// Expected output once implemented:
	// {"c":3,"b":null} <nil>
	// true
}

func ExampleEqual() {
	eq, _ := jsonpatch.Equal(json.Number("1e0"), json.Number("1.0"), nil)
	fmt.Println(eq)
	eq, _ = jsonpatch.Equal(json.Number("9007199254740993"), json.Number("9007199254740992"), nil)
	fmt.Println(eq)
	eq, _ = jsonpatch.Equal(json.Number("9007199254740993"), 9007199254740992.0, nil) // rounded to float64
	fmt.Println(eq)
	// Expected output once implemented:
	// true
	// false
	// true
}

func ExampleDiffJSON() {
	p, err := jsonpatch.DiffJSON([]byte(`{"a": [1, 2, 3], "b": "x"}`), []byte(`{"a": [1, 3], "b": "y"}`), nil)
	fmt.Println(string(p), err)
	// Expected output once implemented:
	// [{"op":"remove","path":"/a/1"},{"op":"replace","path":"/b","value":"y"}] <nil>
}
