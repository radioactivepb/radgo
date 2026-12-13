package xkb_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/platform/wayland/xkb"
)

// A compositor sends the keymap as text when the keyboard appears. Parse it
// once, then turn each key event's evdev code, the layout group and the
// modifier mask (from wl_keyboard.modifiers) into a keysym.
func Example() {
	km, err := xkb.Parse(`xkb_keymap {
xkb_keycodes "k" { <AC01> = 38; };
xkb_types "t" {
	type "TWO_LEVEL" { modifiers = Shift; map[Shift] = 2; };
};
xkb_symbols "s" {
	key <AC01> { type = "TWO_LEVEL", symbols[Group1] = [ a, A ] };
};
};`)
	if err != nil {
		panic(err)
	}
	const keyA = 30 // evdev code for the A key; the keymap's code is 30+8
	for _, mods := range []uint32{0, xkb.ModShift} {
		sym, _ := km.Lookup(keyA, 0, mods)
		fmt.Printf("%q\n", xkb.Rune(sym))
	}
	// Output:
	// 'a'
	// 'A'
}
