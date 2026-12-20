package keys

import "unicode/utf8"

// The kitty keyboard protocol
// (https://sw.kovidgoyal.net/kitty/keyboard-protocol/): programs turn on
// "progressive enhancements" and then get keys as CSI u sequences that say
// exactly which key and modifiers, and optionally repeats, releases, the
// alternate keys and the text. EncodeKitty follows what kitty itself sends.

// The protocol's enhancement flags (the same values as vt.Key*).
const (
	KittyDisambiguate uint8 = 1 << iota // Esc, Ctrl+key, Alt+key as CSI u
	KittyEventTypes                     // repeats and releases
	KittyAlternates                     // shifted and base-layout key
	KittyAllKeys                        // text keys and modifier keys as CSI u too
	KittyText                           // the text a key types, in the sequence
)

// Event says what happened to a key.
type Event uint8

const (
	Press Event = iota
	Repeat
	Release
)

// Key codes of the keys that are not characters. A character key's code
// is the character it types without Shift, in lower case. The numbers are
// kitty's own; the ones up to F12 never appear on the wire (functionalForm
// has what is sent for them), the others are sent as they are.
const (
	KittyEscape rune = 57344 + iota
	KittyEnter
	KittyTab
	KittyBackspace
	KittyInsert
	KittyDelete
	KittyLeft
	KittyRight
	KittyUp
	KittyDown
	KittyPageUp
	KittyPageDown
	KittyHome
	KittyEnd
	KittyCapsLock
	KittyScrollLock
	KittyNumLock
	KittyPrintScreen
	KittyPause
	KittyMenu
	KittyF1 // F2-F35 follow
)

const (
	KittyF13      = KittyF1 + 12
	KittyF35      = KittyF1 + 34
	KittyKP0 rune = 57399 // KP_1-KP_9 follow
)

const (
	KittyKPDecimal rune = 57409 + iota
	KittyKPDivide
	KittyKPMultiply
	KittyKPSubtract
	KittyKPAdd
	KittyKPEnter
	KittyKPEqual
	KittyKPSeparator
	KittyKPLeft
	KittyKPRight
	KittyKPUp
	KittyKPDown
	KittyKPPageUp
	KittyKPPageDown
	KittyKPHome
	KittyKPEnd
	KittyKPInsert
	KittyKPDelete
	KittyKPBegin
	KittyMediaPlay
	KittyMediaPause
	KittyMediaPlayPause
	KittyMediaReverse
	KittyMediaStop
	KittyMediaFastForward
	KittyMediaRewind
	KittyMediaTrackNext
	KittyMediaTrackPrevious
	KittyMediaRecord
	KittyLowerVolume
	KittyRaiseVolume
	KittyMuteVolume
	KittyLeftShift
	KittyLeftControl
	KittyLeftAlt
	KittyLeftSuper
	KittyLeftHyper
	KittyLeftMeta
	KittyRightShift
	KittyRightControl
	KittyRightAlt
	KittyRightSuper
	KittyRightHyper
	KittyRightMeta
	KittyISOLevel3Shift
	KittyISOLevel5Shift
)

// Key is a key event for EncodeKitty.
type Key struct {
	// Code is the key: for a character key the character it types
	// without modifiers in the current layout, in lower case; otherwise
	// one of the Kitty* constants. Zero means text with no known key (a
	// composed character).
	Code rune
	// Shifted is what the key types with Shift, and Base what the key in
	// that position types on a US layout; zero when unknown or the same
	// as Code. They are only sent with KittyAlternates.
	Shifted, Base rune
	// Text is what the key types now, with the modifiers held; empty
	// when Ctrl, Alt or Super make it a shortcut rather than text.
	Text  string
	Mods  Mods
	Event Event
}

