//go:build linux

package window

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
)

// keypadEvents writes a key press's events as "KP7 7": the Key, then each
// text.
func keypadEvents(evs []Event) string {
	var s []string
	for _, e := range evs {
		switch e := e.(type) {
		case KeyEvent:
			if e.Pressed {
				s = append(s, e.Key.String())
			}
		case TextEvent:
			s = append(s, "text "+e.Text)
		}
	}
	return strings.Join(s, " ")
}

// TestWaylandKeypadText: with Num Lock the keypad types, once, and its Key
// stays the same with and without (#276).
func TestWaylandKeypadText(t *testing.T) {
	for _, c := range []struct{ layout, decimal string }{{"us", "."}, {"de", ","}} {
		src, err := os.ReadFile("../platform/wayland/xkb/testdata/golden/" + c.layout + ".xkb")
		if err != nil {
			t.Fatal(err)
		}
		km, err := xkb.Parse(string(src))
		if err != nil {
			t.Fatal(err)
		}
		app := &App{}
		b := &wlBackend{app: app, keymap: km}
		ww := &wlWindow{w: &Window{app: app}, b: b}
		const num = xkb.ModMod2
		for _, k := range []struct {
			code uint32 // evdev
			mods uint32
			want string
		}{
			{71, num, "%s text 7"}, {71, 0, "%s"}, {71, num | xkb.ModShift, "%s"}, {71, num | xkb.ModControl, "%s"},
			{71, num | xkb.ModMod1, "%s"}, {71, num | xkb.ModMod4, "%s"}, {71, num | xkb.ModLock, "%s text 7"},
			{82, num, "%s text 0"}, {83, num, "%s text " + c.decimal}, {83, 0, "%s"},
			{55, 0, "%s text *"}, {55, num, "%s text *"}, {98, num, "%s text /"}, {74, num, "%s text -"}, {78, 0, "%s text +"},
			// KP_Add and its like have the type CTRL+ALT, which consumes both.
			{78, xkb.ModControl, "%s"}, {78, num | xkb.ModControl, "%s"}, {78, xkb.ModMod1, "%s"},
			{74, xkb.ModControl, "%s"}, {55, xkb.ModMod1 | xkb.ModShift, "%s"}, {98, xkb.ModControl | xkb.ModShift, "%s"},
			{78, xkb.ModMod4, "%s"}, {78, xkb.ModShift, "%s text +"}, {71, xkb.ModShift, "%s"},
			{96, num, "%s"}, {8, num, "%s text 7"},
		} {
			key := map[uint32]Key{71: KeyKP7, 82: KeyKP0, 83: KeyKPDecimal, 55: KeyKPMultiply, 98: KeyKPDivide,
				74: KeyKPSubtract, 78: KeyKPAdd, 96: KeyKPEnter, 8: Key7}[k.code]
			app.queue, b.xmods = nil, k.mods
			b.keyEvent(ww, k.code+8, true, false)
			b.keyEvent(ww, k.code+8, false, false)
			if got, want := keypadEvents(app.queue), fmt.Sprintf(k.want, key); got != want {
				t.Errorf("%s: key %d, modifiers %#x: %q, want %q", c.layout, k.code, k.mods, got, want)
			}
		}
	}
}

// TestX11KeypadText is the same on X11, through the core keymap.
func TestX11KeypadText(t *testing.T) {
	app := &App{}
	b := &x11Backend{app: app, keys: testX11Keymap()}
	ww := &x11Window{w: &Window{app: app}, b: b}
	const shift, lock, control, num = 1, 2, 4, 1 << 4
	for _, c := range []struct {
		state uint16
		want  string
	}{{0, "%s"}, {shift, "%s"}, {shift | lock, "%s"}, {num, "%s text 1"}, {num | shift, "%s"}, {num | control, "%s"}} {
		app.queue = nil
		b.keyLocal(ww, 87, c.state, true, false)
		b.keyLocal(ww, 87, c.state, false, false)
		if got, want := keypadEvents(app.queue), fmt.Sprintf(c.want, KeyKP1); got != want {
			t.Errorf("state %#x: %q, want %q", c.state, got, want)
		}
	}
}

// TestX11KeypadDecimalOSS: the French OSS and BÉPO layouts give the decimal
// key KP_Delete and a plain ".", not a keypad keysym. Num Lock types it on
// X11 too, and Num Lock with Shift does not (#276).
func TestX11KeypadDecimalOSS(t *testing.T) {
	const shift, num = 1, 1 << 4
	k := testX11Keymap()
	col := k.column(87)
	col[0], col[1] = 0xff9f, '.' // KP_Delete, period
	for i := 2; i < len(col); i++ {
		col[i] = 0
	}
	app := &App{}
	b := &x11Backend{app: app, keys: k}
	ww := &x11Window{w: &Window{app: app}, b: b}
	for _, c := range []struct {
		state uint16
		want  string
	}{{0, "%s"}, {num, "%s text ."}, {shift, "%s text ."}, {num | shift, "%s"}} {
		app.queue = nil
		b.keyLocal(ww, 87, c.state, true, false)
		b.keyLocal(ww, 87, c.state, false, false)
		if got, want := keypadEvents(app.queue), fmt.Sprintf(c.want, KeyKPDecimal); got != want {
			t.Errorf("state %#x: %q, want %q", c.state, got, want)
		}
	}
}
