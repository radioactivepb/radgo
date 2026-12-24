package keys

// kittySyms maps the X11 keysyms of keys that are not characters to their
// kitty key codes.
var kittySyms = map[uint32]rune{
	0xff1b: KittyEscape, 0xff0d: KittyEnter, 0xff09: KittyTab, 0xfe20: KittyTab, // ISO_Left_Tab
	0xff08: KittyBackspace, 0xff63: KittyInsert, 0xffff: KittyDelete,
	0xff51: KittyLeft, 0xff52: KittyUp, 0xff53: KittyRight, 0xff54: KittyDown,
	0xff55: KittyPageUp, 0xff56: KittyPageDown, 0xff50: KittyHome, 0xff57: KittyEnd,
	0xffe5: KittyCapsLock, 0xff14: KittyScrollLock, 0xff7f: KittyNumLock,
	0xff61: KittyPrintScreen, 0xff13: KittyPause, 0xff67: KittyMenu,

	0xffae: KittyKPDecimal, 0xffaf: KittyKPDivide, 0xffaa: KittyKPMultiply, 0xffad: KittyKPSubtract,
	0xffab: KittyKPAdd, 0xff8d: KittyKPEnter, 0xffbd: KittyKPEqual, 0xffac: KittyKPSeparator,
	0xff96: KittyKPLeft, 0xff98: KittyKPRight, 0xff97: KittyKPUp, 0xff99: KittyKPDown,
	0xff9a: KittyKPPageUp, 0xff9b: KittyKPPageDown, 0xff95: KittyKPHome, 0xff9c: KittyKPEnd,
	0xff9e: KittyKPInsert, 0xff9f: KittyKPDelete, 0xff9d: KittyKPBegin,

	0xffe1: KittyLeftShift, 0xffe2: KittyRightShift, 0xffe3: KittyLeftControl, 0xffe4: KittyRightControl,
	0xffe9: KittyLeftAlt, 0xffea: KittyRightAlt, 0xffeb: KittyLeftSuper, 0xffec: KittyRightSuper,
	0xffed: KittyLeftHyper, 0xffee: KittyRightHyper, 0xffe7: KittyLeftMeta, 0xffe8: KittyRightMeta,
	0xfe03: KittyISOLevel3Shift, 0xfe11: KittyISOLevel5Shift,

	// XF86Audio*
	0x1008ff11: KittyLowerVolume, 0x1008ff12: KittyMuteVolume, 0x1008ff13: KittyRaiseVolume,
	0x1008ff14: KittyMediaPlay, 0x1008ff15: KittyMediaStop, 0x1008ff16: KittyMediaTrackPrevious,
	0x1008ff17: KittyMediaTrackNext, 0x1008ff1c: KittyMediaRecord, 0x1008ff31: KittyMediaPause,
	0x1008ff3e: KittyMediaRewind, 0x1008ff97: KittyMediaFastForward,
}

// KittyCodeForSym returns the kitty key code of a key that is not a
// character, given its X11 keysym (not an evdev code), or 0.
func KittyCodeForSym(sym uint32) rune {
	switch {
	case sym >= 0xffbe && sym <= 0xffe0: // F1-F35
		return KittyF1 + rune(sym-0xffbe)
	case sym >= 0xffb0 && sym <= 0xffb9: // KP_0-KP_9
		return KittyKP0 + rune(sym-0xffb0)
	}
	return kittySyms[sym]
}

// kittyEvdev maps evdev codes of keys that are not characters to kitty
// key codes, for when there is no keymap to ask.
var kittyEvdev = map[uint32]rune{
	KeyEsc: KittyEscape, KeyEnter: KittyEnter, KeyTab: KittyTab, KeyBackspace: KittyBackspace,
	KeyInsert: KittyInsert, KeyDelete: KittyDelete, KeyLeft: KittyLeft, KeyRight: KittyRight,
	KeyUp: KittyUp, KeyDown: KittyDown, KeyPageUp: KittyPageUp, KeyPageDown: KittyPageDown,
	KeyHome: KittyHome, KeyEnd: KittyEnd, KeyCapsLock: KittyCapsLock,
	70: KittyScrollLock, 69: KittyNumLock, 99: KittyPrintScreen, 119: KittyPause, 127: KittyMenu,
	KeyF11: KittyF1 + 10, KeyF12: KittyF1 + 11,
	KeyKPEnter: KittyKPEnter, 117: KittyKPEqual,
	KeyLeftShift: KittyLeftShift, KeyRightShift: KittyRightShift,
	KeyLeftCtrl: KittyLeftControl, KeyRightCtrl: KittyRightControl,
	KeyLeftAlt: KittyLeftAlt, KeyRightAlt: KittyRightAlt,
	KeyLeftMeta: KittyLeftSuper, KeyRightMeta: KittyRightSuper,
	// The keypad, as if NumLock were on (like the printable table).
	55: KittyKPMultiply, 74: KittyKPSubtract, 78: KittyKPAdd, 98: KittyKPDivide, 83: KittyKPDecimal,
	71: KittyKP0 + 7, 72: KittyKP0 + 8, 73: KittyKP0 + 9, 75: KittyKP0 + 4, 76: KittyKP0 + 5,
	77: KittyKP0 + 6, 79: KittyKP0 + 1, 80: KittyKP0 + 2, 81: KittyKP0 + 3, 82: KittyKP0,
}

// KittyKey describes a key, given its evdev code, for EncodeKitty on a US layout: its
// code, what Shift makes of it, and the text it types with m held. It is
// for when there is no keymap; with one, the layout decides all three.
func KittyKey(key uint32, m Mods) Key {
	k := Key{Mods: m}
	switch {
	case key >= KeyF1 && key <= KeyF10:
		k.Code = KittyF1 + rune(key-KeyF1)
	case key >= KeyF13 && key <= KeyF24:
		k.Code = KittyF13 + rune(key-KeyF13)
	default:
		k.Code = kittyEvdev[key]
	}
	p, ok := printable[key]
	if !ok {
		return k
	}
	c := p[0]
	shift := m.Shift
	if m.Caps && c >= 'a' && c <= 'z' {
		shift = !shift
	}
	if shift {
		c = p[1]
	}
	if k.Code == 0 { // not a keypad key
		k.Code = rune(p[0])
		if p[1] != p[0] {
			k.Shifted = rune(p[1])
		}
	}
	if !m.Ctrl && !m.Alt && !m.Super {
		k.Text = string(rune(c))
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

// USRune returns the character the key, an evdev code, types on a US
// layout without modifiers, or 0 for a key that types none.
func USRune(key uint32) rune { return rune(printable[key][0]) }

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

// USText is the text key, an evdev code, types on a US layout, shifted or
// not, or "" for a key that types nothing. It stands in for a keymap that didn't parse.
func USText(key uint32, shift bool) string {
	p, ok := printable[key]
	if !ok {
		return ""
	}
	if shift {
		return string(rune(p[1]))
	}
	return string(rune(p[0]))
}
