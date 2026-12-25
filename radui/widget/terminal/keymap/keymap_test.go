package keymap

import (
	"runtime"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/vt/keys"
	"git.radon.win/radon/radgo/radui/window"
)

func TestCode(t *testing.T) {
	seen := map[keys.Code]window.Key{}
	for k := window.KeyUnknown + 1; k <= window.KeyRightSuper; k++ {
		c := Code(k)
		if c == 0 {
			t.Errorf("window key %v has no code", k)
		}
		if old, twice := seen[c]; twice {
			t.Errorf("%v and %v are both key %d", old, k, c)
		}
		seen[c] = k
	}
	for k := range window.Key(26) {
		if r := keys.USRune(Code(window.KeyA + k)); r != 'a'+rune(k) {
			t.Errorf("%v types %q", window.KeyA+k, r)
		}
	}
	if c := Code(window.KeyUnknown); c != 0 {
		t.Errorf("KeyUnknown is key %d", c)
	}
	if c := Code(window.KeyRightSuper + 1000); c != 0 {
		t.Errorf("a key that does not exist is key %d", c)
	}
}

func TestKey(t *testing.T) {
	shift, num := window.ModShift, window.ModNumLock
	for _, c := range []struct {
		name  string
		e     window.KeyEvent
		key   keys.Code
		mods  keys.Mods
		onMac bool // the same there, where the keypad always types
	}{
		{"a letter", window.KeyEvent{Key: window.KeyC, Mods: window.ModCtrl}, keys.KeyC, keys.Mods{Ctrl: true}, true},
		{"7 with Num Lock", window.KeyEvent{Key: window.KeyKP7, Mods: num}, keys.KeyKP7, keys.Mods{Num: true}, true},
		{"7", window.KeyEvent{Key: window.KeyKP7}, keys.KeyKPHome, keys.Mods{}, false},
		{"5", window.KeyEvent{Key: window.KeyKP5}, keys.KeyKPBegin, keys.Mods{}, false},
		{"5 with Num Lock and Shift", window.KeyEvent{Key: window.KeyKP5, Mods: num | shift}, keys.KeyKPBegin, keys.Mods{Num: true}, false},
		{"1 with Shift", window.KeyEvent{Key: window.KeyKP1, Mods: shift}, keys.KeyKPEnd, keys.Mods{Shift: true}, false},
		{"a decimal key that types", window.KeyEvent{Key: window.KeyKPDecimal, Layout: window.KeyLayout{Position: window.KeyKPDecimal, Typed: ','}}, keys.KeyKPDecimal, keys.Mods{}, true},
		{"Enter", window.KeyEvent{Key: window.KeyKPEnter}, keys.KeyKPEnter, keys.Mods{}, true},
	} {
		if runtime.GOOS == "darwin" && !c.onMac {
			continue
		}
		c.e.Pressed = true
		if k := Key(c.e); k.Code != c.key || k.Mods != c.mods || k.Event != keys.Press {
			t.Errorf("%s: %+v, want %d with %+v", c.name, k, c.key, c.mods)
		}
	}
}

func TestKeyLayout(t *testing.T) {
	e := window.KeyEvent{Key: window.KeyQ, Pressed: true, Repeat: true, Mods: window.ModCtrl | window.ModAlt | window.ModSuper,
		Layout: window.KeyLayout{Position: window.KeyA, Plain: 'q', Shifted: 'Q', Typed: '@', Consumed: window.ModCtrl | window.ModAlt}}
	want := keys.Key{Code: keys.KeyQ, Position: keys.KeyA, Plain: 'q', Shifted: 'Q', Typed: '@',
		Mods: keys.Mods{Ctrl: true, Alt: true, Super: true}, Used: keys.Mods{Ctrl: true, Alt: true}, Event: keys.Repeat}
	if k := Key(e); k != want {
		t.Errorf("%+v, want %+v", k, want)
	}
	e = window.KeyEvent{Key: window.KeyLeft, Pressed: true, Mods: window.ModAlt}
	if k := Key(e); k.Used != (keys.Mods{}) {
		t.Errorf("Alt used up by an arrow")
	}
	// Option+E on a Mac is a dead key.
	dead := window.KeyEvent{Key: window.KeyE, Pressed: true, Mods: window.ModAlt, Layout: window.KeyLayout{Position: window.KeyE, Plain: 'e', Shifted: 'E'}}
	if k := Key(dead); !k.Dead || k.Used != (keys.Mods{Alt: runtime.GOOS == "darwin"}) {
		t.Errorf("a dead key: %+v", k)
	}
	if k := Key(window.KeyEvent{Key: window.KeyE, Layout: dead.Layout}); k.Dead {
		t.Error("a release is a dead key")
	}
	if k := Key(window.KeyEvent{Key: window.KeyE, Pressed: true, Mods: window.ModAlt}); k.Used.Alt != (runtime.GOOS == "darwin") {
		t.Errorf("Alt used up without a layout: %v", k.Used.Alt)
	}
	// An Option that is Alt (window.Window.SetOptionAsAlt) is not used up.
	alt := window.KeyEvent{Key: window.KeyE, Pressed: true, Mods: window.ModAlt, Layout: window.KeyLayout{Position: window.KeyE, Plain: 'e', Shifted: 'E', Typed: 'e'}}
	if k := Key(alt); k.Used != (keys.Mods{}) {
		t.Errorf("Option as Alt: used up %+v", k.Used)
	}
	e.Pressed = false
	if k := Key(e); k != (keys.Key{Code: keys.KeyLeft, Mods: keys.Mods{Alt: true}, Event: keys.Release}) {
		t.Errorf("a release: %+v", k)
	}
	if k := Nav(window.KeyEvent{Key: window.KeyKP0, Mods: window.ModNumLock | window.ModShift}); k != (keys.Key{Code: keys.KeyKPInsert, Mods: keys.Mods{Num: true}, Event: keys.Release}) {
		t.Errorf("Nav: %+v", k)
	}
}
