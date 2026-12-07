package xkb

import "strings"

// ModIndex returns the index of a named modifier, or -1. Names match
// case-insensitively: real modifiers ("Shift", "Control", "Mod1") and the
// keymap's virtual modifiers ("Alt", "Super", "LevelThree", "NumLock").
func (km *Keymap) ModIndex(name string) int {
	for i, m := range km.mods {
		if strings.EqualFold(m, name) {
			return i
		}
	}
	return -1
}

// ModNames returns the modifier names by index.
func (km *Keymap) ModNames() []string { return append([]string(nil), km.mods...) }

// RealMods converts a modifier mask, which may contain virtual modifiers,
// to the real modifiers it stands for.
func (km *Keymap) RealMods(mask uint32) uint32 {
	real := mask & 0xff
	for i := 8; i < len(km.mapping) && i < 32; i++ {
		if mask&(1<<i) != 0 {
			real |= km.mapping[i]
		}
	}
	return real
}

// Keycode returns the keycode of a key name such as "AC01".
func (km *Keymap) Keycode(name string) (uint32, bool) {
	c, ok := km.keycodes[name]
	return c, ok
}

// NumGroups returns the number of groups (layouts) of a key.
func (km *Keymap) NumGroups(keycode uint32) int {
	if k := km.keys[keycode]; k != nil {
		return len(k.groups)
	}
	return 0
}

// GroupNames returns the layout names, such as "English (US)".
func (km *Keymap) GroupNames() []string { return append([]string(nil), km.groupNames...) }

// Repeats reports whether a key should auto-repeat. Keys that do not say
// repeat unless they carry a modifier keysym.
func (km *Keymap) Repeats(keycode uint32) bool {
	k := km.keys[keycode]
	if k == nil {
		return false
	}
	if k.repeat >= 0 {
		return k.repeat == 1
	}
	for _, g := range k.groups {
		for _, syms := range g.levels {
			for _, s := range syms {
				if s.IsModifier() {
					return false
				}
			}
		}
	}
	return true
}

// resolve returns the group, level and consumed real modifiers for a key
// under the given real modifiers and effective group.
func (km *Keymap) resolve(k *key, real uint32, group int) (g *keyGroup, level int, consumed uint32) {
	n := len(k.groups)
	if n == 0 {
		return nil, 0, 0
	}
	if group < 0 {
		group = 0
	}
	if group >= n {
		switch k.outOfRange {
		case groupClamp:
			group = n - 1
		case groupRedirect:
			group = k.redirect
			if group >= n {
				group = 0
			}
		default:
			group %= n
		}
	}
	g = &k.groups[group]
	t := g.typ
	tmask := km.RealMods(t.mods)
	active := real & tmask
	for _, e := range t.entries {
		em := km.RealMods(e.mods)
		if e.mods != 0 && em == 0 {
			continue // its virtual modifiers are not bound to anything
		}
		if em == active {
			return g, e.level, tmask &^ km.RealMods(e.preserve)
		}
	}
	return g, 0, tmask
}

// KeySyms returns the keysyms of a key for a modifier mask (indices as in
// ModIndex, virtual modifiers allowed) and a group, with no Caps Lock
// transformation.
func (km *Keymap) KeySyms(keycode uint32, mods uint32, group int) []Keysym {
	k := km.keys[keycode]
	if k == nil {
		return nil
	}
	g, lvl, _ := km.resolve(k, km.RealMods(mods), group)
	if g == nil || lvl >= len(g.levels) {
		return nil
	}
	return g.levels[lvl]
}

// State tracks modifier and group state for a keymap. On Wayland, feed it
// every wl_keyboard.modifiers event with UpdateMask.
type State struct {
	km                         *Keymap
	depressed, latched, locked uint32
	group                      int
}

// NewState returns a state with no modifiers active.
func NewState(km *Keymap) *State { return &State{km: km} }

// Keymap returns the state's keymap.
func (s *State) Keymap() *Keymap { return s.km }

