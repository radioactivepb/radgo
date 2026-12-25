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
	KeyF25, KeyF26, KeyF27, KeyF28, KeyF29, KeyF30, KeyF31, KeyF32, KeyF33, KeyF34, KeyF35,
	KeyMediaReverse, KeyLeftHyper, KeyRightHyper, KeyLeftMeta, KeyRightMeta, KeyISOLevel3Shift,
	KeyISOLevel5Shift,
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

// There is a key for every code of the protocol, and the rare ones have the
// numbers it gives them.
func TestEveryKittyKey(t *testing.T) {
	have := map[rune]bool{}
	for _, c := range allCodes {
		have[kittyCode(c)] = true
	}
	for r := kittyEscape; r <= kittyISOLevel5Shift; r++ {
		if !have[r] {
			t.Errorf("no key has the code %d", r)
		}
	}
	for c, want := range map[Code]string{
		KeyF25: "\x1b[57388u", KeyF35: "\x1b[57398u", KeyMediaReverse: "\x1b[57431u",
		KeyLeftHyper: "\x1b[57445u", KeyRightHyper: "\x1b[57451u",
		KeyLeftMeta: "\x1b[57446u", KeyRightMeta: "\x1b[57452u",
		KeyISOLevel3Shift: "\x1b[57453u", KeyISOLevel5Shift: "\x1b[57454u",
	} {
		k := Key{Code: c, Position: c}
		if got := string(Encode(k, Modes{KittyFlags: KittyDisambiguate | KittyAllKeys})); got != want {
			t.Errorf("key %d: %q, want %q", c, got, want)
		}
		if got := Encode(k, Modes{}); got != nil {
			t.Errorf("key %d sends %q without the protocol", c, got)
		}
		if got, want := IsModifier(c), kittyModifier(kittyCode(c)); got != want {
			t.Errorf("key %d: modifier %v, want %v", c, got, want)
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
	for c, want := range map[Code]Code{KeyKP7.Nav(): KeyHome, KeyKPLeft: KeyLeft, KeyKPDelete: KeyDelete, KeyKPBegin: KeyKPBegin, KeyKP7: KeyKP7, KeyKPEnter: KeyKPEnter, KeyA: KeyA} {
		if got := c.Main(); got != want {
			t.Errorf("key %d is %d in the main block, want %d", c, got, want)
		}
	}
}
