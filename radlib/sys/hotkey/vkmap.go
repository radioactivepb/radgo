package hotkey

import "fmt"

// The Windows backend (windows.go) keeps the helpers that do not call
// Windows here, so they build and are tested everywhere.

// winVK maps canonical key names other than letters, digits and F keys
// to Windows virtual-key codes. Punctuation maps to the VK_OEM_* keys at
// their US-layout positions: on other layouts the same physical key is
// meant, whatever it types.
var winVK = map[string]uint32{
	"Space": 0x20, "Tab": 0x09, "Return": 0x0D, "Escape": 0x1B, "Backspace": 0x08,
	"Delete": 0x2E, "Insert": 0x2D, "Home": 0x24, "End": 0x23, "PageUp": 0x21,
	"PageDown": 0x22, "Left": 0x25, "Up": 0x26, "Right": 0x27, "Down": 0x28,
	"Minus": 0xBD, "Equal": 0xBB, "Comma": 0xBC, "Period": 0xBE, "Slash": 0xBF,
	"Backslash": 0xDC, "Semicolon": 0xBA, "Apostrophe": 0xDE, "Grave": 0xC0,
	"BracketLeft": 0xDB, "BracketRight": 0xDD,
}

// RegisterHotKey modifier flags.
const (
	winModAlt      = 0x0001 // MOD_ALT
	winModControl  = 0x0002 // MOD_CONTROL
	winModShift    = 0x0004 // MOD_SHIFT
	winModWin      = 0x0008 // MOD_WIN
	winModNoRepeat = 0x4000 // MOD_NOREPEAT
)

// winKey returns the virtual-key code and RegisterHotKey modifiers for a
// combination (with MOD_NOREPEAT, so holding the key gives one press).
func winKey(c combo) (vk, mod uint32, err error) {
	switch {
	case len(c.key) == 1 && c.key[0] >= 'a' && c.key[0] <= 'z':
		vk = uint32(c.key[0]-'a') + 'A'
	case len(c.key) == 1 && c.key[0] >= '0' && c.key[0] <= '9':
		vk = uint32(c.key[0])
	case len(c.key) >= 2 && c.key[0] == 'F' && isNum(c.key[1:]):
		var n uint32
		fmt.Sscan(c.key[1:], &n)
		vk = 0x70 + n - 1 // VK_F1
	default:
		v, ok := winVK[c.key]
		if !ok {
			return 0, 0, fmt.Errorf("%w %q: no such key on Windows", ErrBadKeys, c.key)
		}
		vk = v
	}
	mod = winModNoRepeat
	if c.mods&modCtrl != 0 {
		mod |= winModControl
	}
	if c.mods&modAlt != 0 {
		mod |= winModAlt
	}
	if c.mods&modShift != 0 {
		mod |= winModShift
	}
	if c.mods&modSuper != 0 {
		mod |= winModWin
	}
	return vk, mod, nil
}

// winText writes a combination as Windows does in its menus:
// "Ctrl+Alt+T", "Win+Shift+F5", "Ctrl+Space".
func winText(c combo) string {
	var s string
	for _, m := range []struct {
		bit  mods
		name string
	}{{modCtrl, "Ctrl"}, {modAlt, "Alt"}, {modShift, "Shift"}, {modSuper, "Win"}} {
		if c.mods&m.bit != 0 {
			s += m.name + "+"
		}
	}
	k := c.key
	if len(k) == 1 && k[0] >= 'a' && k[0] <= 'z' {
		k = string(k[0] - 'a' + 'A')
	}
	return s + k
}
