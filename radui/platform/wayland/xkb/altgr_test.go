package xkb

import "testing"

// TestToUpperGeorgian: Caps Lock leaves Georgian letters alone (#415).
func TestToUpperGeorgian(t *testing.T) {
	if got := ToUpper(0x010010e5); got != 0x010010e5 {
		t.Errorf("ToUpper(U+10E5) = %#x", got)
	}
}

// TestTypePerGroup: a type given for one group is not the other groups'
// type, one without a group is every group's.
func TestTypePerGroup(t *testing.T) {
	keymap := func(typ string) *Keymap {
		km, err := Parse(`xkb_keymap {
xkb_keycodes { <AD05> = 28; };
xkb_types {
	virtual_modifiers LevelThree=Mod5;
	type "FOUR_LEVEL" { modifiers= Shift+LevelThree; map[Shift]= 2; map[LevelThree]= 3; map[Shift+LevelThree]= 4; };
};
xkb_symbols {
	key <AD05> { ` + typ + `= "FOUR_LEVEL", symbols[Group1]= [ U0942, U090A, NoSymbol, NoSymbol ], symbols[Group2]= [ t, T ] };
};
};`)
		if err != nil {
			t.Fatal(err)
		}
		return km
	}
	for _, c := range []struct {
		typ      string
		consumed uint32
		want     uint32
	}{
		{"type[Group1]", ModShift | ModLock, 'T'}, // t, T is ALPHABETIC by itself, as in libxkbcommon
		{"type", ModShift | ModMod5, 0},
	} {
		sym, consumed := keymap(c.typ).Lookup(20, 1, ModShift|ModMod5)
		if consumed != c.consumed || c.want != 0 && sym != c.want {
			t.Errorf("%s: %#x, consumed %#x; want %#x, consumed %#x", c.typ, sym, consumed, c.want, c.consumed)
		}
	}
}
