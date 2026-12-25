//go:build darwin

package window

import (
	"testing"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestMacKeyLayout reads keys on the US layout (#277).
func TestMacKeyLayout(t *testing.T) {
	const a, e, seven, home, kp7 = 0x00, 0x0E, 0x1A, 0x73, 0x59
	type call struct {
		code uint16
		held Mods
		want KeyLayout
	}
	skip := false
	onMain(func() {
		if err := darwin.Load(); err != nil {
			t.Error(err)
			return
		}
		if l := macLayout(a, ModAlt, true); l.Typed != 'å' {
			t.Logf("Option+A is %+v", l)
			skip = true
			return
		}
		for _, c := range []call{
			{a, ModCtrl | ModShift, KeyLayout{KeyA, 'a', 'A', 'A', ModShift}},
			{a, ModAlt, KeyLayout{KeyA, 'a', 'A', 'å', ModAlt}},
			{a, ModSuper | ModCapsLock, KeyLayout{KeyA, 'a', 'A', 'A', ModCapsLock}},
			{e, ModAlt, KeyLayout{KeyE, 'e', 'E', 0, ModAlt}}, // the dead acute
			{seven, ModShift, KeyLayout{Key7, '7', '&', '&', ModShift}},
			{home, ModShift, KeyLayout{Position: KeyHome}},
			{kp7, 0, KeyLayout{KeyKP7, '7', '7', '7', 0}},
		} {
			if got := macLayout(c.code, c.held, true); got != c.want {
				t.Errorf("key %#x, %v: %+v, want %+v", c.code, c.held, got, c.want)
			}
		}
	})
	if skip {
		t.Skip("not the US layout, or none")
	}
}

// A "+" key, as on a German layout, is KeyEqual (#496); the Czech 1 key,
// which types "+" too, stays Key1.
func TestMacKeyPlus(t *testing.T) {
	if k := macKey(0x1E, "+"); k != KeyEqual {
		t.Errorf("the German + key is %v", k)
	}
	if k := macKey(0x12, "+"); k != Key1 {
		t.Errorf("the Czech 1 key is %v", k)
	}
}
