package xkb

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

//go:generate sh -c "go run gen_keysyms.go /usr/include/X11/{keysymdef,XF86keysym,Sunkeysym,DECkeysym,HPkeysym}.h"

// Keysym is an X keysym: the symbol a key produces at a given level.
type Keysym uint32

// NoSymbol is the empty keysym.
const NoSymbol Keysym = 0

// A few keysyms the package itself relies on.
const (
	KeyBackSpace Keysym = 0xff08
	KeyTab       Keysym = 0xff09
	KeyReturn    Keysym = 0xff0d
	KeyEscape    Keysym = 0xff1b
	KeyDelete    Keysym = 0xffff
	KeyKPSpace   Keysym = 0xff80
	KeyKPEqual   Keysym = 0xffbd
)

type keysymEntry struct {
	name string
	sym  uint32
	ucs  int32
}

// tables are immutable lookup indexes built once from keysymTable.
type tables struct {
	byName   map[string]Keysym
	byNameCI map[string]Keysym
	name     map[Keysym]string
	toRune   map[Keysym]rune
	fromRune map[rune]Keysym
}

var (
	tablesOnce sync.Once
	tbl        *tables
)

func lookup() *tables {
	tablesOnce.Do(func() {
		t := &tables{
			byName:   make(map[string]Keysym, len(keysymTable)),
			byNameCI: make(map[string]Keysym, len(keysymTable)),
			name:     make(map[Keysym]string, len(keysymTable)),
			toRune:   make(map[Keysym]rune),
			fromRune: make(map[rune]Keysym),
		}
		for _, e := range keysymTable {
			k := Keysym(e.sym)
			t.byName[e.name] = k
			if _, ok := t.byNameCI[strings.ToLower(e.name)]; !ok {
				t.byNameCI[strings.ToLower(e.name)] = k
			}
			if _, ok := t.name[k]; !ok {
				t.name[k] = e.name
			}
			if e.ucs != 0 && (k < 0x20 || k > 0xff) {
				if _, ok := t.toRune[k]; !ok {
					t.toRune[k] = rune(e.ucs)
				}
				if _, ok := t.fromRune[rune(e.ucs)]; !ok {
					t.fromRune[rune(e.ucs)] = k
				}
			}
		}
		tbl = t
	})
	return tbl
}

// KeysymFromName parses a keysym name as written in keymaps: a name from
// the X headers ("a", "EuroSign", "XF86AudioMute"), "Uxxxx" for a Unicode
// code point, or a hexadecimal value ("0x1008ff13").
func KeysymFromName(s string) (Keysym, bool) {
	t := lookup()
	if k, ok := t.byName[s]; ok {
		return k, true
	}
	if len(s) >= 2 && (s[0] == 'U' || s[0] == 'u') {
		if v, err := strconv.ParseUint(s[1:], 16, 32); err == nil && v <= unicode.MaxRune {
			// Like libxkbcommon: Latin-1 maps directly, everything else
			// to the Unicode keysym range even when a legacy keysym exists.
			if (v >= 0x20 && v <= 0x7e) || (v >= 0xa0 && v <= 0xff) {
				return Keysym(v), true
			}
			return Keysym(0x01000000 + v), true
		}
	}
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		if v, err := strconv.ParseUint(s[2:], 16, 32); err == nil {
			return Keysym(v), true
		}
	}
	if strings.EqualFold(s, "NoSymbol") {
		return NoSymbol, true
	}
	if k, ok := t.byNameCI[strings.ToLower(s)]; ok {
		return k, true
	}
	return NoSymbol, false
}

// Name returns the canonical name of k, or "Uxxxx" or "0x..." when it has
// none.
func (k Keysym) Name() string {
	if k == NoSymbol {
		return "NoSymbol"
	}
	if n, ok := lookup().name[k]; ok {
		return n
	}
	if k >= 0x01000100 && k <= 0x0110ffff {
		return fmt.Sprintf("U%04X", uint32(k)-0x01000000)
	}
	return fmt.Sprintf("0x%08x", uint32(k))
}

func (k Keysym) String() string { return k.Name() }

// KeysymFromRune returns the keysym for a character: the Latin-1 or legacy
// keysym when one exists, otherwise the Unicode keysym 0x01000000+r.
func KeysymFromRune(r rune) Keysym {
	if (r >= 0x20 && r <= 0x7e) || (r >= 0xa0 && r <= 0xff) {
		return Keysym(r)
	}
	if k, ok := lookup().fromRune[r]; ok {
		return k
	}
	return Keysym(0x01000000 + r)
}

// Rune returns the character k types, or 0 if it types none. Control keys
// with ASCII meanings (BackSpace, Tab, Return, Escape, Delete) and keypad
// keys map to their ASCII codes.
func (k Keysym) Rune() rune {
	switch {
	case (k >= 0x20 && k <= 0x7e) || (k >= 0xa0 && k <= 0xff):
		return rune(k)
	case k == KeyKPSpace:
		return ' '
	case k >= KeyBackSpace && k <= 0xff0b, // BackSpace, Tab, Linefeed, Clear
		k >= 0xffaa && k <= 0xffb9, // KP_Multiply .. KP_9
		k == KeyReturn, k == KeyEscape, k == KeyDelete,
		k == 0xff89, k == 0xff8d, k == KeyKPEqual: // KP_Tab, KP_Enter
		return rune(k & 0x7f)
	case k >= 0x01000100 && k <= 0x0110ffff:
		r := rune(k - 0x01000000)
		if r >= 0xd800 && r <= 0xdfff {
			return 0
		}
		return r
	}
	return lookup().toRune[k]
}

// IsKeypad reports whether k is a keypad keysym.
func (k Keysym) IsKeypad() bool { return k >= KeyKPSpace && k <= KeyKPEqual }

// IsModifier reports whether k is a modifier key such as Shift_L or
// ISO_Level3_Shift.
func (k Keysym) IsModifier() bool {
	return (k >= 0xffe1 && k <= 0xffee) || (k >= 0xfe01 && k <= 0xfe13) || k == 0xff7e || k == 0xff7f
}

// ToUpper returns the upper-case form of k, or k itself.
func (k Keysym) ToUpper() Keysym {
	r := k.Rune()
	if r == 0 || !unicode.IsLower(r) {
		return k
	}
	u := unicode.ToUpper(r)
	if u == r {
		return k
	}
	return KeysymFromRune(u)
}

// ToLower returns the lower-case form of k, or k itself.
func (k Keysym) ToLower() Keysym {
	r := k.Rune()
	if r == 0 || !unicode.IsUpper(r) {
		return k
	}
	l := unicode.ToLower(r)
	if l == r {
		return k
	}
	return KeysymFromRune(l)
}

// isLower and isUpper follow libxkbcommon: a keysym counts only if it has
// a distinct counterpart in the other case.
func (k Keysym) isLower() bool { return k.ToUpper() != k }
func (k Keysym) isUpper() bool { return k.ToLower() != k }
