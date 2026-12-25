package keys_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/text/vt/keys"
)

// What a terminal sends for Ctrl+C, Alt+X and the up arrow.
func Example() {
	var modes keys.Modes // from vt.Modes.Keys
	fmt.Printf("%q\n", keys.Encode(keys.USKey(keys.KeyC, keys.Mods{Ctrl: true}), modes))
	fmt.Printf("%q\n", keys.Encode(keys.USKey(keys.KeyX, keys.Mods{Alt: true}), modes))
	fmt.Printf("%q\n", keys.Encode(keys.Key{Code: keys.KeyUp}, modes))
	// Output:
	// "\x03"
	// "\x1bx"
	// "\x1b[A"
}
