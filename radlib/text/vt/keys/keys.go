// Package keys turns key presses into the bytes a terminal sends to the
// program running in it.
//
// [Encode] takes a [Key]: which key it is, as a [Code] that is the same on
// every system, what it types on the keyboard layout in use, and the modifiers
// held. [Modes] are the terminal modes in force at the key press, which
// vt.Modes.Keys gives. Both are plain values.
//
// The other direction, from the bytes a terminal sends to keys, is
// [Decoder], for programs that read a terminal in raw mode (line
// editors, TUIs). Its results use the same Key... constants and [Mods].
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// The package comes from RadTerm (internal/keys) with package vt, and
// widget/terminal and sys/term/lineedit use it too. [Key] and [Encode] for a
// whole key event are new in 0.7.
//
// The bytes that Encode and EncodeMouse send are not part of the promise. They
// follow xterm and kitty, except where their documentation says otherwise. Any
// other difference is a fault, and a release that corrects it breaks nothing
// that was promised. New keys, modifiers, modes and kinds of [Input] can come
// in any release: a program ignores an Input in which it knows nothing.
package keys

// Mods is the modifier state relevant to encoding.
type Mods struct {
	Shift, Ctrl, Alt, Caps bool
	// Super only matters to the kitty keyboard protocol, Num (Num Lock) to
	// it and to the application keypad.
	Super, Num bool
}

// Modes are the terminal modes that change what some keys send. Pass them
// by value: they are the state of the terminal at the key press, read
// from the screen (vt.Screen's modes), not configuration.
type Modes struct {
	AppCursor bool // DECCKM: arrows send ESC O x instead of ESC [ x
	// AppKeypad (DECKPAM) has the keypad send ESC O x without Num Lock. Leave
	// it out for a Mac's keypad, which has no Num Lock and always types.
	AppKeypad bool
	Newline   bool // LNM: Enter sends CR LF

	// KittyFlags are the enhancements of the kitty keyboard protocol that the
	// program has turned on.
	KittyFlags KittyFlags
	// ModifyOtherKeys is the level of xterm's mode of that name, 0 to 2: keys
	// with modifiers that have no sequence of their own are sent as
	// CSI 27 ; modifiers ; character ~.
	ModifyOtherKeys uint8
}

// usKey is what a key types on a US layout: without Shift and with it.
type usKey [2]byte

// typed is what the key types with m held; of m, Shift and Caps count.
func (p usKey) typed(m Mods) byte {
	if caps := m.Caps && p[0] >= 'a' && p[0] <= 'z'; m.Shift != caps {
		return p[1]
	}
	return p[0]
}

// printable are the keys that type.
var printable = map[Code]usKey{
	Key1: {'1', '!'}, Key2: {'2', '@'}, Key3: {'3', '#'}, Key4: {'4', '$'}, Key5: {'5', '%'},
	Key6: {'6', '^'}, Key7: {'7', '&'}, Key8: {'8', '*'}, Key9: {'9', '('}, Key0: {'0', ')'},
	KeyMinus: {'-', '_'}, KeyEqual: {'=', '+'},
	KeyQ: {'q', 'Q'}, KeyW: {'w', 'W'}, KeyE: {'e', 'E'}, KeyR: {'r', 'R'}, KeyT: {'t', 'T'},
	KeyY: {'y', 'Y'}, KeyU: {'u', 'U'}, KeyI: {'i', 'I'}, KeyO: {'o', 'O'}, KeyP: {'p', 'P'},
	KeyLeftBracket: {'[', '{'}, KeyRightBracket: {']', '}'},
	KeyA: {'a', 'A'}, KeyS: {'s', 'S'}, KeyD: {'d', 'D'}, KeyF: {'f', 'F'}, KeyG: {'g', 'G'},
	KeyH: {'h', 'H'}, KeyJ: {'j', 'J'}, KeyK: {'k', 'K'}, KeyL: {'l', 'L'},
	KeySemicolon: {';', ':'}, KeyApostrophe: {'\'', '"'}, KeyGrave: {'`', '~'}, KeyBackslash: {'\\', '|'},
	KeyZ: {'z', 'Z'}, KeyX: {'x', 'X'}, KeyC: {'c', 'C'}, KeyV: {'v', 'V'}, KeyB: {'b', 'B'},
	KeyN: {'n', 'N'}, KeyM: {'m', 'M'}, KeyComma: {',', '<'}, KeyPeriod: {'.', '>'}, KeySlash: {'/', '?'},
	KeySpace: {' ', ' '},
	// Keypad, treated as if NumLock is on.
	KeyKPMultiply: {'*', '*'}, KeyKPSubtract: {'-', '-'}, KeyKPAdd: {'+', '+'}, KeyKPDivide: {'/', '/'}, KeyKPDecimal: {'.', '.'},
	KeyKP7: {'7', '7'}, KeyKP8: {'8', '8'}, KeyKP9: {'9', '9'},
	KeyKP4: {'4', '4'}, KeyKP5: {'5', '5'}, KeyKP6: {'6', '6'},
	KeyKP1: {'1', '1'}, KeyKP2: {'2', '2'}, KeyKP3: {'3', '3'}, KeyKP0: {'0', '0'},
	KeyKPEqual: {'=', '='}, KeyKPSeparator: {',', ','},
}

