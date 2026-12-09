package jsonpointer_test

import (
	"encoding/json"
	"errors"
	"fmt"

	"git.radon.win/radon/radlib-go/encoding/jsonpointer"
)

// The sketch's examples have no Output lines yet; they show intended use
// and are compiled, not run.

func ExamplePointer_Get() {
	var doc any
	if err := json.Unmarshal([]byte(`{"foo": ["bar", "baz"], "a/b": 1}`), &doc); err != nil {
		panic(err)
	}
	p := jsonpointer.MustParse("/foo/0")
	v, err := p.Get(doc)
	fmt.Println(v, err) // bar <nil>

	_, err = jsonpointer.MustParse("/foo/2").Get(doc)
	fmt.Println(errors.Is(err, jsonpointer.ErrNotFound)) // true

	_, err = jsonpointer.MustParse("/foo/01").Get(doc)
	fmt.Println(errors.Is(err, jsonpointer.ErrInvalidIndex)) // true

	v, _ = jsonpointer.New("a/b").Get(doc)
	fmt.Println(v) // 1
}

func ExampleParseFragment() {
	p, err := jsonpointer.ParseFragment("#/c%25d")
	if err != nil {
		panic(err)
	}
	fmt.Printf("%q %q %q\n", p.Token(0), p.String(), p.Fragment()) // "c%d" "/c%d" "#/c%25d"
}

func ExamplePointer_GetJSON() {
	data := []byte(`{"big": 123456789012345678901234567890, "x": [1, {"y": "z"}]}`)
	raw, err := jsonpointer.MustParse("/big").GetJSON(data)
	fmt.Println(string(raw), err) // 123456789012345678901234567890 <nil>
}

func ExampleEscape() {
	p := jsonpointer.MustParse("/paths").Append("/users/{id}", "get")
	fmt.Println(p.String(), jsonpointer.Escape("m~n")) // /paths/~1users~1{id}/get m~0n
}
