//go:build linux

package window

import (
	"math"
	"strconv"
	"strings"
	"unicode"

	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
)

// x11Keymap turns X11 core key events into keysyms, following the rules
// of the X protocol's "Keyboards" section (groups, Shift, Lock, Num Lock),
// with level three (AltGr) read from the extra columns an XKB server puts
// in the core mapping.
type x11Keymap struct {
	min     uint8
	per     int
	syms    []uint32
	alt     uint16 // modifier masks found from the modifier mapping
	super   uint16
	num     uint16
	mode    uint16 // Mode_switch: group two
	level3  uint16 // ISO_Level3_Shift (AltGr)
	shiftLk bool   // Lock is Shift_Lock rather than Caps_Lock
}

const (
	x11Shift   = 1 << 0
	x11Lock    = 1 << 1
	x11Control = 1 << 2
)

func newX11Keymap(min uint8, per int, syms []uint32, modmap [8][]uint8) x11Keymap {
	k := x11Keymap{min: min, per: per, syms: syms}
	for m, codes := range modmap {
		for _, kc := range codes {
			for _, s := range k.column(kc) {
				bit := uint16(1) << m
				switch {
				case m == 1 && s == 0xffe6: // Shift_Lock
					k.shiftLk = true
				case m < 3:
				case s == 0xffe9 || s == 0xffea || s == 0xffe7 || s == 0xffe8: // Alt, Meta
					k.alt |= bit
				case s == 0xffeb || s == 0xffec: // Super
					k.super |= bit
				case s == 0xff7f: // Num_Lock
					k.num |= bit
				case s == 0xff7e: // Mode_switch
					k.mode |= bit
				case s == 0xfe03: // ISO_Level3_Shift
					k.level3 |= bit
				}
			}
		}
	}
	// AltGr often shares its modifier with Mode_switch; it is then not Alt.
	k.alt &^= k.level3 | k.mode
	return k
}

// column returns a keycode's keysyms.
func (k *x11Keymap) column(kc uint8) []uint32 {
	if kc < k.min || k.per == 0 {
		return nil
	}
	i := int(kc-k.min) * k.per
	if i+k.per > len(k.syms) {
		return nil
	}
	return k.syms[i : i+k.per]
}

// mods converts an X modifier state to Mods.
func (k *x11Keymap) mods(state uint16) Mods {
	var m Mods
	if state&x11Shift != 0 {
		m |= ModShift
	}
	if state&x11Control != 0 {
		m |= ModCtrl
	}
	if k.alt != 0 && state&k.alt != 0 {
		m |= ModAlt
	}
	if k.super != 0 && state&k.super != 0 {
		m |= ModSuper
	}
	if state&x11Lock != 0 && !k.shiftLk {
		m |= ModCapsLock
	}
	if k.num != 0 && state&k.num != 0 {
		m |= ModNumLock
	}
	return m
}

// pair returns the two keysyms (unshifted, shifted) of a group and level
// pair of a keycode, with a lone letter split into its two cases.
func (k *x11Keymap) pair(col []uint32, i int) (uint32, uint32) {
	get := func(j int) uint32 {
		if j < len(col) {
			return col[j]
		}
		return 0
	}
	a, b := get(i), get(i+1)
	if b == 0 {
		lo, up := x11Lower(a), xkb.ToUpper(a)
		if lo != up {
			return lo, up
		}
		return a, a
	}
	return a, b
}

// group picks the group of a state: XKB servers put it in bits 13 and
// 14, core servers have Mode_switch.
func (k *x11Keymap) group(state uint16) int {
	if g := int(state>>13) & 3; g != 0 {
		return g
	}
	if k.mode != 0 && state&k.mode != 0 {
		return 1
	}
	return 0
}

// levels returns the keysym pair for a keycode under state's group and
// level three.
func (k *x11Keymap) levels(kc uint8, state uint16) (uint32, uint32) {
	col := k.column(kc)
	// Columns as XKB lays out the core mapping: G1L1 G1L2 G2L1 G2L2
	// G1L3 G1L4 G2L3 G2L4, then groups three and four. This is a
	// heuristic: it is what Xorg's XKB writes when groups one and two
	// both have four levels (the common case with AltGr layouts). A key
	// whose first group has two levels and second has four shifts the
	// columns, and its level-three symbols can come out wrong; reading
	// the real layout needs the XKB extension, which this slice skips.
	starts := [4]int{0, 2, 8, 10}
	g := k.group(state)
	i := starts[g]
	if k.level3 != 0 && state&k.level3 != 0 && g < 2 {
		if a, b := k.pair(col, 4+2*g); a != 0 || b != 0 {
			return a, b
		}
	}
	if a, b := k.pair(col, i); a != 0 || b != 0 || g == 0 {
		return a, b
	}
	return k.pair(col, 0) // an empty group falls back to the first
}

