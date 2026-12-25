package keys

import "testing"

var allCodes = []Code{
	KeyEscape, Key1, Key2, Key3, Key4, Key5, Key6, Key7, Key8, Key9, Key0, KeyMinus, KeyEqual,
	KeyBackspace, KeyTab, KeyQ, KeyW, KeyE, KeyR, KeyT, KeyY, KeyU, KeyI, KeyO, KeyP,
	KeyLeftBracket, KeyRightBracket, KeyEnter, KeyLeftCtrl, KeyA, KeyS, KeyD, KeyF, KeyG, KeyH,
	KeyJ, KeyK, KeyL, KeySemicolon, KeyApostrophe, KeyGrave, KeyLeftShift, KeyBackslash, KeyZ,
	KeyX, KeyC, KeyV, KeyB, KeyN, KeyM, KeyComma, KeyPeriod, KeySlash, KeyRightShift,
	KeyKPMultiply, KeyLeftAlt, KeySpace, KeyCapsLock, KeyF1, KeyF2, KeyF3, KeyF4, KeyF5, KeyF6,
	KeyF7, KeyF8, KeyF9, KeyF10, KeyNumLock, KeyScrollLock, KeyKP7, KeyKP8, KeyKP9, KeyKPSubtract,
	KeyKP4, KeyKP5, KeyKP6, KeyKPAdd, KeyKP1, KeyKP2, KeyKP3, KeyKP0, KeyKPDecimal, KeyF11, KeyF12,
	KeyKPEnter, KeyRightCtrl, KeyKPDivide, KeyPrintScreen, KeyRightAlt, KeyHome, KeyUp, KeyPageUp,
	KeyLeft, KeyRight, KeyEnd, KeyDown, KeyPageDown, KeyInsert, KeyDelete, KeyMuteVolume,
	KeyLowerVolume, KeyRaiseVolume, KeyKPEqual, KeyPause, KeyKPSeparator, KeyLeftSuper,
	KeyRightSuper, KeyMenu, KeyMediaTrackNext, KeyMediaPlayPause, KeyMediaTrackPrevious,
	KeyMediaStop, KeyMediaRecord, KeyMediaRewind, KeyF13, KeyF14, KeyF15, KeyF16, KeyF17, KeyF18,
	KeyF19, KeyF20, KeyF21, KeyF22, KeyF23, KeyF24, KeyMediaPause, KeyMediaPlay,
	KeyMediaFastForward, KeyKPHome, KeyKPUp, KeyKPPageUp, KeyKPLeft, KeyKPBegin, KeyKPRight,
	KeyKPEnd, KeyKPDown, KeyKPPageDown, KeyKPInsert, KeyKPDelete,
}

// Every key is known to the encoders: it types, is a modifier or a lock,
// or has a code in the kitty protocol, and no two keys are the same there.
func TestCodes(t *testing.T) {
	seen := map[rune]Code{}
	for _, c := range allCodes {
		k := kittyKey{Code: kittyCode(c)}
		if k.Code == 0 {
			t.Errorf("key %d has no kitty code", c)
		}
		if old, twice := seen[k.Code]; twice {
			t.Errorf("keys %d and %d are both %d", old, c, k.Code)
		}
		seen[k.Code] = c
		if nav := c.Nav(); nav != c {
			if keypadMain[nav] == 0 || legacy(nav, Mods{}, Modes{}) == nil {
				t.Errorf("key %d is %d without Num Lock, which sends nothing", c, nav)
			}
			if c < KeyKP7 || c > KeyKPDecimal {
				t.Errorf("key %d is not on the keypad, and is %d without Num Lock", c, nav)
			}
		}
	}
}

// The keypad without Num Lock is the arrows and their neighbours, but the
// kitty protocol tells them apart (#546).
func TestKeypadNav(t *testing.T) {
	app := Modes{AppCursor: true, AppKeypad: true}
	for _, c := range []struct {
		key                     Code
		legacy, app, ctrl, kitt string
	}{
		{KeyKP5, "\x1b[E", "\x1bOE", "\x1b[1;5E", "\x1b[E"},
		{KeyKP7, "\x1b[H", "\x1bOH", "\x1b[1;5H", "\x1b[57423u"},
		{KeyKP1, "\x1b[F", "\x1bOF", "\x1b[1;5F", "\x1b[57424u"},
		{KeyKP8, "\x1b[A", "\x1bOA", "\x1b[1;5A", "\x1b[57419u"},
		{KeyKP0, "\x1b[2~", "\x1b[2~", "\x1b[2;5~", "\x1b[57425u"},
		{KeyKPDecimal, "\x1b[3~", "\x1b[3~", "\x1b[3;5~", "\x1b[57426u"},
	} {
		nav := c.key.Nav()
		kitty, _ := encodeKitty(kittyKey{Code: kittyCode(nav)}, KittyDisambiguate)
		for i, got := range [][]byte{legacy(nav, Mods{}, Modes{}), legacy(nav, Mods{}, app), legacy(nav, Mods{Ctrl: true}, app), kitty} {
			if want := []string{c.legacy, c.app, c.ctrl, c.kitt}[i]; string(got) != want {
				t.Errorf("key %d, case %d: %q, want %q", c.key, i, got, want)
			}
		}
	}
	if got := KeyUp.Nav(); got != KeyUp {
		t.Errorf("Up without Num Lock is %d", got)
	}
}
