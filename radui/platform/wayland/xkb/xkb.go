// Package xkb reads the text keymaps Wayland compositors send and maps key
// presses to keysyms and characters. It covers what a typical client needs:
// keycodes, key types, multiple groups (layouts) and virtual modifiers. It
// does not do compose sequences or dead keys; package compose does.
//
// # When to use it
//
// Apps should not import this package: package window turns keyboard events
// into KeyEvent and TextEvent on every platform. Use it when working on the
// Wayland backend of window, or in a tool that reads wl_keyboard keymaps.
// It is a reader for the keymap text compositors send, not an xkbcommon
// replacement: it keeps no modifier state (the compositor sends the
// current modifiers, and the caller passes them to Lookup) and has no
// compose or dead-key logic.
//
// # Quick start
//
// Parse the keymap text the compositor sent, then look keys up as events
// arrive (Example has a complete program):
//
//	km, err := xkb.Parse(keymapText) // from wl_keyboard.keymap
//	if err != nil {
//		return err
//	}
//	sym, consumed := km.Lookup(evdevCode, group, mods)
//	r := xkb.Rune(sym) // the character, or 0
//
// A Keymap is read-only after Parse and may be used from several
// goroutines. The functions in this package are pure and are safe for
// concurrent use.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package xkb

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Real modifier bits, as in wl_keyboard.modifiers.
const (
	ModShift   = 1 << 0
	ModLock    = 1 << 1
	ModControl = 1 << 2
	ModMod1    = 1 << 3
	ModMod2    = 1 << 4
	ModMod3    = 1 << 5
	ModMod4    = 1 << 6
	ModMod5    = 1 << 7
)

var realMods = map[string]uint32{
	"shift": ModShift, "lock": ModLock, "control": ModControl,
	"mod1": ModMod1, "mod2": ModMod2, "mod3": ModMod3, "mod4": ModMod4, "mod5": ModMod5,
}

// Defaults used when the keymap doesn't let us work out a virtual modifier.
var defaultVMods = map[string]uint32{
	"numlock": ModMod2, "alt": ModMod1, "meta": ModMod1, "super": ModMod4,
	"hyper": ModMod4, "levelthree": ModMod5, "levelfive": ModMod3,
}

type keyType struct {
	mods    uint32
	entries []typeEntry
	levels  int
}

type typeEntry struct {
	mods  uint32
	level int // 0-based
}

func (t *keyType) level(mods uint32) int {
	eff := mods & t.mods
	for _, e := range t.entries {
		if e.mods == eff {
			return e.level
		}
	}
	return 0
}

type key struct {
	groups    [][]uint32 // keysyms per group per level
	typeNames []string   // explicit type per group, "" = automatic
	types     []*keyType
}

// Keymap is a compiled keymap, made by Parse. A nil *Keymap is valid: Lookup
// returns 0 for every key. It is not modified after Parse.
type Keymap struct {
	keys map[uint32]*key // by xkb keycode (evdev + 8)
}

// Lookup returns the keysym for an evdev keycode (the code from
// wl_keyboard.key, which Lookup offsets to the keymap's own numbering) in
// the given group (layout index; a group the key lacks wraps round to the
// groups it has) with the given real modifiers (the Mod bits), or 0 for a
// key the keymap does not map, plus the modifiers that were used up choosing
// the level. Consumed modifiers should not also be treated as shortcuts:
// with AltGr mapped to Mod5, AltGr+Q gives "@" and Mod5 is consumed.
func (k *Keymap) Lookup(evdev uint32, group uint32, mods uint32) (sym, consumed uint32) {
	if k == nil {
		return 0, 0
	}
	kk := k.keys[evdev+8]
	if kk == nil || len(kk.groups) == 0 {
		return 0, 0
	}
	g := int(group % uint32(len(kk.groups))) // int(group) is negative on 32-bit
	syms := kk.groups[g]
	if len(syms) == 0 {
		syms, g = kk.groups[0], 0
	}
	// A key can define a later group and leave the first one empty
	// (symbols[Group2] only), so the fallback can be empty too: that key
	// has nothing in this group, as in libxkbcommon.
	if len(syms) == 0 {
		return 0, 0
	}
	t := kk.types[g]
	lvl := t.level(mods)
	if lvl >= len(syms) {
		lvl = 0
	}
	return syms[lvl], t.mods
}

