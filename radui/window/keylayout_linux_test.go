//go:build linux

package window

import (
	"os"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
)

// TestWaylandKeyLayout is the table of #277: what a terminal needs to know
// of a key on layouts other than US.
func TestWaylandKeyLayout(t *testing.T) {
	const (
		shift, ctrl, alt, num, altgr, lock = xkb.ModShift, xkb.ModControl, xkb.ModMod1, xkb.ModMod2, xkb.ModMod5, xkb.ModLock
	)
	for _, c := range []struct {
		name, layout string
		group        uint32
		code, mods   uint32
		want         KeyLayout
	}{
		{"French, Alt+à", "fr", 0, 11, alt, KeyLayout{Key0, 'à', '0', 'à', 0}},
		{"French, Alt+Shift+7", "fr", 0, 8, alt | shift, KeyLayout{Key7, 'è', '7', '7', ModShift}},
		{"French, AltGr+0", "fr", 0, 11, altgr, KeyLayout{Key0, 'à', '0', '@', 0}},
		{"French, Alt+AltGr+0", "fr", 0, 11, alt | altgr, KeyLayout{Key0, 'à', '0', '@', 0}},
		{"Russian, Alt+c", "us_ru", 1, 46, alt, KeyLayout{KeyC, 'с', 'С', 'с', 0}},
		{"Russian, Ctrl+c", "us_ru", 1, 46, ctrl, KeyLayout{KeyC, 'с', 'С', 'с', 0}},
		{"German, Ctrl+Shift+7", "de", 0, 8, ctrl | shift, KeyLayout{Key7, '7', '/', '/', ModShift}},
		{"German, Ctrl+ü", "de", 0, 26, ctrl, KeyLayout{KeyLeftBracket, 'ü', 'Ü', 'ü', 0}},
		{"German, Caps Lock, ü", "de", 0, 26, lock, KeyLayout{KeyLeftBracket, 'ü', 'Ü', 'Ü', ModCapsLock}},
		{"German, dead acute", "de", 0, 13, 0, KeyLayout{KeyEqual, 0, 0, 0, 0}},
		{"US, Shift+Home", "us", 0, 102, shift, KeyLayout{KeyHome, 0, 0, 0, 0}},
		{"US, Return", "us", 0, 28, 0, KeyLayout{Position: KeyEnter}},
		{"US, keypad 7", "us", 0, 71, num, KeyLayout{KeyKP7, '7', 0, '7', ModNumLock}},
		{"US, keypad 7 with Shift", "us", 0, 71, num | shift, KeyLayout{KeyKP7, '7', 0, 0, ModShift}},
		{"US, keypad 7 without Num Lock", "us", 0, 71, 0, KeyLayout{Position: KeyKP7}},
		{"US, Ctrl+keypad plus", "us", 0, 78, ctrl, KeyLayout{KeyKPAdd, '+', '+', '+', 0}},
	} {
		src, err := os.ReadFile("../platform/wayland/xkb/testdata/golden/" + c.layout + ".xkb")
		if err != nil {
			t.Fatal(err)
		}
		km, err := xkb.Parse(string(src))
		if err != nil {
			t.Fatal(err)
		}
		app := &App{}
		b := &wlBackend{app: app, keymap: km, xmods: c.mods, xgroup: c.group}
		for _, m := range []struct {
			x uint32
			m Mods
		}{{shift, ModShift}, {ctrl, ModCtrl}, {alt, ModAlt}, {num, ModNumLock}, {lock, ModCapsLock}} {
			if c.mods&m.x != 0 {
				b.mods |= m.m
			}
		}
		ww := &wlWindow{w: &Window{app: app}, b: b}
		b.keyEvent(ww, c.code+8, true, false)
		b.keyEvent(ww, c.code+8, false, false)
		var got []KeyLayout
		for _, e := range app.queue {
			if e, ok := e.(KeyEvent); ok {
				got = append(got, e.Layout)
			}
		}
		up := c.want
		up.Typed, up.Consumed = 0, 0
		if len(got) != 2 || got[0] != c.want || got[1] != up {
			t.Errorf("%s: %+v, want %+v and its release", c.name, got, c.want)
		}
	}
}
