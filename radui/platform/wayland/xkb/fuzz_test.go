package xkb

import (
	"os"
	"testing"
)

// FuzzParse feeds random keymap text to Parse and looks up keys in the
// result. Seeds are the real keymaps in testdata.
func FuzzParse(f *testing.F) {
	ents, _ := os.ReadDir("testdata")
	for _, e := range ents {
		if data, err := os.ReadFile("testdata/" + e.Name()); err == nil {
			f.Add(string(data))
		}
	}
	f.Add("xkb_keymap { xkb_keycodes { <A> = 38; }; xkb_symbols { key <A> { [ a, A ] }; }; };")
	f.Add("xkb_keymap { xkb_types { type \"X\" { modifiers = Shift+Lock; map[Shift] = Level2; }; }; };")
	f.Fuzz(func(t *testing.T, text string) {
		km, err := Parse(text)
		if err != nil || km == nil {
			return
		}
		for key := uint32(0); key < 128; key += 7 {
			for _, mods := range []uint32{0, ModShift, ModLock, ModControl | ModMod1, ModMod5} {
				km.Lookup(key, key%4, mods)
			}
		}
	})
}

func FuzzKeysymFromName(f *testing.F) {
	for _, s := range []string{"a", "Return", "U20AC", "0x1008ff13", "dead_acute", "", "U", "0x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		Rune(KeysymFromName(name))
	})
}