// Rune returns the character a keysym produces, or 0. The keypad's keysyms
// count: KP_7 is '7', KP_Decimal '.', KP_Add '+'. KP_Enter, KP_Tab and the
// keypad's arrows (Num Lock off) give 0, as Return, Tab and the arrows do.
func Rune(sym uint32) rune {
	switch {
	case sym == 0:
		return 0
	case sym >= 0x20 && sym <= 0x7e, sym >= 0xa0 && sym <= 0xff:
		return rune(sym)
	case sym >= 0x01000100 && sym <= 0x0110ffff:
		return rune(sym - 0x01000000)
	case sym >= 0xffaa && sym <= 0xffb9, sym == 0xffbd:
		// KP_Multiply to KP_9 and KP_Equal are ASCII plus 0xff80. They are
		// not in keysymRune, which KeysymFromRune searches.
		return rune(sym & 0x7f)
	case sym == 0xff80: // KP_Space
		return ' '
	}
	return keysymRune[sym]
}

// interpret is what an interpret statement says of a keysym: the virtual
// modifier it stands for, and whether only on a key's first level.
type interpret struct {
	vmod   string
	level1 bool
}

// Parse compiles a keymap in xkb text v1 format, the form compositors send
// (see wl_keyboard.keymap and ReadKeymap in package wayland). It accepts what
// compositors produce and skips statements it does not understand, and
// assignments to a group past the fourth, XKB's limit. It returns
// an error only when the text defines no keycodes or no symbols.
func Parse(text string) (*Keymap, error) {
	p := &parser{toks: tokenize(text)}
	keycodes := map[string]uint32{}
	types := map[string]*keyType{}
	vmods := map[string]uint32{}
	interpretVMod := map[uint32]interpret{} // by keysym
	type symKey struct {
		name string
		k    *key
	}
	var symKeys []symKey
	modMap := map[string]uint32{} // key name -> real modifier

	for !p.eof() {
		t := p.next()
		switch strings.ToLower(t) {
		case "xkb_keycodes":
			p.skipUntil("{")
			p.block(func() {
				switch s := p.peek(); {
				case strings.HasPrefix(s, "<"):
					name := p.next()
					if p.accept("=") {
						if n, err := strconv.ParseUint(p.next(), 0, 32); err == nil {
							keycodes[name] = uint32(n)
						}
					}
				case strings.EqualFold(s, "alias"):
					p.next()
					a := p.next()
					p.accept("=")
					b := p.next()
					if n, ok := keycodes[b]; ok {
						keycodes[a] = n
					}
				}
				p.skipStatement()
			})
		case "xkb_types":
			p.skipUntil("{")
			p.block(func() {
				// "type.field = value;" sets a default and is skipped
				// like any other statement, as in compat (#212).
				if strings.EqualFold(p.peek(), "type") && p.peekAt(1) != "." {
					p.next()
					name := unquote(p.next())
					t := &keyType{levels: 1}
					p.expect("{")
					p.block(func() {
						switch strings.ToLower(p.peek()) {
						case "modifiers":
							p.next()
							p.accept("=")
							t.mods = p.modExpr(vmods)
						case "map":
							p.next()
							p.expect("[")
							p.vmodLost = false
							m := p.modExpr(vmods)
							lost := p.vmodLost
							p.expect("]")
							p.accept("=")
							lvl := parseLevel(p.next())
							// An entry naming a modifier with no
							// placeholder bit can never be matched
							// correctly; with that name dropped it
							// would match the wrong state, so skip it.
							if !lost {
								t.entries = append(t.entries, typeEntry{mods: m, level: lvl})
							}
							t.levels = max(t.levels, lvl+1)
						}
						p.skipStatement()
					})
					types[name] = t
					return
				} else if strings.EqualFold(p.peek(), "virtual_modifiers") {
					p.next()
					p.virtualMods(vmods)
				}
				p.skipStatement()
			})
		case "xkb_compatibility", "xkb_compat", "xkb_compatibility_map":
			p.skipUntil("{")
			p.block(func() {
				// "interpret.field = value;" sets a default and is
				// skipped like any other statement; only
				// "interpret SYM { ... };" is a block.
				if strings.EqualFold(p.peek(), "interpret") && p.peekAt(1) != "." {
					p.next()
					symName := p.next()
					for p.peek() != "{" && !p.eof() {
						p.next()
					}
					sym := KeysymFromName(strings.SplitN(symName, "+", 2)[0])
					p.expect("{")
					var in interpret
					p.block(func() {
						switch field := strings.ToLower(p.peek()); field {
						case "virtualmodifier", "virtualmod", "usemodmapmods", "usemodmap":
							p.next()
							p.accept("=")
							if v := strings.ToLower(p.next()); strings.HasPrefix(field, "virtual") {
								in.vmod = v
							} else {
								in.level1 = v == "level1" || v == "levelone"
							}
						}
						p.skipStatement()
					})
					if sym != 0 && in.vmod != "" {
						interpretVMod[sym] = in
					}
					return
				} else if strings.EqualFold(p.peek(), "virtual_modifiers") {
					p.next()
					p.virtualMods(vmods)
				}
				p.skipStatement()
			})
		case "xkb_symbols":
			p.skipUntil("{")
			p.block(func() {
				// "key.field = value;" (and any other "name.field")
				// sets a default: skip it, or "." is taken for a key
				// name and the next key is lost (#212).
				if p.peekAt(1) == "." {
					p.skipStatement()
					return
				}
				switch strings.ToLower(p.peek()) {
				case "key":
					p.next()
					name := p.next()
					k := &key{}
					p.expect("{")
					p.keyBody(k)
					symKeys = append(symKeys, symKey{name, k})
					return
				case "modifier_map":
					p.next()
					real := realMods[strings.ToLower(p.next())]
					p.expect("{")
					for !p.eof() && p.peek() != "}" {
						if s := p.next(); strings.HasPrefix(s, "<") {
							modMap[s] |= real
						}
					}
					p.expect("}")
				}
				p.skipStatement()
			})
		}
	}

	if len(keycodes) == 0 || len(symKeys) == 0 {
		return nil, fmt.Errorf("xkb: keymap has no keycodes or symbols")
	}

	// Work out which real modifier each virtual modifier stands for, the
	// way xkbcomp does: a key bound to a real modifier whose keysym's
	// interpret statement names a virtual modifier binds the two. With
	// useModMapMods=level1 that counts only for the key's very first
	// symbol: the right Alt key of "us,de" is Alt, and its AltGr in the
	// German group does not make Alt a part of LevelThree (#415).
	resolved := map[string]uint32{}
	for _, sk := range symKeys {
		real := modMap[sk.name]
		if real == 0 {
			continue
		}
		for g, syms := range sk.k.groups {
			for level, sym := range syms {
				if in, ok := interpretVMod[sym]; ok && (!in.level1 || g == 0 && level == 0) {
					resolved[in.vmod] |= real
				}
			}
		}
	}
	for name := range vmods {
		if r, ok := resolved[name]; ok {
			vmods[name] = r
		} else if vmods[name] == 0 {
			vmods[name] = defaultVMods[name]
		}
	}
	// Types were parsed before we knew the mapping; their virtual modifiers
	// were recorded as placeholders. Re-resolve them.
	for _, t := range types {
		t.mods = p.resolveMask(t.mods, vmods)
		for i := range t.entries {
			t.entries[i].mods = p.resolveMask(t.entries[i].mods, vmods)
		}
	}

	km := &Keymap{keys: map[uint32]*key{}}
	for _, sk := range symKeys {
		code, ok := keycodes[sk.name]
		if !ok {
			continue
		}
		k := sk.k
		k.types = make([]*keyType, len(k.groups))
		for g := range k.groups {
			name := ""
			if g < len(k.typeNames) {
				name = k.typeNames[g]
			}
			if name == "" && len(k.typeNames) > 0 && k.typeNames[0] != "" && len(k.typeNames) == 1 {
				name = k.typeNames[0] // "type=" without a group applies to all
			}
			t := types[name]
			if t == nil {
				t = autoType(k.groups[g], types)
			}
			k.types[g] = t
		}
		km.keys[code] = k
	}
	return km, nil
}

