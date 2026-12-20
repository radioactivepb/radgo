package xkb

import (
	"fmt"
	"testing"
)

// #207: an "interpret.field = v;" default statement must not swallow the
// next "interpret SYM {...}" block, whose virtualModifier was then lost.
func TestInterpretDefaultStatement(t *testing.T) {
	const tmpl = `xkb_keymap {
xkb_keycodes "k" { <AD01> = 24; <LVL3> = 92; };
xkb_types "t" {
  virtual_modifiers LevelThree;
  type "T3" { modifiers = LevelThree; map[LevelThree] = Level2; };
};
xkb_compatibility "c" {
  virtual_modifiers LevelThree;
  %s
  interpret ISO_Level3_Shift+AnyOf(all) { virtualModifier= LevelThree; action= SetMods(modifiers=LevelThree); };
};
xkb_symbols "s" {
  key <AD01> { type= "T3", symbols[Group1]= [ q, at ] };
  key <LVL3> { [ ISO_Level3_Shift ] };
  modifier_map Mod3 { <LVL3> };
};
};`
	look := func(defaults string) uint32 {
		km, err := Parse(fmt.Sprintf(tmpl, defaults))
		if err != nil {
			t.Fatal(err)
		}
		sym, _ := km.Lookup(16, 0, ModMod3)
		return sym
	}
	if got := look(""); got != '@' {
		t.Fatalf("without defaults: got %#x, want '@'", got)
	}
	if got := look("interpret.useModMapMods= AnyLevel;\n  interpret.repeat= False;"); got != '@' {
		t.Errorf("with interpret.* defaults before it: Mod3+q gives %#x, want '@' (0x40)", got)
	}
}
