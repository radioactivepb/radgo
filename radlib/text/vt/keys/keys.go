// Package keys turns Linux evdev keycodes into the bytes a terminal sends to
// the program running in it. It assumes a US QWERTY layout until real xkb
// keymap support lands.
//
// Two key spaces are used, and each function says which it takes: Encode,
// KittyKey, IsModifier, USRune, USText, KeyForRune and KeyForRuneShifted
// use Linux evdev codes (the Key... constants); EncodeKeypad and
// KittyCodeForSym take X11 keysyms. Modes, passed by value, are the
// terminal modes in force at the key press.
//
// The other direction, from the bytes a terminal sends to keys, is
// [Decoder], for programs that read a terminal in raw mode (line
// editors, TUIs). Its results use the same Key... constants and [Mods].
//
// # Status
//
// Experimental: contributed from RadTerm (internal/keys) with package vt.
// Keys are Linux evdev codes and text assumes US QWERTY; a key type that
// fits Windows and macOS input too is not decided.
package keys

// Mods is the modifier state relevant to encoding.
type Mods struct {
	Shift, Ctrl, Alt, Caps bool
	// Super only matters to the kitty keyboard protocol, Num (NumLock) to
	// it and to EncodeKeypad.
	Super, Num bool
}

// Modes are the terminal modes that change what some keys send. Pass them
// by value: they are the state of the terminal at the key press, read
// from the screen (vt.Screen's modes), not configuration.
type Modes struct {
	AppCursor bool // DECCKM: arrows send ESC O x instead of ESC [ x
	AppKeypad bool // DECKPAM: the keypad sends ESC O x (see EncodeKeypad)
	Newline   bool // LNM: Enter sends CR LF
}

// evdev keycodes we care about (linux/input-event-codes.h).
const (
	KeyEsc        = 1
	KeyBackspace  = 14
	KeyTab        = 15
	KeyEnter      = 28
	KeyLeftCtrl   = 29
	KeyLeftShift  = 42
	KeyRightShift = 54
	KeyLeftAlt    = 56
	KeySpace      = 57
	KeyCapsLock   = 58
	KeyF1         = 59
	KeyF10        = 68
	KeyF11        = 87
	KeyF12        = 88
	KeyKPEnter    = 96
	KeyRightCtrl  = 97
	KeyRightAlt   = 100
	KeyHome       = 102
	KeyUp         = 103
	KeyPageUp     = 104
	KeyLeft       = 105
	KeyRight      = 106
	KeyEnd        = 107
	KeyDown       = 108
	KeyPageDown   = 109
	KeyInsert     = 110
	KeyDelete     = 111
	KeyLeftMeta   = 125
	KeyRightMeta  = 126
	KeyF13        = 183 // F13-F24 are 183-194
	KeyF24        = 194
)

// printable maps keycode -> {unshifted, shifted}.
var printable = map[uint32][2]byte{
	2: {'1', '!'}, 3: {'2', '@'}, 4: {'3', '#'}, 5: {'4', '$'}, 6: {'5', '%'},
	7: {'6', '^'}, 8: {'7', '&'}, 9: {'8', '*'}, 10: {'9', '('}, 11: {'0', ')'},
	12: {'-', '_'}, 13: {'=', '+'},
	16: {'q', 'Q'}, 17: {'w', 'W'}, 18: {'e', 'E'}, 19: {'r', 'R'}, 20: {'t', 'T'},
	21: {'y', 'Y'}, 22: {'u', 'U'}, 23: {'i', 'I'}, 24: {'o', 'O'}, 25: {'p', 'P'},
	26: {'[', '{'}, 27: {']', '}'},
	30: {'a', 'A'}, 31: {'s', 'S'}, 32: {'d', 'D'}, 33: {'f', 'F'}, 34: {'g', 'G'},
	35: {'h', 'H'}, 36: {'j', 'J'}, 37: {'k', 'K'}, 38: {'l', 'L'},
	39: {';', ':'}, 40: {'\'', '"'}, 41: {'`', '~'}, 43: {'\\', '|'},
	44: {'z', 'Z'}, 45: {'x', 'X'}, 46: {'c', 'C'}, 47: {'v', 'V'}, 48: {'b', 'B'},
	49: {'n', 'N'}, 50: {'m', 'M'}, 51: {',', '<'}, 52: {'.', '>'}, 53: {'/', '?'},
	KeySpace: {' ', ' '},
	// Keypad, treated as if NumLock is on.
	55: {'*', '*'}, 74: {'-', '-'}, 78: {'+', '+'}, 98: {'/', '/'}, 83: {'.', '.'},
	71: {'7', '7'}, 72: {'8', '8'}, 73: {'9', '9'},
	75: {'4', '4'}, 76: {'5', '5'}, 77: {'6', '6'},
	79: {'1', '1'}, 80: {'2', '2'}, 81: {'3', '3'}, 82: {'0', '0'},
	117: {'=', '='},
}

