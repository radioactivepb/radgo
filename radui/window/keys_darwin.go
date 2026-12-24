//go:build darwin

package window

import (
	"unicode/utf8"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// macKeys maps macOS virtual key codes (kVK_*) to keys by position, for
// keys whose meaning does not depend on the layout, and as the fallback
// for character keys.
var macKeys = map[uint16]Key{
	0x00: KeyA, 0x01: KeyS, 0x02: KeyD, 0x03: KeyF, 0x04: KeyH, 0x05: KeyG, 0x06: KeyZ,
	0x07: KeyX, 0x08: KeyC, 0x09: KeyV, 0x0B: KeyB, 0x0C: KeyQ, 0x0D: KeyW, 0x0E: KeyE,
	0x0F: KeyR, 0x10: KeyY, 0x11: KeyT, 0x12: Key1, 0x13: Key2, 0x14: Key3, 0x15: Key4,
	0x16: Key6, 0x17: Key5, 0x18: KeyEqual, 0x19: Key9, 0x1A: Key7, 0x1B: KeyMinus,
	0x1C: Key8, 0x1D: Key0, 0x1E: KeyRightBracket, 0x1F: KeyO, 0x20: KeyU,
	0x21: KeyLeftBracket, 0x22: KeyI, 0x23: KeyP, 0x24: KeyEnter, 0x25: KeyL, 0x26: KeyJ,
	0x27: KeyApostrophe, 0x28: KeyK, 0x29: KeySemicolon, 0x2A: KeyBackslash, 0x2B: KeyComma,
	0x2C: KeySlash, 0x2D: KeyN, 0x2E: KeyM, 0x2F: KeyPeriod, 0x30: KeyTab, 0x31: KeySpace,
	0x32: KeyGrave, 0x33: KeyBackspace, 0x35: KeyEscape, 0x36: KeyRightSuper,
	0x37: KeyLeftSuper, 0x38: KeyLeftShift, 0x39: KeyCapsLock, 0x3A: KeyLeftAlt,
	0x3B: KeyLeftCtrl, 0x3C: KeyRightShift, 0x3D: KeyRightAlt, 0x3E: KeyRightCtrl,
	0x40: KeyF17, 0x41: KeyKPDecimal, 0x43: KeyKPMultiply, 0x45: KeyKPAdd, 0x47: KeyNumLock,
	0x4B: KeyKPDivide, 0x4C: KeyKPEnter, 0x4E: KeyKPSubtract, 0x4F: KeyF18, 0x50: KeyF19,
	0x51: KeyKPEqual, 0x52: KeyKP0, 0x53: KeyKP1, 0x54: KeyKP2, 0x55: KeyKP3, 0x56: KeyKP4,
	0x57: KeyKP5, 0x58: KeyKP6, 0x59: KeyKP7, 0x5A: KeyF20, 0x5B: KeyKP8, 0x5C: KeyKP9,
	0x60: KeyF5, 0x61: KeyF6, 0x62: KeyF7, 0x63: KeyF3, 0x64: KeyF8, 0x65: KeyF9,
	0x67: KeyF11, 0x69: KeyF13, 0x6A: KeyF16, 0x6B: KeyF14, 0x6D: KeyF10, 0x6E: KeyMenu,
	0x6F: KeyF12, 0x71: KeyF15, 0x72: KeyInsert, 0x73: KeyHome, 0x74: KeyPageUp,
	0x75: KeyDelete, 0x76: KeyF4, 0x77: KeyEnd, 0x78: KeyF2, 0x79: KeyPageDown, 0x7A: KeyF1,
	0x7B: KeyLeft, 0x7C: KeyRight, 0x7D: KeyDown, 0x7E: KeyUp,
}

// macCharKeys are the virtual key codes of keys that type characters,
// whose Key comes from the layout (AZERTY's A key is KeyQ's position).
func isMacCharKey(code uint16) bool {
	return code <= 0x32 && code != 0x24 && code != 0x30 && code != 0x31
}

// macKey names the key with virtual code code; plain is what it types
// with no modifiers in the current layout.
func macKey(code uint16, plain string) Key {
	if isMacCharKey(code) && len(plain) == 1 {
		if k := keyFromChar(plain[0]); k != KeyUnknown {
			return k
		}
	}
	if k, ok := macKeys[code]; ok {
		return k
	}
	return KeyUnknown
}

// keyFromChar maps an ASCII character to its key.
func keyFromChar(c byte) Key {
	switch {
	case c >= 'a' && c <= 'z':
		return KeyA + Key(c-'a')
	case c >= 'A' && c <= 'Z':
		return KeyA + Key(c-'A')
	case c >= '0' && c <= '9':
		return Key0 + Key(c-'0')
	}
	switch c {
	case '\'':
		return KeyApostrophe
	case ',':
		return KeyComma
	case '-':
		return KeyMinus
	case '.':
		return KeyPeriod
	case '/':
		return KeySlash
	case ';':
		return KeySemicolon
	case '=':
		return KeyEqual
	case '[':
		return KeyLeftBracket
	case '\\':
		return KeyBackslash
	case ']':
		return KeyRightBracket
	case '`':
		return KeyGrave
	}
	return KeyUnknown
}

// macLayout is the KeyLayout of a key in the current layout.
func macLayout(code uint16, held Mods, pressed bool) KeyLayout {
	return layoutOf(macKeys[code], held, pressed, func(m Mods, _ bool) rune {
		var flags uint64
		if m&ModShift != 0 {
			flags |= darwin.FlagShift
		}
		if m&ModAlt != 0 {
			flags |= darwin.FlagOption
		}
		if m&ModCapsLock != 0 {
			flags |= darwin.FlagCapsLock
		}
		var t darwin.KeyTranslator // its own: the app's holds a pending dead key
		s, _ := t.Translate(code, flags)
		r, n := utf8.DecodeRuneInString(s)
		if t.Composing() || n != len(s) || funcKeyText(s) {
			return 0
		}
		return r
	})
}
