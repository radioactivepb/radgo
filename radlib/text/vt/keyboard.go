package vt

import "strconv"

// The kitty keyboard protocol's progressive enhancement flags
// (https://sw.kovidgoyal.net/kitty/keyboard-protocol/).
const (
	KeyDisambiguate uint8 = 1 << iota // Esc, Ctrl+key, Alt+key as CSI u
	KeyEventTypes                     // report repeats and releases
	KeyAlternates                     // report shifted and base-layout keys
	KeyAllAsEscapes                   // text keys and modifiers as CSI u too
	KeyText                           // embed the text a key types

	keyFlagsMask = KeyDisambiguate | KeyEventTypes | KeyAlternates | KeyAllAsEscapes | KeyText
)

// keyStackSize is how many pushed flag sets a screen remembers; a push
// onto a full stack drops the oldest.
const keyStackSize = 8

// keyFlags is one screen's kitty keyboard state: the flags in effect and
// the ones pushed before them. The main and the alternate screen each have
// their own, so an editor on the alternate screen can't leave the shell's
// keyboard changed.
type keyFlags struct {
	cur   uint8
	saved [keyStackSize]uint8
	n     int
}

func (k *keyFlags) push(flags uint8) {
	if k.n == keyStackSize {
		copy(k.saved[:], k.saved[1:])
		k.n--
	}
	k.saved[k.n] = k.cur
	k.n++
	k.cur = flags
}

// pop takes n entries off; popping more than there are resets the flags.
func (k *keyFlags) pop(n int) {
	for ; n > 0; n-- {
		if k.n == 0 {
			k.cur = 0
			return
		}
		k.n--
		k.cur = k.saved[k.n]
	}
}

// keyStack returns the keyboard state of the screen in use.
func (s *Screen) keyStack() *keyFlags {
	if s.modes.AltScreen {
		return &s.keys[1]
	}
	return &s.keys[0]
}

// syncKeyFlags copies the current screen's flags into Modes, after a
// change or a switch between the screens.
func (s *Screen) syncKeyFlags() { s.modes.KeyFlags = s.keyStack().cur }

// resetKeyboard drops both screens' kitty flags and stacks and xterm's
// modifyOtherKeys, on RIS and DECSTR.
func (s *Screen) resetKeyboard() {
	s.keys = [2]keyFlags{}
	s.modes.KeyFlags = 0
	s.modes.ModifyOtherKeys = 0
}

// kittyKeyboard handles the CSI ... u forms of the kitty keyboard
// protocol: "> flags" pushes, "< n" pops, "= flags ; mode" sets and "?"
// asks.
func (s *Screen) kittyKeyboard(p *params, private byte) {
	k := s.keyStack()
	switch private {
	case '?':
		s.send("\x1b[?" + strconv.Itoa(int(k.cur)) + "u")
		return
	case '>':
		k.push(uint8(p.get(0, 0) & int(keyFlagsMask)))
	case '<':
		k.pop(p.get(0, 1))
	case '=':
		flags := uint8(p.get(0, 0) & int(keyFlagsMask))
		switch p.get(1, 1) {
		case 1:
			k.cur = flags
		case 2:
			k.cur |= flags
		case 3:
			k.cur &^= flags
		}
	}
	s.syncKeyFlags()
}

// modifyOtherKeys handles xterm's CSI > 4 ; level m (and CSI > 4 n, which
// turns it off): at level 1 or 2 modified keys that have no code of their
// own are sent as CSI 27 ; modifiers ; code ~.
func (s *Screen) modifyOtherKeys(p *params, final byte) {
	if p.n == 0 || p.vals[0] != 4 {
		s.unknown()
		return
	}
	level := 0
	if final == 'm' && p.n > 1 {
		level = p.vals[1]
	}
	if level >= 0 && level <= 2 {
		s.modes.ModifyOtherKeys = uint8(level)
	}
}
