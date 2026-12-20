package xkb_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
)

// A keyboard with two layouts (groups) puts different characters on the
// same key. The compositor sends the active group with each key event.
func ExampleKeymap_Lookup() {
	km, err := xkb.Parse(`xkb_keymap {
xkb_keycodes "k" { <AC01> = 38; };
xkb_types "t" {
	type "TWO_LEVEL" { modifiers = Shift; map[Shift] = 2; };
};
xkb_symbols "s" {
	key <AC01> { type = "TWO_LEVEL", symbols[Group1] = [ a, A ], symbols[Group2] = [ b, B ] };
};
};`)
	if err != nil {
		panic(err)
	}
	const keyA = 30 // evdev code of the A key
	for group := uint32(0); group < 2; group++ {
		sym, _ := km.Lookup(keyA, group, 0)
		fmt.Printf("group %d: %q\n", group+1, xkb.Rune(sym))
	}
	// Output:
	// group 1: 'a'
	// group 2: 'b'
}
