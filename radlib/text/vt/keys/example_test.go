package keys_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/text/vt/keys"
)

// Encode Ctrl+C and a plain letter as a terminal sends them.
func Example() {
	fmt.Printf("%q\n", keys.EncodeRune('c', keys.Mods{Ctrl: true}))
	fmt.Printf("%q\n", keys.EncodeRune('x', keys.Mods{Alt: true}))
	// Output:
	// "\x03"
	// "\x1bx"
}
