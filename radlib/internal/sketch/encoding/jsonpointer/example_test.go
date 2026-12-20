package jsonpointer_test

import (
	"encoding/json"
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/internal/sketch/encoding/jsonpointer"
)

// The sketch's examples are compiled, not run: the functions are not
// implemented yet. Each ends with the output it will print, as a comment
// that becomes its "// Output:" block once the package is implemented.

func Example() {
	var doc any
	if err := json.Unmarshal([]byte(`{"foo": ["bar", "baz"], "a/b": 1, "m~n": 8}`), &doc); err != nil {
		fmt.Println(err)
		return
	}
	for _, s := range []string{"/foo/0", "/a~1b", "/m~0n", "/foo/2", "/foo/01", "/foo/-", "/a~1b/x"} {
		v, err := jsonpointer.Get(doc, s)
		switch {
		case errors.Is(err, jsonpointer.ErrNotFound):
			fmt.Println(s, "not found")
		case errors.Is(err, jsonpointer.ErrInvalidIndex):
			fmt.Println(s, "invalid index")
		case errors.Is(err, jsonpointer.ErrNotContainer):
			fmt.Println(s, "not a container")
		case err != nil:
			fmt.Println(s, err)
		default:
			fmt.Println(s, v)
		}
	}
	// Expected output once implemented:
	// /foo/0 bar
	// /a~1b 1
	// /m~0n 8
	// /foo/2 not found
	// /foo/01 invalid index
	// /foo/- not found
	// /a~1b/x not a container
}

func ExampleParseFragment() {
	p, err := jsonpointer.ParseFragment("#/c%25d")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%q %q %q\n", p.Token(0), p.String(), p.Fragment())
	// Expected output once implemented:
	// "c%d" "/c%d" "#/c%25d"
}

func ExampleParse_error() {
	_, err := jsonpointer.Parse("/a~2")
	var se *jsonpointer.SyntaxError
	if errors.As(err, &se) {
		fmt.Println("offset", se.Offset)
	}
	fmt.Println(err)
	// Expected output once implemented:
	// offset 2
	// jsonpointer: line 1, column 3: "~" not followed by "0" or "1"
}

func ExamplePointer_GetJSON() {
	data := []byte(`{"big": 123456789012345678901234567890, "x": [1, {"y": "z"}]}`)
	raw, err := jsonpointer.MustParse("/big").GetJSON(data, nil)
	fmt.Println(string(raw), err)

	_, err = jsonpointer.MustParse("/a").GetJSON([]byte(`{"a": 1, "a": 2}`), nil)
	fmt.Println(errors.Is(err, jsonpointer.ErrDuplicateKey))
	// Expected output once implemented:
	// 123456789012345678901234567890 <nil>
	// true
}

func ExamplePointer_Append() {
	p := jsonpointer.MustParse("/paths").Append("/users/{id}", "get")
	fmt.Println(p.String(), p.Len(), jsonpointer.Escape("m~n"))
	fmt.Println(p.HasPrefix(jsonpointer.MustParse("/paths")), p.Parent().String())
	// Expected output once implemented:
	// /paths/~1users~1{id}/get 3 m~0n
	// true /paths/~1users~1{id}
}