// functionalForm is how the keys with a legacy-shaped sequence are written
// under the protocol: CSI number ; modifiers final.
var functionalForm = map[rune]struct {
	n     int
	final byte
}{
	KittyEscape: {27, 'u'}, KittyEnter: {13, 'u'}, KittyTab: {9, 'u'}, KittyBackspace: {127, 'u'},
	KittyInsert: {2, '~'}, KittyDelete: {3, '~'}, KittyPageUp: {5, '~'}, KittyPageDown: {6, '~'},
	KittyLeft: {1, 'D'}, KittyRight: {1, 'C'}, KittyUp: {1, 'A'}, KittyDown: {1, 'B'},
	KittyHome: {1, 'H'}, KittyEnd: {1, 'F'}, KittyKPBegin: {1, 'E'},
	// F3 is not CSI R: that is a cursor position report.
	KittyF1: {1, 'P'}, KittyF1 + 1: {1, 'Q'}, KittyF1 + 2: {13, '~'}, KittyF1 + 3: {1, 'S'},
	KittyF1 + 4: {15, '~'}, KittyF1 + 5: {17, '~'}, KittyF1 + 6: {18, '~'}, KittyF1 + 7: {19, '~'},
	KittyF1 + 8: {20, '~'}, KittyF1 + 9: {21, '~'}, KittyF1 + 10: {23, '~'}, KittyF1 + 11: {24, '~'},
}

// keypadPlain maps keypad keys to the main-block keys they double, for
// programs that did not ask to tell them apart.
var keypadPlain = map[rune]rune{
	KittyKPDecimal: '.', KittyKPDivide: '/', KittyKPMultiply: '*', KittyKPSubtract: '-', KittyKPAdd: '+',
	KittyKPEqual: '=', KittyKPSeparator: ',', KittyKPEnter: KittyEnter,
	KittyKPLeft: KittyLeft, KittyKPRight: KittyRight, KittyKPUp: KittyUp, KittyKPDown: KittyDown,
	KittyKPPageUp: KittyPageUp, KittyKPPageDown: KittyPageDown, KittyKPHome: KittyHome, KittyKPEnd: KittyEnd,
	KittyKPInsert: KittyInsert, KittyKPDelete: KittyDelete,
}

func kittyFunctional(code rune) bool { return code >= KittyEscape && code <= KittyISOLevel5Shift }

// KittyModifier reports whether code is a modifier or lock key.
func KittyModifier(code rune) bool {
	return code >= KittyLeftShift && code <= KittyISOLevel5Shift ||
		code == KittyCapsLock || code == KittyScrollLock || code == KittyNumLock
}

// typedText returns s if it is text a key can be said to type: not empty
// and free of control characters.
func typedText(s string) string {
	for _, r := range s {
		if r < 0x20 || r >= 0x7f && r < 0xa0 {
			return ""
		}
	}
	return s
}

// kittyMods is the protocol's modifier bit field (the wire value is one
// more). The lock keys count: a program that only wants "real" modifiers
// masks them out.
func kittyMods(m Mods) int {
	n := 0
	for i, on := range []bool{m.Shift, m.Alt, m.Ctrl, m.Super, false, false, m.Caps, m.Num} {
		if on {
			n |= 1 << i
		}
	}
	return n
}