// Virtual modifiers are tracked as bits above the 8 real ones until the
// mapping is known. vmodBit assigns each name a placeholder bit. The
// table belongs to one Parse (radui-go issue #175): a package table
// leaked names from one keymap into the next and raced between
// concurrent calls. Only 24 bits are free; vmodBit returns 0 for a name
// past the 24th and sets p.vmodLost, so the caller can drop a type
// entry that would otherwise match with no modifier held.
func (p *parser) vmodBit(name string) uint32 {
	for i, n := range p.vmodOrder {
		if n == name {
			return 1 << (8 + i)
		}
	}
	if len(p.vmodOrder) >= 24 {
		p.vmodLost = true
		return 0
	}
	p.vmodOrder = append(p.vmodOrder, name)
	return 1 << (8 + len(p.vmodOrder) - 1)
}

func (p *parser) resolveMask(m uint32, vmods map[string]uint32) uint32 {
	out := m & 0xff
	for i, n := range p.vmodOrder {
		if m&(1<<(8+i)) != 0 {
			out |= vmods[n]
		}
	}
	return out
}

// autoType picks a key type the way xkbcomp does when none is given.
func autoType(syms []uint32, types map[string]*keyType) *keyType {
	get := func(name string, fallback *keyType) *keyType {
		if t := types[name]; t != nil {
			return t
		}
		return fallback
	}
	one := &keyType{levels: 1}
	two := &keyType{mods: ModShift, levels: 2, entries: []typeEntry{{ModShift, 1}}}
	alpha := &keyType{mods: ModShift | ModLock, levels: 2,
		entries: []typeEntry{{ModShift, 1}, {ModLock, 1}}}
	four := &keyType{mods: ModShift | ModMod5, levels: 4,
		entries: []typeEntry{{ModShift, 1}, {ModMod5, 2}, {ModShift | ModMod5, 3}}}
	fourAlpha := &keyType{mods: ModShift | ModLock | ModMod5, levels: 4,
		entries: []typeEntry{{ModShift, 1}, {ModLock, 1}, {ModMod5, 2}, {ModShift | ModMod5, 3},
			{ModLock | ModMod5, 3}}}
	fourSemi := &keyType{mods: ModShift | ModLock | ModMod5, levels: 4,
		entries: []typeEntry{{ModShift, 1}, {ModLock, 1}, {ModMod5, 2}, {ModShift | ModMod5, 3},
			{ModLock | ModMod5, 2}, {ModShift | ModLock | ModMod5, 3}}}

	n := len(syms)
	for n > 1 && syms[n-1] == 0 {
		n--
	}
	switch {
	case n <= 1:
		return get("ONE_LEVEL", one)
	case n == 2:
		if casePair(syms[0], syms[1]) {
			return get("ALPHABETIC", alpha)
		}
		if isKeypad(syms[0]) || isKeypad(syms[1]) {
			return get("KEYPAD", two)
		}
		return get("TWO_LEVEL", two)
	default:
		if casePair(syms[0], syms[1]) {
			if n >= 4 && casePair(syms[2], syms[3]) {
				return get("FOUR_LEVEL_ALPHABETIC", fourAlpha)
			}
			return get("FOUR_LEVEL_SEMIALPHABETIC", fourSemi)
		}
		if isKeypad(syms[0]) || isKeypad(syms[1]) {
			return get("FOUR_LEVEL_KEYPAD", four)
		}
		return get("FOUR_LEVEL", four)
	}
}

