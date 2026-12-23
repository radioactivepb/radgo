package jsonc_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/encoding/jsonc"
)

// Settings mirrors a few VS Code settings.
type Settings struct {
	TabSize      int             `json:"editor.tabSize"`
	FormatOnSave bool            `json:"editor.formatOnSave"`
	Exclude      map[string]bool `json:"files.exclude"`
}

const settings = `{
	// Two spaces everywhere.
	"editor.tabSize": 2,
	/* Format on save, but not for
	   Markdown (set per language). */
	"editor.formatOnSave": true,
	"files.exclude": {
		"**/.git": true,
		"**/node_modules": true, // trailing comma next
	},
}
`

// Unmarshal a VS Code style settings file into a struct.
func Example() {
	var s Settings
	if err := jsonc.Unmarshal([]byte(settings), &s); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(s.TabSize, s.FormatOnSave, s.Exclude)
	// Output:
	// 2 true map[**/.git:true **/node_modules:true]
}

// Standardize keeps every byte offset, so encoding/json can be used
// directly and its error offsets still point into the original text.
func ExampleStandardize() {
	src := []byte(`{"a": 1, /* note */ "b": [true,],}`)
	out, err := jsonc.Standardize(src)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%q\n", out)
	fmt.Println(len(out) == len(src), json.Valid(out))
	// Output:
	// "{\"a\": 1,            \"b\": [true ] }"
	// true true
}

// Strict mode accepts exactly RFC 8259 JSON.
func ExampleOptions_strict() {
	opt := &jsonc.Options{Strict: true}
	fmt.Println(opt.Valid([]byte(`[1, 2]`)), opt.Valid([]byte(`[1, 2,]`)))
	// Output:
	// true false
}

// Errors carry a line and column.
func ExampleSyntaxError() {
	src := []byte("{\n  \"a\": 1,\n  \"a\": 2\n}")
	err := jsonc.Unmarshal(src, new(map[string]int))
	var se *jsonc.SyntaxError
	if errors.As(err, &se) {
		fmt.Println(se.Line, se.Column, errors.Is(err, jsonc.ErrDuplicateKey))
		fmt.Println(err)
	}
	// Output:
	// 3 3 true
	// jsonc: line 3, column 3: duplicate key "a" (first at line 2, column 3)
}

// A Decoder reads a sequence of values separated by comments.
func ExampleDecoder() {
	d := jsonc.NewDecoder(strings.NewReader(`
		// first
		{"n": 1}
		/* second */ {"n": 2}
	`), &jsonc.Options{DisallowUnknownFields: true})
	for d.More() {
		var v struct{ N int }
		if err := d.Decode(&v); err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(v.N)
	}
	// Output:
	// 1
	// 2
}

// Limits are reported as a *LimitError inside the *SyntaxError.
func ExampleLimitError() {
	opt := &jsonc.Options{MaxDepth: 2}
	err := opt.Unmarshal([]byte(`[[[1]]]`), new(any))
	var le *jsonc.LimitError
	if errors.As(err, &le) {
		fmt.Println(le.Limit, le.Max, errors.Is(err, jsonc.ErrTooLarge))
		fmt.Println(err)
	}
	// Output:
	// MaxDepth 2 true
	// jsonc: line 1, column 3: nesting deeper than MaxDepth (2 levels)
}
