package keys

// kittyCodes maps the keys that are not characters to kitty's key codes.
var kittyCodes = map[Code]rune{
	KeyEscape: KittyEscape, KeyEnter: KittyEnter, KeyTab: KittyTab, KeyBackspace: KittyBackspace,
	KeyInsert: KittyInsert, KeyDelete: KittyDelete, KeyLeft: KittyLeft, KeyRight: KittyRight,
	KeyUp: KittyUp, KeyDown: KittyDown, KeyPageUp: KittyPageUp, KeyPageDown: KittyPageDown,
	KeyHome: KittyHome, KeyEnd: KittyEnd, KeyCapsLock: KittyCapsLock,
	KeyScrollLock: KittyScrollLock, KeyNumLock: KittyNumLock, KeyPrintScreen: KittyPrintScreen, KeyPause: KittyPause, KeyMenu: KittyMenu,
	KeyF11: KittyF1 + 10, KeyF12: KittyF1 + 11,
	KeyKPEnter: KittyKPEnter, KeyKPEqual: KittyKPEqual,
	KeyLeftShift: KittyLeftShift, KeyRightShift: KittyRightShift,
	KeyLeftCtrl: KittyLeftControl, KeyRightCtrl: KittyRightControl,
	KeyLeftAlt: KittyLeftAlt, KeyRightAlt: KittyRightAlt,
	KeyLeftSuper: KittyLeftSuper, KeyRightSuper: KittyRightSuper,
	// The keypad, as if NumLock were on (like the printable table).
	KeyKPMultiply: KittyKPMultiply, KeyKPSubtract: KittyKPSubtract, KeyKPAdd: KittyKPAdd, KeyKPDivide: KittyKPDivide, KeyKPDecimal: KittyKPDecimal,
	KeyKP7: KittyKP0 + 7, KeyKP8: KittyKP0 + 8, KeyKP9: KittyKP0 + 9, KeyKP4: KittyKP0 + 4, KeyKP5: KittyKP0 + 5,
	KeyKP6: KittyKP0 + 6, KeyKP1: KittyKP0 + 1, KeyKP2: KittyKP0 + 2, KeyKP3: KittyKP0 + 3, KeyKP0: KittyKP0,
	KeyKPSeparator: KittyKPSeparator,
	// And with NumLock off.
	KeyKPHome: KittyKPHome, KeyKPUp: KittyKPUp, KeyKPPageUp: KittyKPPageUp, KeyKPLeft: KittyKPLeft,
	KeyKPBegin: KittyKPBegin, KeyKPRight: KittyKPRight, KeyKPEnd: KittyKPEnd, KeyKPDown: KittyKPDown,
	KeyKPPageDown: KittyKPPageDown, KeyKPInsert: KittyKPInsert, KeyKPDelete: KittyKPDelete,

	KeyMediaPlay: KittyMediaPlay, KeyMediaPause: KittyMediaPause, KeyMediaPlayPause: KittyMediaPlayPause,
	KeyMediaStop: KittyMediaStop, KeyMediaFastForward: KittyMediaFastForward, KeyMediaRewind: KittyMediaRewind,
	KeyMediaTrackNext: KittyMediaTrackNext, KeyMediaTrackPrevious: KittyMediaTrackPrevious,
	KeyMediaRecord: KittyMediaRecord, KeyLowerVolume: KittyLowerVolume, KeyRaiseVolume: KittyRaiseVolume,
	KeyMuteVolume: KittyMuteVolume,
}

// KittyKey describes a key for EncodeKitty on a US layout: its code, what
// Shift makes of it, and the text it types with m held. It is for when the
// layout is not known; if it is, that decides all three.
func KittyKey(key Code, m Mods) Key {
	k := Key{Mods: m}
	switch {
	case key >= KeyF1 && key <= KeyF10:
		k.Code = KittyF1 + rune(key-KeyF1)
	case key >= KeyF13 && key <= KeyF24:
		k.Code = KittyF13 + rune(key-KeyF13)
	default:
		k.Code = kittyCodes[key]
	}
	p, ok := printable[key]
	if !ok {
		return k
	}
	if k.Code == 0 { // not a keypad key
		k.Code = rune(p[0])
		if p[1] != p[0] {
			k.Shifted = rune(p[1])
		}
	}
	if !m.Ctrl && !m.Alt && !m.Super {
		k.Text = USText(key, m)
	}
	return k
}

// EncodeModifyOther returns what a key sends under xterm's modifyOtherKeys
// (CSI > 4 ; level m): CSI 27 ; modifiers ; code ~ for modified keys that
// have no sequence of their own. code is the character the key types with
// Shift applied ('A' for Ctrl+Shift+A), or 13, 9, 27, 127 for Enter, Tab,
// Esc and Backspace. It returns nil when the key keeps its usual encoding.
//
// Level 2 covers every Ctrl or Alt combination and Shift with the four
// keys above (Shift+Tab stays CSI Z); level 1 only the combinations that
// otherwise look like another key or like nothing: Ctrl or Shift with
// Enter and Tab, and Ctrl with a character that has no control code.
func EncodeModifyOther(code rune, m Mods, level uint8) []byte {
	if level == 0 || code == 0 {
		return nil
	}
	special := code == '\r' || code == '\t' || code == 0x1b || code == 0x7f
	switch {
	case !m.Ctrl && !m.Alt && !(special && m.Shift):
		return nil
	case code == '\t' && m.Shift && !m.Ctrl:
		return nil
	case level == 1:
		switch {
		case code == '\r' || code == '\t':
			if !m.Ctrl && !m.Shift {
				return nil
			}
		case special || !m.Ctrl || code >= 0x80:
			return nil
		default:
			c := code
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if _, has := ctrlByte(byte(c)); has && c != '?' { // xterm sends Ctrl+? this way
				return nil
			}
		}
	}
	return []byte("\x1b[27;" + itoa(modParam(m)) + ";" + itoa(int(code)) + "~")
}

// USRune returns the character the key types on a US layout without
// modifiers, or 0 for a key that types none.
func USRune(key Code) rune { return rune(printable[key][0]) }

// KittyKeypadText returns the character a keypad key types (the digits
// with NumLock, the operators), or "" for the others.
func KittyKeypadText(code rune) string {
	if code >= KittyKP0 && code <= KittyKP0+9 {
		return string('0' + code - KittyKP0)
	}
	if c := keypadPlain[code]; c != 0 && c < KittyEscape {
		return string(c)
	}
	return ""
}

// USText is the text key types on a US layout with the Shift and Caps Lock
// of m, or "" for a key that types nothing. It stands in for a layout that
// is not known.
func USText(key Code, m Mods) string {
	p, ok := printable[key]
	if !ok {
		return ""
	}
	return string(rune(p.typed(m)))
}