func casePair(lo, up uint32) bool {
	l, u := Rune(lo), Rune(up)
	return l != 0 && u != 0 && unicode.IsLower(l) && unicode.ToUpper(l) == u
}

func isKeypad(sym uint32) bool { return sym >= 0xff80 && sym <= 0xffbd }

func parseLevel(s string) int {
	s = strings.ToLower(s)
	s = strings.TrimPrefix(s, "level")
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return 0
	}
	return n - 1
}

// KeysymFromName returns the keysym with an X11 name ("a", "dead_acute",
// "Multi_key", "U00E9"), or 0.
func KeysymFromName(name string) uint32 {
	if v, ok := keysymByName[name]; ok {
		return v
	}
	if len(name) > 1 && (name[0] == 'U' || name[0] == 'u') {
		if v, err := strconv.ParseUint(name[1:], 16, 32); err == nil {
			if v < 0x100 {
				return uint32(v)
			}
			return 0x01000000 | uint32(v)
		}
	}
	if strings.HasPrefix(name, "0x") {
		if v, err := strconv.ParseUint(name[2:], 16, 32); err == nil {
			return uint32(v)
		}
	}
	if len(name) >= 1 && name[0] >= '0' && name[0] <= '9' && len(name) == 1 {
		return uint32(name[0])
	}
	return 0
}

