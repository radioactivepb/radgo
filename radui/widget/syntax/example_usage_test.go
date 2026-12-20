package syntax_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/widget/syntax"
)

// HasScope tells whether a byte offset is inside a given kind of token, so
// a spell checker or an auto-formatter can skip comments in Go code.
func ExampleHighlighter_HasScope() {
	h := syntax.New(grammars.Grammar("go"), themes.LightPlus())
	h.ResetText("x := 1 // old\n")
	fmt.Println(h.HasScope(0, 0, "comment"), h.HasScope(0, 10, "comment"))
	// Output: false true
}
