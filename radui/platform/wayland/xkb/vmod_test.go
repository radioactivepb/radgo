package xkb

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
)

// junkVMods is a keymap declaring n junk virtual modifiers, with key <A>
// (evdev kQ) of type "T", whose level 2 needs virtual modifier vm.
func junkVMods(n int, vm string) string {
	var b strings.Builder
	b.WriteString("xkb_keymap { xkb_keycodes { <A> = 24; }; xkb_types { virtual_modifiers ")
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, "Junk%d", i)
	}
	fmt.Fprintf(&b, "; type \"T\" { modifiers = %s; map[%s] = Level2; }; };", vm, vm)
	b.WriteString(" xkb_symbols { key <A> { type = \"T\", [ a, b ] }; }; };")
	return b.String()
}

// Radui-go issue #175: the virtual modifier table was package-global, so
// one keymap naming 24 virtual modifiers left no bit for LevelThree in
// every later keymap, and AltGr symbols were typed with no modifier.
func TestVModTablePerParse(t *testing.T) {
	if _, err := Parse(junkVMods(24, "Junk0")); err != nil {
		t.Fatal(err)
	}
	km := load(t, "us-de.xkb")
	check(t, km, kQ, 1, 0, 'q')
	check(t, km, kQ, 1, ModShift, 'Q')
	check(t, km, kQ, 1, ModMod1|ModMod5, '@')
}

// Radui-go issue #175: a name past the 24th in one keymap gets no bit;
// a type entry using it must not then match with no modifier held.
func TestVModOverflowEntryDropped(t *testing.T) {
	km, err := Parse(junkVMods(25, "Junk24"))
	if err != nil {
		t.Fatal(err)
	}
	check(t, km, kQ, 0, 0, 'a')
}

// Radui-go issue #175: Parse is safe for concurrent use (run with -race).
func TestParseConcurrent(t *testing.T) {
	data, err := os.ReadFile("testdata/us-de.xkb")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			km, err := Parse(strings.ReplaceAll(text, "LevelThree", fmt.Sprintf("LvlX%d", i)))
			if err != nil {
				t.Error(err)
				return
			}
			if sym, _ := km.Lookup(kQ, 1, 0); Rune(sym) != 'q' {
				t.Errorf("goroutine %d: group 2 Q = %q, want 'q'", i, Rune(sym))
			}
		}(i)
	}
	wg.Wait()
}
