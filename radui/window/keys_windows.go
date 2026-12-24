//go:build windows

package window

import (
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// winKey maps a virtual key to a Key. Letters and digits are already
// laid out by Windows; punctuation goes through the layout's character
// for the key. scan and ext tell left from right modifiers and keypad
// from navigation keys.
func winKey(vk, scan uint32, ext bool) Key {
	switch {
	case vk >= 'A' && vk <= 'Z':
		return KeyA + Key(vk-'A')
	case vk >= '0' && vk <= '9':
		return Key0 + Key(vk-'0')
	case vk >= win32.VK_F1 && vk <= win32.VK_F24:
		return KeyF1 + Key(vk-win32.VK_F1)
	case vk >= win32.VK_NUMPAD0 && vk <= win32.VK_NUMPAD9:
		return KeyKP0 + Key(vk-win32.VK_NUMPAD0)
	}
	// Keypad keys with Num Lock off arrive as navigation keys without the
	// extended bit.
	if !ext {
		switch scan {
		case 0x47:
			return KeyKP7
		case 0x48:
			return KeyKP8
		case 0x49:
			return KeyKP9
		case 0x4B:
			return KeyKP4
		case 0x4C:
			return KeyKP5
		case 0x4D:
			return KeyKP6
		case 0x4F:
			return KeyKP1
		case 0x50:
			return KeyKP2
		case 0x51:
			return KeyKP3
		case 0x52:
			return KeyKP0
		case 0x53:
			if vk != win32.VK_DECIMAL && vk != win32.VK_DELETE {
				break
			}
			return KeyKPDecimal
		}
	}
	switch vk {
	case win32.VK_SHIFT, win32.VK_LSHIFT, win32.VK_RSHIFT:
		if scan == 0x36 || vk == win32.VK_RSHIFT {
			return KeyRightShift
		}
		return KeyLeftShift
	case win32.VK_CONTROL, win32.VK_LCONTROL, win32.VK_RCONTROL:
		if ext || vk == win32.VK_RCONTROL {
			return KeyRightCtrl
		}
		return KeyLeftCtrl
	case win32.VK_MENU, win32.VK_LMENU, win32.VK_RMENU:
		if ext || vk == win32.VK_RMENU {
			return KeyRightAlt
		}
		return KeyLeftAlt
	case win32.VK_LWIN:
		return KeyLeftSuper
	case win32.VK_RWIN:
		return KeyRightSuper
	case win32.VK_RETURN:
		if ext {
			return KeyKPEnter
		}
		return KeyEnter
	case win32.VK_SPACE:
		return KeySpace
	case win32.VK_ESCAPE:
		return KeyEscape
	case win32.VK_TAB:
		return KeyTab
	case win32.VK_BACK:
		return KeyBackspace
	case win32.VK_INSERT:
		return KeyInsert
	case win32.VK_DELETE:
		return KeyDelete
	case win32.VK_RIGHT:
		return KeyRight
	case win32.VK_LEFT:
		return KeyLeft
	case win32.VK_DOWN:
		return KeyDown
	case win32.VK_UP:
		return KeyUp
	case win32.VK_PRIOR:
		return KeyPageUp
	case win32.VK_NEXT:
		return KeyPageDown
	case win32.VK_HOME:
		return KeyHome
	case win32.VK_END:
		return KeyEnd
	case win32.VK_CAPITAL:
		return KeyCapsLock
	case win32.VK_SCROLL:
		return KeyScrollLock
	case win32.VK_NUMLOCK:
		return KeyNumLock
	case win32.VK_SNAPSHOT:
		return KeyPrintScreen
	case win32.VK_PAUSE:
		return KeyPause
	case win32.VK_APPS:
		return KeyMenu
	case win32.VK_CLEAR:
		return KeyKP5
	case win32.VK_DECIMAL, win32.VK_SEPARATOR:
		return KeyKPDecimal
	case win32.VK_DIVIDE:
		return KeyKPDivide
	case win32.VK_MULTIPLY:
		return KeyKPMultiply
	case win32.VK_SUBTRACT:
		return KeyKPSubtract
	case win32.VK_ADD:
		return KeyKPAdd
	}
	// Punctuation: what the key types in the active layout.
	if c := win32.MapVirtualKey(vk, win32.MAPVK_VK_TO_CHAR) & 0x7FFFFFFF; c != 0 {
		if k := punctKey(rune(c)); k != KeyUnknown {
			return k
		}
	}
	return KeyUnknown
}

func punctKey(c rune) Key {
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

// winLayout is the KeyLayout of a key pressed with modifiers held, on
// keyboard layout hkl.
func winLayout(hkl uintptr, vk, code uint32, key Key, held Mods) KeyLayout {
	digit := key >= KeyKP0 && key <= KeyKP9
	return layoutOf(scanPosition(code), held, true, func(m Mods, _ bool) rune {
		vk := vk
		if digit || key == KeyKPDecimal {
			// Windows has another virtual key for each of the two.
			if !m.Has(ModNumLock) || m.Has(ModShift) {
				return 0
			}
			if vk = win32.VK_DECIMAL; digit {
				vk = win32.VK_NUMPAD0 + uint32(key-KeyKP0)
			}
		}
		// Ctrl and Alt together choose characters (AltGr), either alone
		// does not.
		if m.Has(ModCtrl | ModAlt) {
			if r, dead := winChar(vk, code, m, hkl); dead || r >= 0x20 {
				return r
			}
		}
		r, _ := winChar(vk, code, m&^(ModCtrl|ModAlt), hkl)
		return r
	})
}

// winChar returns the character a key types with modifiers m, or 0, and
// whether it is a dead key.
func winChar(vk, scan uint32, m Mods, hkl uintptr) (r rune, dead bool) {
	var state [256]byte
	if m.Has(ModShift) {
		state[win32.VK_SHIFT] = 0x80
	}
	if m.Has(ModCtrl) {
		state[win32.VK_CONTROL] = 0x80
	}
	if m.Has(ModAlt) {
		state[win32.VK_MENU] = 0x80
	}
	if m.Has(ModCapsLock) {
		state[win32.VK_CAPITAL] = 1
	}
	var buf [8]uint16
	n := win32.ToUnicodeEx(vk, scan&0xFF, &state, buf[:], win32.TOUNICODE_KEEP_STATE, hkl)
	if n < 1 || n > 2 {
		return 0, n < 0
	}
	if r := utf16.Decode(buf[:n]); len(r) == 1 {
		return r[0], false
	}
	return 0, false
}
