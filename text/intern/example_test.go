package intern_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/text/intern"
)

// Atoms turn repeated strings (tag names, scope names, keys) into small
// integers that compare and hash cheaply.
func Example() {
	t := intern.NewTable("div", "span", "p") // fixed atoms, known up front
	div := t.Lookup("div")
	custom := t.Intern("my-widget")
	fmt.Println(div == t.Intern("div"), t.IsFixed(div), t.IsFixed(custom))
	fmt.Println(t.String(custom), t.Lookup("never-seen") == 0, t.Len())
	// Output:
	// true true false
	// my-widget true 4
}