// base is the keysym for KeyEvent.Key: the key's unshifted symbol in the
// current group.
func (k *x11Keymap) base(kc uint8, state uint16) uint32 {
	a, _ := k.levels(kc, state&^(x11Shift|x11Lock|k.level3))
	return a
}

// key is the Key of a keycode under state (see linuxKey).
func (k *x11Keymap) key(kc uint8, state uint16) Key {
	return linuxKey(uint32(max(kc, 8))-8, func(code uint32, group int) uint32 {
		s := state
		if group >= 0 {
			s = uint16(group) << 13
		}
		return k.base(uint8(code+8), s)
	})
}

// lookup is the keysym a key types under state.
func (k *x11Keymap) lookup(kc uint8, state uint16) uint32 {
	a, b := k.levels(kc, state)
	shift := state&x11Shift != 0
	lock := state&x11Lock != 0
	switch {
	case x11Keypad(b):
		// XKB's type KEYPAD: Num Lock types, and Shift turns that off but
		// does not type by itself. (The core protocol's rule would.)
		if k.num == 0 || state&k.num == 0 || shift || (lock && k.shiftLk) {
			return a
		}
		return b
	case x11KeypadNav(a) && a != b:
		// A keypad key whose second keysym is no keypad one: the decimal
		// key of the French (OSS, BÉPO) and other layouts, KP_Delete and
		// "." or ",". XKB's type FOUR_LEVEL_MIXED_KEYPAD: Num Lock or
		// Shift gives the second, both together the first.
		if (k.num != 0 && state&k.num != 0) != (shift || (lock && k.shiftLk)) {
			return b
		}
		return a
	case !shift && !lock:
		return a
	case !shift && lock && !k.shiftLk:
		return xkb.ToUpper(a)
	case shift && lock && !k.shiftLk:
		return xkb.ToUpper(b)
	default:
		return b
	}
}

// layout is the KeyLayout of a keycode under state.
func (k *x11Keymap) layout(kc uint8, state uint16, pressed bool) KeyLayout {
	pos := KeyUnknown
	if kc >= 8 {
		pos = evdevPosition(uint32(kc) - 8)
	}
	return layoutOf(pos, k.mods(state), pressed, func(m Mods, others bool) rune {
		s := state & (3<<13 | k.mode) // the group
		if others {
			s |= state & k.level3
		}
		if m&ModShift != 0 {
			s |= x11Shift
		}
		if m&ModCapsLock != 0 {
			s |= x11Lock
		}
		if m&ModNumLock != 0 {
			s |= k.num
		}
		return xkb.Rune(k.lookup(kc, s))
	})
}

func x11Keypad(s uint32) bool { return s >= 0xff80 && s <= 0xffbd }

// x11KeypadNav reports the keypad's keysyms without Num Lock, KP_Home to
// KP_Delete.
func x11KeypadNav(s uint32) bool { return s >= 0xff95 && s <= 0xff9f }

// x11Lower is the lower-case keysym of a letter, or sym.
func x11Lower(sym uint32) uint32 {
	r := xkb.Rune(sym)
	if r == 0 || !unicode.IsUpper(r) {
		return sym
	}
	l := unicode.ToLower(r)
	if l == r {
		return sym
	}
	return xkb.KeysymFromRune(l)
}

// x11ScaleFromResources reads Xft.dpi from RESOURCE_MANAGER text and
// returns dpi/96, rounded to a 24th, or 1 when it is missing or odd.
func x11ScaleFromResources(res string) float64 {
	for line := range strings.SplitSeq(res, "\n") {
		name, val, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) != "Xft.dpi" {
			continue
		}
		dpi, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
		if err != nil || dpi < 24 || dpi > 960 {
			return 1
		}
		return math.Round(dpi/96*24) / 24
	}
	return 1
}