func unquote(s string) string { return strings.Trim(s, `"`) }

// --- tokenizer and parser helpers ----------------------------------------

func tokenize(s string) []string {
	var toks []string
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '/', c == '#':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '"':
			j := i + 1
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			toks = append(toks, s[i:min(j+1, len(s))])
			i = j + 1
		case c == '<':
			j := strings.IndexByte(s[i:], '>')
			if j < 0 {
				return toks
			}
			toks = append(toks, s[i:i+j+1])
			i += j + 1
		case strings.IndexByte("{}[]();,=+!-.", c) >= 0:
			toks = append(toks, string(c))
			i++
		default:
			j := i
			for j < len(s) && (isIdent(s[j])) {
				j++
			}
			if j == i {
				j++ // unknown punctuation
			}
			toks = append(toks, s[i:j])
			i = j
		}
	}
	return toks
}

func isIdent(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

type parser struct {
	toks []string
	i    int
	// vmodOrder holds the virtual modifier names seen so far, in the
	// order of their placeholder bits; vmodLost is set when a name did
	// not get one (see vmodBit).
	vmodOrder []string
	vmodLost  bool
}

func (p *parser) eof() bool { return p.i >= len(p.toks) }

func (p *parser) peek() string {
	if p.eof() {
		return ""
	}
	return p.toks[p.i]
}

// peekAt returns the token n places after the current one, or "".
func (p *parser) peekAt(n int) string {
	if p.i+n >= len(p.toks) {
		return ""
	}
	return p.toks[p.i+n]
}

func (p *parser) next() string {
	t := p.peek()
	p.i++
	return t
}

func (p *parser) accept(t string) bool {
	if p.peek() == t {
		p.i++
		return true
	}
	return false
}

func (p *parser) expect(t string) { p.accept(t) }

func (p *parser) skipUntil(t string) {
	for !p.eof() && p.next() != t {
	}
}

// block calls item for each statement until the matching "}" and consumes
// it plus an optional ";". item must leave the cursor at or before the end
// of its statement; skipStatement finishes it.
func (p *parser) block(item func()) {
	for !p.eof() {
		if p.peek() == "}" {
			p.next()
			p.accept(";")
			return
		}
		start := p.i
		item()
		if p.i == start {
			p.skipStatement()
		}
	}
}

// skipStatement skips to just after the next ";" at this nesting level, or
// stops before a "}" that closes the enclosing block.
func (p *parser) skipStatement() {
	depth := 0
	for !p.eof() {
		switch p.peek() {
		case "{", "[", "(":
			depth++
		case "]", ")":
			depth--
		case "}":
			if depth == 0 {
				return
			}
			depth--
			if depth == 0 {
				p.next()
				p.accept(";")
				return
			}
		case ";":
			if depth == 0 {
				p.next()
				return
			}
		}
		p.next()
	}
}

func (p *parser) virtualMods(vmods map[string]uint32) {
	for !p.eof() && p.peek() != ";" {
		name := strings.ToLower(p.next())
		if name == "," {
			continue
		}
		p.vmodBit(name)
		if _, ok := vmods[name]; !ok {
			vmods[name] = 0
		}
		if p.accept("=") {
			// Explicit mapping, e.g. NumLock=Mod2 or =0x10.
			v := p.next()
			if n, err := strconv.ParseUint(v, 0, 32); err == nil {
				vmods[name] = uint32(n)
			} else if r, ok := realMods[strings.ToLower(v)]; ok {
				vmods[name] = r
			}
		}
	}
}

// modExpr parses "Shift+LevelThree", "None", "all" and so on. Virtual
// modifiers become placeholder bits resolved later.
func (p *parser) modExpr(vmods map[string]uint32) uint32 {
	var m uint32
	for !p.eof() {
		t := strings.ToLower(p.next())
		switch {
		case t == "none":
		case t == "all", t == "any":
			m |= 0xff
		default:
			if r, ok := realMods[t]; ok {
				m |= r
			} else {
				m |= p.vmodBit(t)
			}
		}
		if !p.accept("+") {
			break
		}
	}
	return m
}

// keyBody parses the inside of key <X> { ... };
func (p *parser) keyBody(k *key) {
	setGroup := func(g int, syms []uint32) {
		for len(k.groups) <= g {
			k.groups = append(k.groups, nil)
		}
		k.groups[g] = syms
	}
	setType := func(g int, name string) {
		for len(k.typeNames) <= g {
			k.typeNames = append(k.typeNames, "")
		}
		k.typeNames[g] = name
	}
	nextGroup := 0
	for !p.eof() {
		switch t := p.peek(); {
		case t == "}":
			p.next()
			p.accept(";")
			return
		case t == ",":
			p.next()
		case t == "[":
			setGroup(nextGroup, p.symList())
			nextGroup++
		default:
			name := strings.ToLower(p.next())
			group := -1
			if p.accept("[") {
				group = parseGroup(p.next())
				p.expect("]")
			}
			if !p.accept("=") {
				continue
			}
			if group >= maxGroups {
				// XKB has at most four groups (libxkbcommon refuses the
				// keymap); skip the value rather than size the key's
				// slices by an index from the text.
				name = ""
			}
			switch name {
			case "type":
				v := unquote(p.next())
				if group < 0 {
					setType(0, v)
				} else {
					setType(group, v)
				}
			case "symbols":
				if group < 0 {
					group = nextGroup
				}
				setGroup(group, p.symList())
				nextGroup = max(nextGroup, group+1)
			default:
				// actions, virtualMods, repeat, overlays...: skip the value.
				if p.peek() == "[" {
					p.skipBracket()
				} else {
					for !p.eof() && p.peek() != "," && p.peek() != "}" {
						p.next()
					}
				}
			}
		}
	}
}

// maxGroups is the number of groups XKB allows (XkbNumKbdGroups).
const maxGroups = 4

// parseGroup returns the 0-based index of a group name such as "Group2",
// 0 for a name it cannot read, or an index of at least maxGroups for one
// past the last group.
func parseGroup(s string) int {
	s = strings.TrimPrefix(strings.ToLower(s), "group")
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return 0
	}
	return n - 1
}

func (p *parser) symList() []uint32 {
	var out []uint32
	p.expect("[")
	for !p.eof() {
		t := p.next()
		switch t {
		case "]":
			return out
		case ",":
			continue
		case "{": // multiple keysyms per level: take the first
			first := uint32(0)
			for !p.eof() && p.peek() != "}" {
				if s := p.next(); s != "," && first == 0 {
					first = KeysymFromName(s)
				}
			}
			p.expect("}")
			out = append(out, first)
		default:
			out = append(out, KeysymFromName(t))
		}
	}
	return out
}

func (p *parser) skipBracket() {
	depth := 0
	for !p.eof() {
		switch p.next() {
		case "[":
			depth++
		case "]":
			depth--
			if depth == 0 {
				return
			}
		}
	}
}
