package keys_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/text/vt/keys"
)

// Encode Ctrl+C and a plain letter as a terminal sends them.
func Example() {
	fmt.Printf("%q\n", keys.EncodeRune('c', true, false))
	fmt.Printf("%q\n", keys.EncodeRune('x', false, true))
	// Output:
	// "\x03"
	// "\x1bx"
}
