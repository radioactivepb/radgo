package xkb

import (
	"fmt"
	"testing"
)

// #212: a "key.field = v;" default in xkb_symbols was read as a key named "." whose
// body ran into the next real key, so that key was lost. The same happened to
// the type after a "type.field = v;" default in xkb_types. The compat
// section already skips such defaults (peekAt(1) != ".").
func TestKeyTypeDefaultsSkipped(t *testing.T) {
	const tmpl = `xkb_keymap {
xkb_keycodes "k" { <AD01> = 24; <AD02> = 25; };
xkb_types "t" {
  %s
  type "TWO" { modifiers = Shift; map[Shift] = Level2; };
};
xkb_symbols "s" {
  %s
  key <AD01> { type= "TWO", [ q, Q ] };
  key <AD02> { type= "TWO", [ w, W ] };
};
};`
	look := func(typeDef, keyDef string) (uint32, uint32) {
		km, err := Parse(fmt.Sprintf(tmpl, typeDef, keyDef))
		if err != nil {
			t.Fatal(err)
		}
		q, _ := km.Lookup(16, 0, ModShift)
		w, _ := km.Lookup(17, 0, ModShift)
		return q, w
	}
	if q, w := look("", ""); q != 'Q' || w != 'W' {
		t.Fatalf("without defaults: %#x %#x", q, w)
	}
	if q, w := look("", `key.repeat = True;`); q != 'Q' || w != 'W' {
		t.Errorf("after key.repeat default: Shift+q=%#x Shift+w=%#x, want 'Q' 'W'", q, w)
	}
	if q, w := look(`type.modifiers = None;`, ""); q != 'Q' || w != 'W' {
		t.Errorf("after type.* default: Shift+q=%#x Shift+w=%#x, want 'Q' 'W'", q, w)
	}
}
