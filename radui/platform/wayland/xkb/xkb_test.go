package xkb

import (
	"os"
	"testing"
)

func load(t *testing.T, name string) *Keymap {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	km, err := Parse(string(data))
	if err != nil {
		t.Fatal(err)
	}
	return km
}

// evdev codes
const (
	kQ    = 16
	kY    = 21
	kA    = 30
	kOne  = 2
	kSemi = 39
	kE    = 18
	kBrL  = 26
)

func check(t *testing.T, km *Keymap, key, group, mods uint32, want rune) {
	t.Helper()
	sym, _ := km.Lookup(key, group, mods)
	if got := Rune(sym); got != want {
		t.Errorf("key %d group %d mods %#x: got %q, want %q", key, group, mods, got, want)
	}
}

func TestUSAndGerman(t *testing.T) {
	km := load(t, "us-de.xkb")
	check(t, km, kA, 0, 0, 'a')
	check(t, km, kA, 0, ModShift, 'A')
	check(t, km, kA, 0, ModLock, 'A')
	check(t, km, kA, 0, ModLock|ModShift, 'a')
	check(t, km, kOne, 0, ModShift, '!')
	check(t, km, kOne, 0, ModLock, '1') // caps doesn't shift digits
	check(t, km, kY, 0, 0, 'y')
	// German layout is group 2: Y and Z swap, [ is ü, AltGr+Q is @, AltGr+E is €.
	check(t, km, kY, 1, 0, 'z')
	check(t, km, kBrL, 1, 0, 'ü')
	check(t, km, kBrL, 1, ModShift, 'Ü')
	// AltGr sets LevelThree, which is Mod5 in libxkbcommon, though the
	// same key is Alt (Mod1) in group 1 (#415). Alt held with it is no
	// part of it.
	check(t, km, kQ, 1, ModMod5, '@')
	check(t, km, kE, 1, ModMod5, '€')
	check(t, km, kQ, 1, ModMod1|ModMod5, '@')
	if _, consumed := km.Lookup(kQ, 1, ModMod1|ModMod5); consumed != ModShift|ModLock|ModMod5 {
		t.Errorf("AltGr+Q consumes %#x, want Shift, Lock and Mod5", consumed)
	}
	if _, consumed := km.Lookup(kA, 0, ModControl); consumed&ModControl != 0 {
		t.Error("Ctrl consumed by Ctrl+A")
	}
}

func TestFrench(t *testing.T) {
	km := load(t, "fr.xkb")
	check(t, km, kQ, 0, 0, 'a') // AZERTY
	check(t, km, kA, 0, 0, 'q')
	check(t, km, kOne, 0, 0, '&')
	check(t, km, kOne, 0, ModShift, '1')
}

func TestRussian(t *testing.T) {
	km := load(t, "us-ru.xkb")
	check(t, km, kQ, 1, 0, 'й')
	check(t, km, kQ, 1, ModShift, 'Й')
	check(t, km, kQ, 0, 0, 'q')
}

// A keymap like the one virtual keyboards (wtype, remote desktop) upload.
func TestVirtualKeyboardKeymap(t *testing.T) {
	km := load(t, "virtual.xkb")
	check(t, km, 1, 0, 0, 'e')
	check(t, km, 2, 0, 0, 'é')
	check(t, km, 3, 0, 0, '世')
}

// The keymap KWin sends for a plain US layout.
func TestKWinKeymap(t *testing.T) {
	km := load(t, "kwin-us.xkb")
	check(t, km, kA, 0, 0, 'a')
	check(t, km, kA, 0, ModShift, 'A')
	check(t, km, kOne, 0, ModShift, '!')
}

// A key with only a second group: the first is empty. Looking it up in the
// first group used to index an empty slice and panic (found by FuzzParse in
// CI). The second group still works and the first gives nothing.
func TestKeyWithOnlyALaterGroup(t *testing.T) {
	km, err := Parse(`xkb_keymap {
		xkb_keycodes { <AC01> = 38; };
		xkb_symbols { key <AC01> { symbols[Group2] = [ a, A ] }; };
	};`)
	if err != nil {
		t.Fatal(err)
	}
	for g := uint32(0); g < 4; g += 2 {
		for _, mods := range []uint32{0, ModShift} {
			if sym, consumed := km.Lookup(kA, g, mods); sym != 0 || consumed != 0 {
				t.Errorf("group %d mods %#x: got %#x/%#x, want nothing", g, mods, sym, consumed)
			}
		}
	}
	check(t, km, kA, 1, 0, 'a')
	check(t, km, kA, 1, ModShift, 'A')
	check(t, km, kA, 3, ModShift, 'A') // groups wrap
}

// A group index past XKB's four groups is skipped. It used to size the
// key's slices, so a 150-byte keymap could cost gigabytes (#155).
func TestParseGroupIndexBounded(t *testing.T) {
	km, err := Parse(`xkb_keymap { xkb_keycodes { <A> = 38; }; xkb_symbols {
		key <A> { symbols[Group1] = [ a ], symbols[Group4] = [ d ],
			symbols[Group1000000] = [ z ], type[Group1000001] = "X",
			symbols[Group5] = [ e ] }; }; };`)
	if err != nil {
		t.Fatal(err)
	}
	k := km.keys[38]
	if k == nil {
		t.Fatal("key <A> missing")
	}
	if len(k.groups) != maxGroups || len(k.typeNames) > maxGroups {
		t.Fatalf("groups %d, type names %d; want %d and at most %d",
			len(k.groups), len(k.typeNames), maxGroups, maxGroups)
	}
	for g, want := range []uint32{'a', 'a', 'a', 'd'} { // empty groups fall back to Group1
		if sym, _ := km.Lookup(30, uint32(g), 0); sym != want {
			t.Errorf("group %d: sym %#x, want %#x", g+1, sym, want)
		}
	}
}

// The group comes straight from wl_keyboard.modifiers. One of 2^31 or more
// was a negative int on 32-bit platforms, and Lookup panicked (#156).
func TestLookupHugeGroup(t *testing.T) {
	km, err := Parse(`xkb_keymap { xkb_keycodes { <A> = 38; }; xkb_symbols {
		key <A> { symbols[Group1] = [ a ], symbols[Group2] = [ b ], symbols[Group3] = [ c ] }; }; };`)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		group uint32
		want  uint32
	}{{0x80000000, 'c'}, {0xffffffff, 'a'}, {0x80000001, 'a'}, {4, 'b'}} {
		if sym, _ := km.Lookup(30, c.group, 0); sym != c.want {
			t.Errorf("group %#x: sym %#x, want %#x", c.group, sym, c.want)
		}
	}
}
