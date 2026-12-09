package jsonpatch_test

import (
	"encoding/json"
	"errors"
	"fmt"

	"git.radon.win/radon/radlib-go/encoding/jsonpatch"
	"git.radon.win/radon/radlib-go/encoding/jsonpointer"
)

// The sketch's examples have no Output lines yet; they show intended use
// and are compiled, not run.

func ExampleApplyJSON() {
	doc := []byte(`{"name": "radlib", "version": 3, "big": 12345678901234567890, "tags": ["go"]}`)
	patch := []byte(`[
		{"op": "test", "path": "/version", "value": 3.0},
		{"op": "replace", "path": "/version", "value": 4},
		{"op": "add", "path": "/tags/-", "value": "json"}
	]`)
	out, err := jsonpatch.ApplyJSON(doc, patch, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(out))
	// {"name":"radlib","version":4,"big":12345678901234567890,"tags":["go","json"]}
}

func ExamplePatch_Apply() {
	var doc any
	if err := json.Unmarshal([]byte(`{"a": {"b": 1}}`), &doc); err != nil {
		panic(err)
	}
	p := jsonpatch.Patch{
		{Op: jsonpatch.OpCopy, From: jsonpointer.MustParse("/a"), Path: jsonpointer.MustParse("/c")},
		{Op: jsonpatch.OpTest, Path: jsonpointer.MustParse("/c/b"), Value: 1}, // an int is converted
		{Op: jsonpatch.OpRemove, Path: jsonpointer.MustParse("/a/x")},
	}
	_, err := p.Apply(doc, nil)
	var oe *jsonpatch.OperationError
	if errors.As(err, &oe) && errors.Is(err, jsonpointer.ErrNotFound) {
		fmt.Println("operation", oe.Index, "failed; doc unchanged") // operation 2 failed; doc unchanged
	}
}

func ExampleDecodePatch() {
	opt := &jsonpatch.Options{MaxOperations: 100, UseNumber: true}
	_, err := jsonpatch.DecodePatch([]byte(`[{"op": "remove", "op": "add", "path": "/a"}]`), opt)
	fmt.Println(errors.Is(err, jsonpatch.ErrDuplicateKey)) // true
}

func ExampleMergePatchJSON() {
	doc := []byte(`{"title": "Goodbye!", "author": {"givenName": "John", "familyName": "Doe"}, "tags": ["example", "sample"]}`)
	patch := []byte(`{"title": "Hello!", "author": {"familyName": null}, "tags": ["example"]}`)
	out, err := jsonpatch.MergePatchJSON(doc, patch, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(out))
	// {"title":"Hello!","author":{"givenName":"John"},"tags":["example"]}
}

func ExampleCreateMergePatchJSON() {
	p, err := jsonpatch.CreateMergePatchJSON([]byte(`{"a": 1, "b": 2}`), []byte(`{"a": 1, "c": 3}`), nil)
	fmt.Println(string(p), err) // {"b":null,"c":3} <nil>

	_, err = jsonpatch.CreateMergePatchJSON([]byte(`{"a": 1}`), []byte(`{"a": null}`), nil)
	fmt.Println(errors.Is(err, jsonpatch.ErrNotRepresentable)) // true
}

func ExampleEqual() {
	eq, _ := jsonpatch.Equal(json.Number("1e0"), 1.0, nil)
	fmt.Println(eq) // true
	eq, _ = jsonpatch.Equal(json.Number("9007199254740993"), json.Number("9007199254740992"), nil)
	fmt.Println(eq) // false
}

func ExampleDiffJSON() {
	p, err := jsonpatch.DiffJSON([]byte(`{"a": [1, 2, 3], "b": "x"}`), []byte(`{"a": [1, 3], "b": "y"}`), nil)
	fmt.Println(string(p), err)
	// [{"op":"remove","path":"/a/1"},{"op":"replace","path":"/b","value":"y"}] <nil>
}
