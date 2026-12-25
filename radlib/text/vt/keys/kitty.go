package keys

import "unicode/utf8"

// The kitty keyboard protocol
// (https://sw.kovidgoyal.net/kitty/keyboard-protocol/): programs turn on
// "progressive enhancements" and then get keys as CSI u sequences that say
// exactly which key and modifiers, and optionally repeats, releases, the
// alternate keys and the text. encodeKitty follows what kitty itself sends.

// KittyFlags are the enhancements of the kitty keyboard protocol that a
// program has turned on, or'ed together.
//
// Experimental: new in 0.7.
type KittyFlags uint32

// The protocol's enhancement flags.
const (
	KittyDisambiguate KittyFlags = 1 << iota // Esc, Ctrl+key, Alt+key as CSI u
	KittyEventTypes                          // repeats and releases
	KittyAlternates                          // shifted and base-layout key
	KittyAllKeys                             // text keys and modifier keys as CSI u too
	KittyText                                // the text a key types, in the sequence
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
	kittyEscape rune = 57344 + iota
	kittyEnter
	kittyTab
	kittyBackspace
	kittyInsert
	kittyDelete
	kittyLeft
	kittyRight
	kittyUp
	kittyDown
	kittyPageUp
	kittyPageDown
	kittyHome
	kittyEnd
	kittyCapsLock
	kittyScrollLock
	kittyNumLock
	kittyPrintScreen
	kittyPause
	kittyMenu
	kittyF1 // F2-F35 follow
)

const (
	kittyF13      = kittyF1 + 12
	kittyF35      = kittyF1 + 34
	kittyKP0 rune = 57399 // KP_1-KP_9 follow
)

const (
	kittyKPDecimal rune = 57409 + iota
	kittyKPDivide
	kittyKPMultiply
	kittyKPSubtract
	kittyKPAdd
	kittyKPEnter
	kittyKPEqual
	kittyKPSeparator
	kittyKPLeft
	kittyKPRight
	kittyKPUp
	kittyKPDown
	kittyKPPageUp
	kittyKPPageDown
	kittyKPHome
	kittyKPEnd
	kittyKPInsert
	kittyKPDelete
	kittyKPBegin
	kittyMediaPlay
	kittyMediaPause
	kittyMediaPlayPause
	kittyMediaReverse
	kittyMediaStop
	kittyMediaFastForward
	kittyMediaRewind
	kittyMediaTrackNext
	kittyMediaTrackPrevious
	kittyMediaRecord
	kittyLowerVolume
	kittyRaiseVolume
	kittyMuteVolume
	kittyLeftShift
	kittyLeftControl
	kittyLeftAlt
	kittyLeftSuper
	kittyLeftHyper
	kittyLeftMeta
	kittyRightShift
	kittyRightControl
	kittyRightAlt
	kittyRightSuper
	kittyRightHyper
	kittyRightMeta
	kittyISOLevel3Shift
	kittyISOLevel5Shift
)

// Key is a key event for encodeKitty.
type kittyKey struct {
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
	kittyEscape: {27, 'u'}, kittyEnter: {13, 'u'}, kittyTab: {9, 'u'}, kittyBackspace: {127, 'u'},
	kittyInsert: {2, '~'}, kittyDelete: {3, '~'}, kittyPageUp: {5, '~'}, kittyPageDown: {6, '~'},
	kittyLeft: {1, 'D'}, kittyRight: {1, 'C'}, kittyUp: {1, 'A'}, kittyDown: {1, 'B'},
	kittyHome: {1, 'H'}, kittyEnd: {1, 'F'}, kittyKPBegin: {1, 'E'},
	// F3 is not CSI R: that is a cursor position report.
	kittyF1: {1, 'P'}, kittyF1 + 1: {1, 'Q'}, kittyF1 + 2: {13, '~'}, kittyF1 + 3: {1, 'S'},
	kittyF1 + 4: {15, '~'}, kittyF1 + 5: {17, '~'}, kittyF1 + 6: {18, '~'}, kittyF1 + 7: {19, '~'},
	kittyF1 + 8: {20, '~'}, kittyF1 + 9: {21, '~'}, kittyF1 + 10: {23, '~'}, kittyF1 + 11: {24, '~'},
}

// keypadPlain maps keypad keys to the main-block keys they double, for
// programs that did not ask to tell them apart.
var keypadPlain = map[rune]rune{
	kittyKPDecimal: '.', kittyKPDivide: '/', kittyKPMultiply: '*', kittyKPSubtract: '-', kittyKPAdd: '+',
	kittyKPEqual: '=', kittyKPSeparator: ',', kittyKPEnter: kittyEnter,
	kittyKPLeft: kittyLeft, kittyKPRight: kittyRight, kittyKPUp: kittyUp, kittyKPDown: kittyDown,
	kittyKPPageUp: kittyPageUp, kittyKPPageDown: kittyPageDown, kittyKPHome: kittyHome, kittyKPEnd: kittyEnd,
	kittyKPInsert: kittyInsert, kittyKPDelete: kittyDelete,
}

func kittyFunctional(code rune) bool { return code >= kittyEscape && code <= kittyISOLevel5Shift }

// kittyModifier reports whether code is a modifier or lock key.
func kittyModifier(code rune) bool {
	return code >= kittyLeftShift && code <= kittyISOLevel5Shift ||
		code == kittyCapsLock || code == kittyScrollLock || code == kittyNumLock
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

// encodeKitty returns what a key event sends under the kitty keyboard
// protocol with the given flags. ok is false when the protocol leaves the
// key to the legacy encoding (legacy, encodeRune and so on), which is
// always so without one of KittyDisambiguate, KittyEventTypes and
// KittyAllKeys. With ok true, an empty result means the event sends
// nothing: a release nobody asked for, a modifier key.
//
// Cursor key mode (DECCKM) and application keypad mode play no part: under
// the protocol the arrows are always CSI A-D.
func encodeKitty(k kittyKey, flags KittyFlags) (out []byte, ok bool) {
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
	if kittyModifier(code) && !all {
		return nil, true
	}
	if !disambiguate {
		if code >= kittyKP0 && code <= kittyKP0+9 {
			code = '0' + code - kittyKP0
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
			case kittyEnter:
				legacy = "\r"
			case kittyTab:
				legacy = "\t"
			case kittyBackspace:
				legacy = "\x7f"
			}
			if legacy != "" {
				if k.Event == Release {
					return nil, true
				}
				return []byte(legacy), true
			}
		}
		if code == kittyEscape && !disambiguate && mods == 0 && k.Event != Release {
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

func embedText(text string, flags KittyFlags) string {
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
