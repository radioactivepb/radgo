package xkb

import (
	"sync"
	"unicode"
)

//go:generate bash -c "go run gen_keysyms.go /usr/include/X11/{keysymdef,XF86keysym,Sunkeysym,DECkeysym,HPkeysym}.h"

// runeKeysym maps characters back to legacy keysyms, built on first use.
var (
	runeKeysym     map[rune]uint32
	runeKeysymOnce sync.Once
)

// KeysymFromRune returns the keysym for a character: the Latin-1 or legacy
// keysym when one exists, otherwise the Unicode keysym 0x01000000+r.
// Legacy keysyms whose character keysymdef.h calls approximate (Rune still
// maps them) are never returned, as in libxkbcommon's xkb_utf32_to_keysym:
// KeysymFromRune('─') is 0x9f1 (horizlinescan5), not 0x8a3, and
// KeysymFromRune('•') is 0x1002022, not 0xae6.
func KeysymFromRune(r rune) uint32 {
	if (r >= 0x20 && r <= 0x7e) || (r >= 0xa0 && r <= 0xff) {
		return uint32(r)
	}
	runeKeysymOnce.Do(func() {
		m := make(map[rune]uint32, len(keysymRune))
		for k, v := range keysymRune {
			if keysymApprox[k] {
				continue
			}
			if old, ok := m[v]; !ok || k < old {
				m[v] = k
			}
		}
		runeKeysym = m
	})
	if k, ok := runeKeysym[r]; ok {
		return k
	}
	return 0x01000000 + uint32(r)
}

// ToUpper returns the upper-case keysym for sym, or sym itself. Clients
// apply it when Caps Lock is on and the key's type did not consume Lock,
// as libxkbcommon does. Georgian letters stay as they are: their capitals
// are for headings, and keyboards do not type them.
func ToUpper(sym uint32) uint32 {
	r := Rune(sym)
	if r == 0 || r >= 0x10d0 && r <= 0x10ff || !unicode.IsLower(r) {
		return sym
	}
	u := unicode.ToUpper(r)
	if u == r {
		return sym
	}
	return KeysymFromRune(u)
}

// IsModifier reports whether sym is a modifier key such as Shift_L,
// Caps_Lock or ISO_Level3_Shift. Modifier keys do not auto-repeat.
func IsModifier(sym uint32) bool {
	return (sym >= 0xffe1 && sym <= 0xffee) || (sym >= 0xfe01 && sym <= 0xfe13) || sym == 0xff7e || sym == 0xff7f
}
