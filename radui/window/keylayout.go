package window

import (
	"runtime"
	"unicode"
	"unicode/utf8"
)

// KeyLayout says what a key means on the active keyboard layout, beyond
// KeyEvent.Key, which has names for the keys of a US keyboard only. Most
// programs need none of it: text comes as TextEvents, and shortcuts are
// matched with Shortcut. It is for programs that tell another one about
// keys, such as terminals.
//
// A character is 0 where the key types none: a navigation or modifier key,
// a dead key, or a key that types more than one character.
type KeyLayout struct {
	// Position is the key that is in this place on a US keyboard, whatever
	// the layout: the key right of P is KeyLeftBracket, also where it
	// types "ü". It is KeyUnknown for a key that a US keyboard lacks.
	Position Key
	// Plain is the character the key types with no modifier held, and
	// Shifted the one it types with Shift alone. Of the lock keys, Num
	// Lock counts and Caps Lock does not.
	Plain, Shifted rune
	// Typed is, for a press, the character the key types with the
	// modifiers held now, leaving out those that make it a shortcut (Ctrl,
	// Alt and Super, unless the layout chooses characters with them, as
	// AltGr and the Mac's Option do; an Option that SetOptionAsAlt has made
	// Alt chooses none). It is also set when no TextEvent follows: Alt with
	// the French layout's 0 key gives "à". Dead keys pressed before play no
	// part. It is 0 for a release.
	Typed rune
	// Consumed is, for a press, the modifiers in Mods that the layout used
	// up for Typed: without one of them the key would type something else.
	// Shift is consumed with a letter, but not with Home. AltGr, which
	// Mods has only on Windows (as Ctrl and Alt), is consumed there when
	// it types a character. It is 0 for a release.
	Consumed Mods
}

// NavKey returns the navigation key that a press of a keypad key stands
// for: KeyHome for KeyKP7, Up for 8, Page Up for 9, Left for 4, Right for
// 6, End for 1, Down for 2, Page Down for 3, Insert for 0 and Delete for
// the decimal key. For any other key, KeyKP5 included, and for a keypad
// key that types instead, it returns e.Key.
//
// A keypad key navigates with Num Lock off, and with Shift while Num Lock
// is on; that Shift only chose the key, so leave it out of e.Mods then.
// A press whose Layout is known navigates exactly when it types nothing
// (Layout.Typed is 0), as some layouts type a character even with Num
// Lock off or with Shift. A release has no Typed, so Mods alone decide
// for it, whatever its press did. The keypad of macOS has no Num Lock and
// always types: there NavKey returns e.Key.
func (e KeyEvent) NavKey() Key { return e.navKey(runtime.GOOS == "darwin") }

// navKey is NavKey as on macOS (mac true) or as on Linux and Windows, so
// tests on one cover the other.
func (e KeyEvent) navKey(mac bool) Key {
	var nav Key
	switch e.Key {
	case KeyKP0:
		nav = KeyInsert
	case KeyKP1:
		nav = KeyEnd
	case KeyKP2:
		nav = KeyDown
	case KeyKP3:
		nav = KeyPageDown
	case KeyKP4:
		nav = KeyLeft
	case KeyKP6:
		nav = KeyRight
	case KeyKP7:
		nav = KeyHome
	case KeyKP8:
		nav = KeyUp
	case KeyKP9:
		nav = KeyPageUp
	case KeyKPDecimal:
		nav = KeyDelete
	default:
		return e.Key
	}
	switch {
	case mac, e.Pressed && e.Layout.Typed != 0: // its TextEvent follows
		return e.Key
	case e.Pressed && e.Layout.Position != KeyUnknown:
		return nav
	case e.Mods.Has(ModNumLock) && !e.Mods.Has(ModShift):
		return e.Key
	}
	return nav
}

// layoutOf returns the KeyLayout of a key at pos, held being the modifiers
// held. types is the character the key types with modifiers m; others adds
// the held modifiers that Mods has no name for, such as AltGr. It answers
// for m with Ctrl, Alt and Super in it too.
func layoutOf(pos Key, held Mods, pressed bool, types func(m Mods, others bool) rune) KeyLayout {
	char := func(m Mods, others bool) rune {
		if r := types(m, others); r != utf8.RuneError && !unicode.IsControl(r) {
			return r
		}
		return 0
	}
	num := held & ModNumLock
	l := KeyLayout{Position: pos, Plain: char(num, false), Shifted: char(num|ModShift, false)}
	if !pressed {
		return l
	}
	l.Typed = char(held, true)
	for m := Mods(1); m != 0 && m <= held; m <<= 1 {
		if held&m != 0 && char(held&^m, true) != l.Typed {
			l.Consumed |= m
		}
	}
	return l
}

