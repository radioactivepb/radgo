//go:build linux

package window

import (
	"unicode"

	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
)

// keyFromKeysym maps a base-level keysym to a Key.
func keyFromKeysym(s uint32) Key {
	switch {
	case s >= 'a' && s <= 'z':
		return KeyA + Key(s-'a')
	case s >= 'A' && s <= 'Z':
		return KeyA + Key(s-'A')
	case s >= '0' && s <= '9':
		return Key0 + Key(s-'0')
	case s >= 0xffbe && s <= 0xffbe+23: // F1..F24
		return KeyF1 + Key(s-0xffbe)
	case s >= 0xffb0 && s <= 0xffb9: // KP_0..KP_9
		return KeyKP0 + Key(s-0xffb0)
	}
	if k, ok := keysymKeys[s]; ok {
		return k
	}
	return KeyUnknown // linuxKey has the letters of other scripts
}

// linuxKey is the Key of the key with an evdev code whose base-level
// keysym is s. A key that types a letter or digit of another script than
// Latin is named by its place on a US keyboard, as on macOS, so that
// Ctrl+C and the like work on Russian or Greek layouts (#388).
func linuxKey(s, code uint32) Key {
	k := keyFromKeysym(s)
	if r := xkb.Rune(s); k == KeyUnknown && !unicode.Is(unicode.Latin, r) && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
		return evdevPosition(code)
	}
	return k
}

var keysymKeys = map[uint32]Key{
	' ': KeySpace, '\'': KeyApostrophe, ',': KeyComma, '-': KeyMinus, '.': KeyPeriod,
	'/': KeySlash, ';': KeySemicolon, '=': KeyEqual, '[': KeyLeftBracket, '\\': KeyBackslash,
	']': KeyRightBracket, '`': KeyGrave,
	0xff1b: KeyEscape, 0xff0d: KeyEnter, 0xff09: KeyTab, 0xfe20: KeyTab, 0xff08: KeyBackspace,
	0xff63: KeyInsert, 0xffff: KeyDelete, 0xff53: KeyRight, 0xff51: KeyLeft, 0xff54: KeyDown,
	0xff52: KeyUp, 0xff55: KeyPageUp, 0xff56: KeyPageDown, 0xff50: KeyHome, 0xff57: KeyEnd,
	0xffe5: KeyCapsLock, 0xff14: KeyScrollLock, 0xff7f: KeyNumLock, 0xff61: KeyPrintScreen,
	0xff13: KeyPause, 0xff67: KeyMenu,
	0xffae: KeyKPDecimal, 0xffac: KeyKPDecimal, 0xffaf: KeyKPDivide, 0xffaa: KeyKPMultiply,
	0xffad: KeyKPSubtract, 0xffab: KeyKPAdd, 0xff8d: KeyKPEnter, 0xffbd: KeyKPEqual,
	// Keypad keys without Num Lock.
	0xff9e: KeyKP0, 0xff9c: KeyKP1, 0xff99: KeyKP2, 0xff9b: KeyKP3, 0xff96: KeyKP4,
	0xff9d: KeyKP5, 0xff98: KeyKP6, 0xff95: KeyKP7, 0xff97: KeyKP8, 0xff9a: KeyKP9, 0xff9f: KeyKPDecimal,
	0xffe1: KeyLeftShift, 0xffe2: KeyRightShift, 0xffe3: KeyLeftCtrl, 0xffe4: KeyRightCtrl,
	0xffe9: KeyLeftAlt, 0xffea: KeyRightAlt, 0xffe7: KeyLeftAlt, 0xffe8: KeyRightAlt,
	0xffeb: KeyLeftSuper, 0xffec: KeyRightSuper, 0xfe03: KeyRightAlt, // ISO_Level3_Shift (AltGr)
}