// EncodeKitty returns what a key event sends under the kitty keyboard
// protocol with the given flags. ok is false when the protocol leaves the
// key to the legacy encoding (Encode, EncodeRune and so on), which is
// always so without one of KittyDisambiguate, KittyEventTypes and
// KittyAllKeys. With ok true, an empty result means the event sends
// nothing: a release nobody asked for, a modifier key.
//
// Cursor key mode (DECCKM) and application keypad mode play no part: under
// the protocol the arrows are always CSI A-D.
func EncodeKitty(k Key, flags uint8) (out []byte, ok bool) {
	all := flags&KittyAllKeys != 0
	disambiguate := flags&KittyDisambiguate != 0 || all
	events := flags&KittyEventTypes != 0
	if !disambiguate && !events {
		return nil, false
	}
	if k.Event == Release && !events {
		return nil, true
	}
	text := ""
	if k.Event != Release {
		text = typedText(k.Text)
	}
	code := k.Code
	if code == 0 {
		// Text without a key.
		switch {
		case text == "":
			return nil, true
		case all && flags&KittyText != 0:
			return kittyCSI(0, 'u', 0, 0, 0, Press, text), true
		}
		return []byte(text), true
	}
	if KittyModifier(code) && !all {
		return nil, true
	}
	if !disambiguate {
		if code >= KittyKP0 && code <= KittyKP0+9 {
			code = '0' + code - KittyKP0
		} else if c, isKP := keypadPlain[code]; isKP {
			code = c
		}
	}
	// Keys that type text send just the text, unless the program wants
	// every key as an escape code.
	if text != "" && !all {
		return []byte(text), true
	}

	mods := kittyMods(k.Mods)
	const locks = 1<<6 | 1<<7
	if !kittyFunctional(code) {
		shifted, base := rune(0), rune(0)
		if flags&KittyAlternates != 0 {
			if k.Mods.Shift && k.Shifted != code {
				shifted = k.Shifted
			}
			if k.Base != code {
				base = k.Base
			}
		}
		if !disambiguate && k.Event == Press && shifted == 0 && base == 0 {
			// Only event types were asked for: a plain press of
			// Ctrl+C is still ^C.
			return nil, false
		}
		return kittyCSI(int(code), 'u', shifted, base, mods, kittyEvent(k.Event, events), embedText(text, flags)), true
	}

	if !all {
		// Enter, Tab and Backspace stay as they were, so that a shell
		// is usable after a program dies without turning the protocol
		// off; Esc too unless the program wants it told apart.
		if mods&^locks == 0 {
			legacy := ""
			switch code {
			case KittyEnter:
				legacy = "\r"
			case KittyTab:
				legacy = "\t"
			case KittyBackspace:
				legacy = "\x7f"
			}
			if legacy != "" {
				if k.Event == Release {
					return nil, true
				}
				return []byte(legacy), true
			}
		}
		if code == KittyEscape && !disambiguate && mods == 0 && k.Event != Release {
			return []byte{0x1b}, true
		}
	}
	n, final := int(code), byte('u')
	if f, has := functionalForm[code]; has {
		n, final = f.n, f.final
	}
	return kittyCSI(n, final, 0, 0, mods, kittyEvent(k.Event, events), embedText(text, flags)), true
}

// kittyEvent is the event to write in the sequence: presses, and
// everything when event types are off, are left unsaid.
func kittyEvent(e Event, events bool) Event {
	if !events {
		return Press
	}
	return e
}

func embedText(text string, flags uint8) string {
	if flags&KittyText == 0 {
		return ""
	}
	return text
}

// kittyCSI writes
//
//	CSI number:shifted:base ; modifiers:event ; text final
//
// leaving out what is empty: trailing fields, and the number 1 of the
// letter forms (CSI A rather than CSI 1 A).
func kittyCSI(n int, final byte, shifted, base rune, mods int, ev Event, text string) []byte {
	second := mods != 0 || ev != Press
	b := []byte("\x1b[")
	if n != 1 || second || text != "" {
		b = append(b, itoa(n)...)
	}
	if shifted != 0 || base != 0 {
		b = append(b, ':')
		if shifted != 0 {
			b = append(b, itoa(int(shifted))...)
		}
		if base != 0 {
			b = append(b, ':')
			b = append(b, itoa(int(base))...)
		}
	}
	if second || text != "" {
		b = append(b, ';')
		if second {
			b = append(b, itoa(mods+1)...)
		}
		if ev != Press {
			b = append(b, ':')
			b = append(b, itoa(int(ev)+1)...)
		}
	}
	sep := byte(';')
	for _, r := range text {
		if r == utf8.RuneError {
			continue
		}
		b = append(b, sep)
		b = append(b, itoa(int(r))...)
		sep = ':'
	}
	return append(b, final)
}
