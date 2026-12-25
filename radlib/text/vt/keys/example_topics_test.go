package keys_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/text/vt/keys"
)

// Arrow keys change with the terminal's application-cursor mode.
func ExampleEncode() {
	fmt.Printf("%q\n", keys.Encode(keys.KeyUp, keys.Mods{}, keys.Modes{}))
	fmt.Printf("%q\n", keys.Encode(keys.KeyUp, keys.Mods{}, keys.Modes{AppCursor: true}))
	fmt.Printf("%q\n", keys.Encode(keys.KeyEnter, keys.Mods{}, keys.Modes{Newline: true}))
	// Output:
	// "\x1b[A"
	// "\x1bOA"
	// "\r\n"
}

// Mouse reports for a left click at zero-based cell (10, 5), as press and
// release in SGR format (cells are reported one-based).
func ExampleEncodeMouse() {
	fmt.Printf("%q\n", keys.EncodeMouse(keys.MouseLeft, 10, 5, true, true))
	fmt.Printf("%q\n", keys.EncodeMouse(keys.MouseLeft, 10, 5, false, true))
	// Output:
	// "\x1b[<0;11;6M"
	// "\x1b[<0;11;6m"
}

// The kitty keyboard protocol, with the disambiguate flag.
func ExampleEncodeKitty() {
	k := keys.KittyKey(keys.KeyEscape, keys.Mods{})
	out, ok := keys.EncodeKitty(k, keys.KittyDisambiguate)
	fmt.Printf("%q %v\n", out, ok)
	// Output:
	// "\x1b[27u" true
}
