package keys

// kittyCodes maps the keys that are not characters to kitty's key codes.
var kittyCodes = map[Code]rune{
	KeyEscape: kittyEscape, KeyEnter: kittyEnter, KeyTab: kittyTab, KeyBackspace: kittyBackspace,
	KeyInsert: kittyInsert, KeyDelete: kittyDelete, KeyLeft: kittyLeft, KeyRight: kittyRight,
	KeyUp: kittyUp, KeyDown: kittyDown, KeyPageUp: kittyPageUp, KeyPageDown: kittyPageDown,
	KeyHome: kittyHome, KeyEnd: kittyEnd, KeyCapsLock: kittyCapsLock,
	KeyScrollLock: kittyScrollLock, KeyNumLock: kittyNumLock, KeyPrintScreen: kittyPrintScreen, KeyPause: kittyPause, KeyMenu: kittyMenu,
	KeyF11: kittyF1 + 10, KeyF12: kittyF1 + 11,
	KeyKPEnter: kittyKPEnter, KeyKPEqual: kittyKPEqual,
	KeyLeftShift: kittyLeftShift, KeyRightShift: kittyRightShift,
	KeyLeftCtrl: kittyLeftControl, KeyRightCtrl: kittyRightControl,
	KeyLeftAlt: kittyLeftAlt, KeyRightAlt: kittyRightAlt,
	KeyLeftSuper: kittyLeftSuper, KeyRightSuper: kittyRightSuper,
	KeyLeftHyper: kittyLeftHyper, KeyRightHyper: kittyRightHyper,
	KeyLeftMeta: kittyLeftMeta, KeyRightMeta: kittyRightMeta,
	KeyISOLevel3Shift: kittyISOLevel3Shift, KeyISOLevel5Shift: kittyISOLevel5Shift,
	// The keypad, as if NumLock were on (like the printable table).
	KeyKPMultiply: kittyKPMultiply, KeyKPSubtract: kittyKPSubtract, KeyKPAdd: kittyKPAdd, KeyKPDivide: kittyKPDivide, KeyKPDecimal: kittyKPDecimal,
	KeyKP7: kittyKP0 + 7, KeyKP8: kittyKP0 + 8, KeyKP9: kittyKP0 + 9, KeyKP4: kittyKP0 + 4, KeyKP5: kittyKP0 + 5,
	KeyKP6: kittyKP0 + 6, KeyKP1: kittyKP0 + 1, KeyKP2: kittyKP0 + 2, KeyKP3: kittyKP0 + 3, KeyKP0: kittyKP0,
	KeyKPSeparator: kittyKPSeparator,
	// And with NumLock off.
	KeyKPHome: kittyKPHome, KeyKPUp: kittyKPUp, KeyKPPageUp: kittyKPPageUp, KeyKPLeft: kittyKPLeft,
	KeyKPBegin: kittyKPBegin, KeyKPRight: kittyKPRight, KeyKPEnd: kittyKPEnd, KeyKPDown: kittyKPDown,
	KeyKPPageDown: kittyKPPageDown, KeyKPInsert: kittyKPInsert, KeyKPDelete: kittyKPDelete,

	KeyMediaPlay: kittyMediaPlay, KeyMediaPause: kittyMediaPause, KeyMediaPlayPause: kittyMediaPlayPause,
	KeyMediaStop: kittyMediaStop, KeyMediaFastForward: kittyMediaFastForward, KeyMediaRewind: kittyMediaRewind,
	KeyMediaTrackNext: kittyMediaTrackNext, KeyMediaTrackPrevious: kittyMediaTrackPrevious,
	KeyMediaRecord: kittyMediaRecord, KeyMediaReverse: kittyMediaReverse, KeyLowerVolume: kittyLowerVolume, KeyRaiseVolume: kittyRaiseVolume,
	KeyMuteVolume: kittyMuteVolume,
}

// kittyCode returns kitty's code of key: for a character key what it types
// alone on a US keyboard. It is 0 for a key that has none.
func kittyCode(key Code) rune {
	switch {
	case key >= KeyF1 && key <= KeyF10:
		return kittyF1 + rune(key-KeyF1)
	case key >= KeyF13 && key <= KeyF24:
		return kittyF13 + rune(key-KeyF13)
	case key >= KeyF25 && key <= KeyF35:
		return kittyF13 + 12 + rune(key-KeyF25)
	}
	if c := kittyCodes[key]; c != 0 {
		return c
	}
	return USRune(key)
}

// encodeModifyOther returns what a key sends under xterm's modifyOtherKeys
// (CSI > 4 ; level m): CSI 27 ; modifiers ; code ~ for modified keys that
// have no sequence of their own. code is the character the key types with
// Shift applied ('A' for Ctrl+Shift+A), or 13, 9, 27, 127 for Enter, Tab,
// Esc and Backspace. It returns nil when the key keeps its usual encoding.
//
// Level 2 covers every Ctrl or Alt combination and Shift with the four
// keys above (Shift+Tab stays CSI Z); level 1 only the combinations that
// otherwise look like another key or like nothing: Ctrl or Shift with
// Enter and Tab, and Ctrl with a character that has no control code.
func encodeModifyOther(code rune, m Mods, level uint8) []byte {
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