// evdevPositions are the keys of a US keyboard by Linux evdev code.
var evdevPositions = [...]Key{
	1: KeyEscape, 2: Key1, 3: Key2, 4: Key3, 5: Key4, 6: Key5, 7: Key6, 8: Key7, 9: Key8, 10: Key9, 11: Key0,
	12: KeyMinus, 13: KeyEqual, 14: KeyBackspace, 15: KeyTab,
	16: KeyQ, 17: KeyW, 18: KeyE, 19: KeyR, 20: KeyT, 21: KeyY, 22: KeyU, 23: KeyI, 24: KeyO, 25: KeyP,
	26: KeyLeftBracket, 27: KeyRightBracket, 28: KeyEnter, 29: KeyLeftCtrl,
	30: KeyA, 31: KeyS, 32: KeyD, 33: KeyF, 34: KeyG, 35: KeyH, 36: KeyJ, 37: KeyK, 38: KeyL,
	39: KeySemicolon, 40: KeyApostrophe, 41: KeyGrave, 42: KeyLeftShift, 43: KeyBackslash,
	44: KeyZ, 45: KeyX, 46: KeyC, 47: KeyV, 48: KeyB, 49: KeyN, 50: KeyM, 51: KeyComma, 52: KeyPeriod,
	53: KeySlash, 54: KeyRightShift, 55: KeyKPMultiply, 56: KeyLeftAlt, 57: KeySpace, 58: KeyCapsLock,
	59: KeyF1, 60: KeyF2, 61: KeyF3, 62: KeyF4, 63: KeyF5, 64: KeyF6, 65: KeyF7, 66: KeyF8, 67: KeyF9, 68: KeyF10,
	69: KeyNumLock, 70: KeyScrollLock, 71: KeyKP7, 72: KeyKP8, 73: KeyKP9, 74: KeyKPSubtract,
	75: KeyKP4, 76: KeyKP5, 77: KeyKP6, 78: KeyKPAdd, 79: KeyKP1, 80: KeyKP2, 81: KeyKP3, 82: KeyKP0, 83: KeyKPDecimal,
	87: KeyF11, 88: KeyF12, 96: KeyKPEnter, 97: KeyRightCtrl, 98: KeyKPDivide, 99: KeyPrintScreen, 100: KeyRightAlt,
	102: KeyHome, 103: KeyUp, 104: KeyPageUp, 105: KeyLeft, 106: KeyRight, 107: KeyEnd, 108: KeyDown,
	109: KeyPageDown, 110: KeyInsert, 111: KeyDelete, 117: KeyKPEqual, 119: KeyPause,
	125: KeyLeftSuper, 126: KeyRightSuper, 127: KeyMenu,
	183: KeyF13, 184: KeyF14, 185: KeyF15, 186: KeyF16, 187: KeyF17, 188: KeyF18, 189: KeyF19, 190: KeyF20,
	191: KeyF21, 192: KeyF22, 193: KeyF23, 194: KeyF24,
}

func evdevPosition(code uint32) Key {
	if int64(code) < int64(len(evdevPositions)) {
		return evdevPositions[code]
	}
	return KeyUnknown
}

// scanEvdev maps the Windows scan codes (0x100 added for extended keys)
// whose evdev code is another number.
var scanEvdev = map[uint32]uint32{
	0x45: 119, 0x59: 117, 0x11C: 96, 0x11D: 97, 0x135: 98, 0x137: 99, 0x138: 100, 0x145: 69,
	0x147: 102, 0x148: 103, 0x149: 104, 0x14B: 105, 0x14D: 106, 0x14F: 107, 0x150: 108, 0x151: 109,
	0x152: 110, 0x153: 111, 0x15B: 125, 0x15C: 126, 0x15D: 127,
	0x64: 183, 0x65: 184, 0x66: 185, 0x67: 186, 0x68: 187, 0x69: 188, 0x6A: 189, 0x6B: 190,
	0x6C: 191, 0x6D: 192, 0x6E: 193, 0x76: 194,
}

// scanPosition is the key of a US keyboard with a Windows scan code.
func scanPosition(code uint32) Key {
	if c, ok := scanEvdev[code]; ok {
		return evdevPosition(c)
	}
	if code <= 0x58 { // the evdev codes started as these
		return evdevPosition(code)
	}
	return KeyUnknown
}