// UpdateMask sets the modifier masks and the effective group, as reported
// by wl_keyboard.modifiers.
func (s *State) UpdateMask(depressed, latched, locked, group uint32) {
	s.depressed, s.latched, s.locked = depressed, latched, locked
	s.group = int(group)
}

// Mods returns the effective modifier mask.
func (s *State) Mods() uint32 { return s.depressed | s.latched | s.locked }

// Group returns the effective group.
func (s *State) Group() int { return s.group }

// ModActive reports whether a named modifier is in effect. A virtual
// modifier is active when any real modifier it maps to is.
func (s *State) ModActive(name string) bool {
	i := s.km.ModIndex(name)
	if i < 0 {
		return false
	}
	want := s.km.RealMods(1 << i)
	return want != 0 && s.km.RealMods(s.Mods())&want != 0
}

// Syms returns the keysyms a key produces now, without Caps Lock
// transformation. keycode is an XKB keycode (evdev code + 8).
func (s *State) Syms(keycode uint32) []Keysym {
	return s.km.KeySyms(keycode, s.Mods(), s.group)
}

// Sym returns the single keysym a key produces now, applying the Caps
// Lock transformation when Lock is active and the key's type does not use
// it. Keys with zero or several keysyms return NoSymbol.
func (s *State) Sym(keycode uint32) Keysym {
	sym, _ := s.sym(keycode)
	return sym
}

func (s *State) sym(keycode uint32) (Keysym, uint32) {
	k := s.km.keys[keycode]
	if k == nil {
		return NoSymbol, 0
	}
	real := s.km.RealMods(s.Mods())
	g, lvl, consumed := s.km.resolve(k, real, s.group)
	if g == nil || lvl >= len(g.levels) || len(g.levels[lvl]) != 1 {
		return NoSymbol, consumed
	}
	sym := g.levels[lvl][0]
	if real&(1<<ModLock) != 0 && consumed&(1<<ModLock) == 0 {
		sym = sym.ToUpper()
	}
	return sym, consumed
}

// Text returns the text a key press types now, applying Caps Lock and
// Control transformations, or "" for keys that type nothing.
func (s *State) Text(keycode uint32) string {
	sym, consumed := s.sym(keycode)
	if sym == NoSymbol {
		syms := s.Syms(keycode)
		if len(syms) < 2 {
			return ""
		}
		var b strings.Builder
		for _, k := range syms {
			if r := k.Rune(); r != 0 {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	r := sym.Rune()
	if r == 0 {
		return ""
	}
	real := s.km.RealMods(s.Mods())
	if real&(1<<ModControl) != 0 && consumed&(1<<ModControl) == 0 {
		if r > 0x7f {
			// Like libxkbcommon, let Ctrl+key work on non-Latin layouts
			// by borrowing the key's symbol from a Latin group.
			if l := s.latinFallback(keycode, real); l != 0 {
				r = l
			}
		}
		switch {
		case (r >= '@' && r < 0x7f) || r == ' ':
			r &= 0x1f
		case r == '2':
			r = 0
		case r >= '3' && r <= '7':
			r = 0x1b + (r - '3')
		case r == '8':
			r = 0x7f
		case r == '/':
			r = 0x1f
		}
	}
	if r == 0 {
		return "" // libxkbcommon cannot return NUL either
	}
	return string(r)
}

// Consumed returns the real modifiers the key's type used to pick the
// current level. Shortcut matching usually ignores these.
func (s *State) Consumed(keycode uint32) uint32 {
	k := s.km.keys[keycode]
	if k == nil {
		return 0
	}
	_, _, c := s.km.resolve(k, s.km.RealMods(s.Mods()), s.group)
	return c
}

// latinFallback returns the ASCII character the key types in the first
// group that has one at the same modifiers, or 0.
func (s *State) latinFallback(keycode, real uint32) rune {
	k := s.km.keys[keycode]
	for gi := range k.groups {
		g, lvl, _ := s.km.resolve(k, real, gi)
		if g == nil || lvl >= len(g.levels) || len(g.levels[lvl]) != 1 {
			continue
		}
		if r := g.levels[lvl][0].Rune(); r >= 0x20 && r < 0x7f {
			return r
		}
	}
	return 0
}
