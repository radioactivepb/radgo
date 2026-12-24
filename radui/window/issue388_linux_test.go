//go:build linux

package window

import (
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
)

// TestNonLatinKeys: keys with letters of another script have the Key of
// their place, so shortcuts work, in the Wayland backend (#388).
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
}

// testLayouts has what the keys type from evdev code 2 (1) to 13, 16 (Q)
// to 27, 30 (A) to 41 and 43 to 53 ("/"), one row each.
var testLayouts = map[string][4]string{
	"us": {"1234567890-=", "qwertyuiop[]", "asdfghjkl;'`", "\\zxcvbnm,./"},
	"fr": {"&é\"'(-è_çà)=", "azertyuiop\u0302$", "qsdfghjklmù²", "*wxcvbn,;:!"},
	"de": {"1234567890ß\u0301", "qwertzuiopü+", "asdfghjklöä\u0302", "#yxcvbnm,.-"},
	"dv": {"1234567890[]", "',.pyfgcrl/=", "aoeuidhtns-`", "\\;qjkxbmwvz"},
	"ru": {"1234567890-=", "йцукенгшщзхъ", "фывапролджэё", "\\ячсмитьбю."},
	"gr": {"1234567890-=", ";ςερτυθιοπ[]", "ασδφγηξκλ\u0301'`", "\\ζχψωβνμ,./"},
	"il": {"1234567890-=", "/'קראטוןםפ][", "שדגכעיחלךף,;", "\\זסבהנמצתץ."},
	"in": {"1234567890-ृ", "ौैाीूबहगदजड़", "ोे्िुपरकतचट\u0940", "ॉ\u0946ंमनवलस,.य"},
}

// TestNonLatinShortcuts: the Key of a key on a layout of another script is
// the one it has in the user's Latin layout, and the one of its place when
// there is no such layout (#388).
func TestNonLatinShortcuts(t *testing.T) {
	for _, c := range []struct {
		layouts string // the last one is in use
		code    uint32
		want    Key
	}{
		{"us,ru", 46, KeyC}, {"ru", 46, KeyC}, {"ru", 51, KeyComma}, {"ru", 53, KeyPeriod}, {"ru", 2, Key1},
		{"fr,ru", 30, KeyQ}, {"fr,ru", 16, KeyA}, {"fr,ru", 17, KeyZ}, {"fr,ru", 44, KeyW}, {"fr,ru", 50, KeyComma},
		{"de,ru", 21, KeyZ}, {"de,ru", 44, KeyY}, {"de,ru", 39, KeyUnknown}, // o with diaeresis
		{"dv,ru", 46, KeyJ}, {"dv,ru", 16, KeyApostrophe},
		{"il,de,ru", 21, KeyZ}, {"gr,ru", 16, KeyQ}, // the punctuation of a Hebrew or Greek layout is not taken
		{"in", 30, KeyA}, {"in", 31, KeyS}, {"in", 32, KeyD}, {"in", 33, KeyF}, {"in", 17, KeyW}, {"in", 44, KeyZ}, {"in", 45, KeyX},
		{"il", 16, KeyQ}, {"il", 17, KeyW}, {"il", 30, KeyA}, {"il", 51, KeyComma}, {"fr,il", 16, KeyA}, {"il", 12, KeyMinus},
		{"gr", 16, KeyQ}, {"gr", 17, KeyW}, {"us,gr", 16, KeyQ},
		{"fr", 50, KeyComma}, {"us,fr", 50, KeyComma}, {"ru,fr", 30, KeyQ}, {"fr", 3, KeyUnknown}, // Latin layouts are left alone
		{"dv", 44, KeySemicolon}, {"de", 26, KeyUnknown}, {"de", 12, KeyUnknown},
	} {
		groups := strings.Split(c.layouts, ",")
		sym := func(code uint32, group int) uint32 {
			if group < 0 {
				group = len(groups) - 1
			}
			for i, start := range [4]uint32{2, 16, 30, 43} {
				row := []rune(testLayouts[groups[group%len(groups)]][i])
				if code < start || code >= start+uint32(len(row)) {
					continue
				}
				if r := row[code-start]; r >= 0x100 {
					return 0x01000000 | uint32(r)
				} else {
					return uint32(r)
				}
			}
			return 0
		}
		if got := linuxKey(c.code, sym); got != c.want {
			t.Errorf("%s, code %d: %v, want %v", c.layouts, c.code, got, c.want)
		}
	}
	for _, c := range []struct {
		sym, code uint32
		want      Key
	}{
		{0x01000661, 2, Key1},    // Arabic-Indic digit one
		{0xb2, 41, KeyUnknown},   // superscript two is no digit
		{0xfe51, 13, KeyUnknown}, // a dead key
		{0x6c2, 86, KeyUnknown},  // no such key on a US keyboard
		{0xffb7, 71, KeyKP7},
	} {
		if got := linuxKey(c.code, func(uint32, int) uint32 { return c.sym }); got != c.want {
			t.Errorf("keysym %#x, code %d: %v, want %v", c.sym, c.code, got, c.want)
		}
	}
}

// TestX11NonLatinKey: linuxKey over the X11 key map (#388).
func TestX11NonLatinKey(t *testing.T) {
	// Two groups on the keys of evdev codes 16 to 50: AZERTY's and the
	// Russian letters.
	fr := []rune("azertyuiop\u0000$\u0000\u0000qsdfghjklm\u00f9\u00b2\u0000*wxcvbn,")
	ru := []rune("йцукенгшщзхъ\u0000\u0000фывапролджэё\u0000\\ячсмить")
	k := &x11Keymap{min: 24, per: 4}
	for i := range fr {
		s := uint32(ru[i])
		if s >= 0x100 {
			s |= 0x01000000
		}
		k.syms = append(k.syms, uint32(fr[i]), 0, s, 0)
	}
	for _, state := range []uint16{0, 1 << 13} {
		for code, want := range map[uint8]Key{16: KeyA, 17: KeyZ, 30: KeyQ, 44: KeyW, 46: KeyC} {
			if got := k.key(code+8, state); got != want {
				t.Errorf("state %#x, code %d: %v, want %v", state, code, got, want)
			}
		}
	}
}