// IsModifier reports whether the key, an evdev code, only changes
// modifier state.
func IsModifier(key uint32) bool {
	switch key {
	case KeyLeftCtrl, KeyRightCtrl, KeyLeftShift, KeyRightShift,
		KeyLeftAlt, KeyRightAlt, KeyLeftMeta, KeyRightMeta, KeyCapsLock:
		return true
	}
	return false
}

// Encode returns the bytes to write to the pty for a key press, or nil if
// the key produces nothing. key is an evdev code (KeyEsc, KeyUp, ...);
// printable keys type what they type on a US layout.
func Encode(key uint32, m Mods, modes Modes) []byte {
	if p, ok := printable[key]; ok {
		return encodePrintable(p, m)
	}

	var out []byte
	switch key {
	case KeyEnter, KeyKPEnter:
		out = []byte{'\r'}
		if modes.Newline {
			out = []byte("\r\n")
		}
	case KeyBackspace:
		if m.Ctrl {
			out = []byte{0x08}
		} else {
			out = []byte{0x7f}
		}
	case KeyTab:
		if m.Shift {
			out = []byte("\x1b[Z") // Alt+Shift+Tab gets ESC in front below
		} else {
			out = []byte{'\t'}
		}
	case KeyEsc:
		out = []byte{0x1b}
	case KeyUp, KeyDown, KeyRight, KeyLeft, KeyHome, KeyEnd:
		return cursorKey(key, m, modes)
	case KeyInsert:
		return tildeKey(2, m)
	case KeyDelete:
		return tildeKey(3, m)
	case KeyPageUp:
		return tildeKey(5, m)
	case KeyPageDown:
		return tildeKey(6, m)
	default:
		return functionKey(key, m)
	}
	if m.Alt {
		out = append([]byte{0x1b}, out...)
	}
	return out
}

func encodePrintable(p [2]byte, m Mods) []byte {
	c := p[0]
	shift := m.Shift
	if m.Caps && c >= 'a' && c <= 'z' {
		shift = !shift
	}
	if shift {
		c = p[1]
	}
	if m.Ctrl {
		if cc, ok := ctrlByte(p[0]); ok {
			c = cc
		}
	}
	if m.Alt {
		return []byte{0x1b, c}
	}
	return []byte{c}
}

// ctrlByte maps a base character to its control code (Ctrl+A = 0x01 ...).
func ctrlByte(c byte) (byte, bool) {
	switch {
	case c >= 'a' && c <= 'z':
		return c - 'a' + 1, true
	case c == ' ' || c == '2' || c == '@':
		return 0, true
	case c == '[' || c == '3':
		return 0x1b, true
	case c == '\\' || c == '4':
		return 0x1c, true
	case c == ']' || c == '5':
		return 0x1d, true
	case c == '6':
		return 0x1e, true
	case c == '/' || c == '-' || c == '7':
		return 0x1f, true
	case c == '8':
		return 0x7f, true
	// The characters above as Shift types them on a US keyboard, and "?",
	// as in xterm.
	case c == '{':
		return 0x1b, true
	case c == '|':
		return 0x1c, true
	case c == '}':
		return 0x1d, true
	case c == '^' || c == '~':
		return 0x1e, true
	case c == '_':
		return 0x1f, true
	case c == '?':
		return 0x7f, true
	}
	return 0, false
}

// modParam is the xterm modifier parameter: 1 + shift + 2*alt + 4*ctrl.
func modParam(m Mods) int {
	n := 1
	if m.Shift {
		n += 1
	}
	if m.Alt {
		n += 2
	}
	if m.Ctrl {
		n += 4
	}
	return n
}

var cursorFinal = map[uint32]byte{
	KeyUp: 'A', KeyDown: 'B', KeyRight: 'C', KeyLeft: 'D', KeyHome: 'H', KeyEnd: 'F',
}

func cursorKey(key uint32, m Mods, modes Modes) []byte {
	final := cursorFinal[key]
	if mp := modParam(m); mp > 1 {
		return []byte("\x1b[1;" + itoa(mp) + string(final))
	}
	if modes.AppCursor {
		return []byte{0x1b, 'O', final}
	}
	return []byte{0x1b, '[', final}
}

func tildeKey(n int, m Mods) []byte {
	if mp := modParam(m); mp > 1 {
		return []byte("\x1b[" + itoa(n) + ";" + itoa(mp) + "~")
	}
	return []byte("\x1b[" + itoa(n) + "~")
}