// IsModifier reports whether the key only changes modifier state.
func IsModifier(key Code) bool {
	switch key {
	case KeyLeftCtrl, KeyRightCtrl, KeyLeftShift, KeyRightShift,
		KeyLeftAlt, KeyRightAlt, KeyLeftSuper, KeyRightSuper, KeyCapsLock,
		KeyLeftHyper, KeyRightHyper, KeyLeftMeta, KeyRightMeta,
		KeyISOLevel3Shift, KeyISOLevel5Shift:
		return true
	}
	return false
}

// legacy returns the bytes to write to the pty for a key press, or nil if
// the key produces nothing. Printable keys type what they type on a US
// layout. The keypad's digits type too: ask Code.Nav for the key they are
// with Num Lock off.
func legacy(key Code, m Mods, modes Modes) []byte {
	key = key.Main()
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
	case KeyEscape:
		out = []byte{0x1b}
	case KeyUp, KeyDown, KeyRight, KeyLeft, KeyHome, KeyEnd, KeyKPBegin:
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

func encodePrintable(p usKey, m Mods) []byte {
	c := p.typed(m)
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

var cursorFinal = map[Code]byte{
	KeyUp: 'A', KeyDown: 'B', KeyRight: 'C', KeyLeft: 'D', KeyHome: 'H', KeyEnd: 'F', KeyKPBegin: 'E',
}

func cursorKey(key Code, m Mods, modes Modes) []byte {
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

func functionKey(key Code, m Mods) []byte {
	var n int
	switch {
	case key >= KeyF1 && key <= KeyF4: // F1-F4 use SS3
		final := byte('P' + key - KeyF1)
		if mp := modParam(m); mp > 1 {
			return []byte("\x1b[1;" + itoa(mp) + string(final))
		}
		return []byte{0x1b, 'O', final}
	case key >= KeyF5 && key <= KeyF10:
		n = []int{15, 17, 18, 19, 20, 21}[key-KeyF5]
	case key == KeyF11:
		n = 23
	case key == KeyF12:
		n = 24
	case key >= KeyF13 && key <= KeyF24:
		// F13-F24 are Shift+F1-F12 in xterm-256color's terminfo
		// (kf13=\E[1;2P ... kf24=\E[24;2~), so send exactly that, with
		// any other modifiers added on top.
		m.Shift = true
		return functionKey([]Code{KeyF1, KeyF2, KeyF3, KeyF4, KeyF5, KeyF6, KeyF7, KeyF8, KeyF9, KeyF10, KeyF11, KeyF12}[key-KeyF13], m)
	default:
		return nil
	}
	return tildeKey(n, m)
}

// keypadApp has the final byte of the ESC O x that each key of the keypad
// sends in application keypad mode.
var keypadApp = map[Code]byte{
	KeyKPEnter: 'M', KeyKPMultiply: 'j', KeyKPAdd: 'k', KeyKPSeparator: 'l', KeyKPSubtract: 'm',
	KeyKPDecimal: 'n', KeyKPDivide: 'o', KeyKPEqual: 'X',
	KeyKP0: 'p', KeyKP1: 'q', KeyKP2: 'r', KeyKP3: 's', KeyKP4: 't',
	KeyKP5: 'u', KeyKP6: 'v', KeyKP7: 'w', KeyKP8: 'x', KeyKP9: 'y',
}

// encodeKeypad returns what a keypad key sends in application keypad mode
// (DECKPAM), as xterm does: ESC O p for KeyKP0, ESC O M for KeyKPEnter and
// so on. It returns nil when the mode doesn't change the key: the mode is
// off, NumLock is on (m.Num: the keypad then types, also in programs such
// as vim that turn the mode on), Ctrl or Alt is held, or the key is not one
// of the keypad's digits, operators or Enter (KeyKPHome and the other
// navigation keys keep their normal sequences).
func encodeKeypad(key Code, m Mods, modes Modes) []byte {
	if !modes.AppKeypad || m.Num || m.Ctrl || m.Alt {
		return nil
	}
	final, ok := keypadApp[key]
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

// encodeRune encodes a character from the keyboard layout. m are the
// modifiers not consumed by the layout, of which Ctrl and Alt count: Shift
// and Caps Lock have chosen r. It returns nil when Ctrl is held
// and the character has no control code (for example a Cyrillic letter);
// callers then fall back to legacy, which uses the US positions so Ctrl+C
// still works on any layout.
func encodeRune(r rune, m Mods) []byte {
	var out []byte
	if m.Ctrl {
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
	if m.Alt {
		out = append([]byte{0x1b}, out...)
	}
	return out
}

// KeyForRune returns the US-layout key that types r
// unshifted (or shifted), or 0.
func KeyForRune(r rune) Code {
	if r >= 'A' && r <= 'Z' {
		r += 'a' - 'A'
	}
	best := Code(0)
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
func KeyForRuneShifted(r rune) (Code, bool) {
	best, shifted := Code(0), false
	for k, p := range printable {
		for i, c := range p {
			if rune(c) == r && (best == 0 || k < best) {
				best, shifted = k, i == 1 && p[0] != p[1]
			}
		}
	}
	return best, shifted
}
