//go:build linux

package window

import (
	"os"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
)

// TestNonLatinKeys: keys with letters of another script have the Key of
// their place, so shortcuts work (#388).
func TestNonLatinKeys(t *testing.T) {
	src, err := os.ReadFile("../platform/wayland/xkb/testdata/golden/us_ru.xkb")
	if err != nil {
		t.Fatal(err)
	}
	km, err := xkb.Parse(string(src))
	if err != nil {
		t.Fatal(err)
	}
	app := &App{}
	b := &wlBackend{app: app, keymap: km, xgroup: 1, xmods: xkb.ModControl, mods: ModCtrl}
	ww := &wlWindow{w: &Window{app: app}, b: b}
	b.keyEvent(ww, 46+8, true, false) // Ctrl and Cyrillic es
	if ev := app.queue[0].(KeyEvent); !MustParseShortcut("Ctrl+C").Match(ev) {
		t.Errorf("Ctrl+C with the Russian layout is %+v", ev)
	}
	for _, c := range []struct {
		sym, code uint32
		want      Key
	}{
		{0x6c2, 51, KeyComma},    // Cyrillic be, on the comma key
		{0x7f3, 31, KeyS},        // Greek sigma
		{0x5c7, 35, KeyH},        // Arabic alef
		{0x01000661, 2, Key1},    // Arabic-Indic digit one
		{0xfc, 26, KeyUnknown},   // u with diaeresis is a Latin letter
		{0xdf, 12, KeyUnknown},   // and so is sharp s
		{0xb2, 41, KeyUnknown},   // superscript two is no digit
		{0xfe51, 13, KeyUnknown}, // a dead key
		{'q', 30, KeyQ},          // AZERTY
		{0x6c2, 86, KeyUnknown},  // no such key on a US keyboard
		{0xffb7, 71, KeyKP7},
	} {
		if got := linuxKey(c.sym, c.code); got != c.want {
			t.Errorf("keysym %#x, code %d: %v, want %v", c.sym, c.code, got, c.want)
		}
	}
}
