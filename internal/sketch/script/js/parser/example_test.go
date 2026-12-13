package parser_test

// Compile-checked now; the "// Output:" line is added when the parser is
// implemented, which turns this into a test.

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/internal/sketch/script/js/parser"
)

// ExampleParseScript reports a syntax error with its position.
func ExampleParseScript() {
	_, err := parser.ParseScript("let x = ;", parser.Options{Name: "bad.js"})
	var se *parser.SyntaxError
	if errors.As(err, &se) {
		fmt.Printf("%s:%d:%d\n", se.Name, se.Line, se.Column)
	}
	// Planned output:
	// bad.js:1:9
}