func functionKey(key uint32, m Mods) []byte {
	var n int
	switch {
	case key >= KeyF1 && key <= KeyF1+3: // F1-F4 use SS3
		final := byte('P' + key - KeyF1)
		if mp := modParam(m); mp > 1 {
			return []byte("\x1b[1;" + itoa(mp) + string(final))
		}
		return []byte{0x1b, 'O', final}
	case key >= KeyF1+4 && key <= KeyF10:
		n = []int{15, 17, 18, 19, 20, 21}[key-(KeyF1+4)]
	case key == KeyF11:
		n = 23
	case key == KeyF12:
		n = 24
	case key >= KeyF13 && key <= KeyF24:
		// F13-F24 are Shift+F1-F12 in xterm-256color's terminfo
		// (kf13=\E[1;2P ... kf24=\E[24;2~), so send exactly that, with
		// any other modifiers added on top.
		m.Shift = true
		return functionKey(KeyF1+[]uint32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, KeyF11 - KeyF1, KeyF12 - KeyF1}[key-KeyF13], m)
	default:
		return nil
	}
	return tildeKey(n, m)
}

// Keypad keysyms (X11 keysymdef.h) that application keypad mode changes,
// and the final byte of the ESC O x each one sends then.
var keypadApp = map[uint32]byte{
	0xff80: ' ',                                                     // KP_Space
	0xff89: 'I',                                                     // KP_Tab
	0xff8d: 'M',                                                     // KP_Enter
	0xffaa: 'j',                                                     // KP_Multiply
	0xffab: 'k',                                                     // KP_Add
	0xffac: 'l',                                                     // KP_Separator
	0xffad: 'm',                                                     // KP_Subtract
	0xffae: 'n',                                                     // KP_Decimal
	0xffaf: 'o',                                                     // KP_Divide
	0xffb0: 'p', 0xffb1: 'q', 0xffb2: 'r', 0xffb3: 's', 0xffb4: 't', // KP_0-4
	0xffb5: 'u', 0xffb6: 'v', 0xffb7: 'w', 0xffb8: 'x', 0xffb9: 'y', // KP_5-9
	0xffbd: 'X', // KP_Equal
}

// EncodeKeypad returns what a keypad key sends in application keypad mode
// (DECKPAM), given its X11 keysym (not an evdev code), as xterm does: ESC O p for KP_0, ESC O M for
// KP_Enter and so on. It returns nil when the mode doesn't change the key:
// the mode is off, NumLock is on (m.Num: the keypad then types, also in
// programs such as vim that turn the mode on), Ctrl or Alt is held, or the
// keysym is not one of the keypad's digits, operators or Enter (with
// NumLock off the keypad's arrows and Home/End keep their normal
// sequences).
func EncodeKeypad(sym uint32, m Mods, modes Modes) []byte {
	if !modes.AppKeypad || m.Num || m.Ctrl || m.Alt {
		return nil
	}
	final, ok := keypadApp[sym]
	if !ok {
		return nil
	}
	return []byte{0x1b, 'O', final}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// EncodeRune encodes a character from the keyboard layout. ctrl and alt are
// the modifiers not consumed by the layout. It returns nil when Ctrl is held
// and the character has no control code (for example a Cyrillic letter);
// callers then fall back to Encode, which uses the US positions so Ctrl+C
// still works on any layout.
func EncodeRune(r rune, ctrl, alt bool) []byte {
	var out []byte
	if ctrl {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		if r >= 0x80 {
			return nil
		}
		c, ok := ctrlByte(byte(r))
		if !ok {
			return nil
		}
		out = []byte{c}
	} else {
		out = []byte(string(r))
	}
	if alt {
		out = append([]byte{0x1b}, out...)
	}
	return out
}

// KeyForRune returns the evdev code of the US-layout key that types r
// unshifted (or shifted), or 0.
func KeyForRune(r rune) uint32 {
	if r >= 'A' && r <= 'Z' {
		r += 'a' - 'A'
	}
	best := uint32(0)
	for k, p := range printable {
		if rune(p[0]) == r || rune(p[1]) == r {
			// Prefer the main block over the keypad.
			if best == 0 || k < best {
				best = k
			}
		}
	}
	return best
}

// KeyForRuneShifted is like KeyForRune and also reports whether Shift is
// needed to type r.
func KeyForRuneShifted(r rune) (uint32, bool) {
	best, shifted := uint32(0), false
	for k, p := range printable {
		for i, c := range p {
			if rune(c) == r && (best == 0 || k < best) {
				best, shifted = k, i == 1 && p[0] != p[1]
			}
		}
	}
	return best, shifted
}
