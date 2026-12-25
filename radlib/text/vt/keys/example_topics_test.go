package keys_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/text/vt/keys"
)

// Arrow keys change with the terminal's application-cursor mode.
func ExampleEncode() {
	fmt.Printf("%q\n", keys.Encode(keys.Key{Code: keys.KeyUp}, keys.Modes{}))
	fmt.Printf("%q\n", keys.Encode(keys.Key{Code: keys.KeyUp}, keys.Modes{AppCursor: true}))
	fmt.Printf("%q\n", keys.Encode(keys.Key{Code: keys.KeyEnter}, keys.Modes{Newline: true}))
	// Output:
	// "\x1b[A"
	// "\x1bOA"
	// "\r\n"
}

// Mouse reports for a left click at zero-based cell (10, 5), as press and
// release in SGR format (cells are reported one-based).
func ExampleEncodeMouse() {
	fmt.Printf("%q\n", keys.EncodeMouse(keys.Mouse{Button: keys.MouseLeft, X: 10, Y: 5}, keys.FormatSGR))
	fmt.Printf("%q\n", keys.EncodeMouse(keys.Mouse{Button: keys.MouseLeft, X: 10, Y: 5, Release: true}, keys.FormatSGR))
	// Output:
	// "\x1b[<0;11;6M"
	// "\x1b[<0;11;6m"
}

// A key as the front end has it from its window, here "ü" on a German
// keyboard, first alone and then with Ctrl, for a program that uses the kitty
// keyboard protocol.
func ExampleKey() {
	modes := keys.Modes{KittyFlags: keys.KittyDisambiguate | keys.KittyAlternates}
	k := keys.Key{Position: keys.KeyLeftBracket, Plain: 'ü', Shifted: 'Ü', Typed: 'ü', Text: "ü"}
	fmt.Printf("%q\n", keys.Encode(k, modes))
	k.Mods.Ctrl, k.Text = true, ""
	fmt.Printf("%q\n", keys.Encode(k, modes))
	// Output:
	// "ü"
	// "\x1b[252::91;5u"
}
