package window

import "testing"

func TestNavKey(t *testing.T) {
	for k, want := range map[Key]Key{
		KeyKP0: KeyInsert, KeyKP1: KeyEnd, KeyKP2: KeyDown, KeyKP3: KeyPageDown, KeyKP4: KeyLeft,
		KeyKP5: KeyKP5, KeyKP6: KeyRight, KeyKP7: KeyHome, KeyKP8: KeyUp, KeyKP9: KeyPageUp,
		KeyKPDecimal: KeyDelete, KeyKPEnter: KeyKPEnter, KeyKPAdd: KeyKPAdd, Key7: Key7, KeyHome: KeyHome,
	} {
		e := KeyEvent{Key: k, Pressed: true}
		if got := e.navKey(false); got != want {
			t.Errorf("%v: %v, want %v", k, got, want)
		}
		if got := e.navKey(true); got != k {
			t.Errorf("%v on macOS: %v", k, got)
		}
	}
	known := KeyLayout{Position: KeyKP7}
	typed := KeyLayout{Position: KeyKP7, Typed: '7'}
	for _, c := range []struct {
		name    string
		mods    Mods
		release bool
		layout  KeyLayout
		nav     bool
	}{
		{"Num Lock off", 0, false, KeyLayout{}, true},
		{"Shift", ModShift, false, KeyLayout{}, true},
		{"Num Lock", ModNumLock, false, KeyLayout{}, false},
		{"Num Lock, Ctrl", ModNumLock | ModCtrl, false, KeyLayout{}, false},
		{"Num Lock, Shift", ModNumLock | ModShift, false, KeyLayout{}, true},
		{"layout, types nothing", 0, false, known, true},
		{"layout types with Num Lock off", 0, false, typed, false},
		{"layout types with Shift", ModNumLock | ModShift, false, typed, false},
		{"typed, position unknown", 0, false, KeyLayout{Typed: '7'}, false},
		{"release, Num Lock", ModNumLock, true, known, false},
		{"release, Num Lock off", 0, true, known, true},
	} {
		want := KeyKP7
		if c.nav {
			want = KeyHome
		}
		e := KeyEvent{Key: KeyKP7, Pressed: !c.release, Mods: c.mods, Layout: c.layout}
		if got := e.navKey(false); got != want {
			t.Errorf("%s: %v, want %v", c.name, got, want)
		}
	}
}
