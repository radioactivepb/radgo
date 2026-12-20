package window

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"unicode/utf8"
)

// ErrBadShortcut is returned, wrapped with the input, by ParseShortcut
// for a string it can't read.
var ErrBadShortcut = errors.New("window: bad shortcut")

// Shortcut is a key with the exact modifiers that must be held. The zero
// Shortcut is no shortcut: it formats as "" and matches nothing.
type Shortcut struct {
	// Mods are the modifiers that must be held, no more and no fewer
	// (Caps Lock and Num Lock aside).
	Mods Mods
	// Key is the key that must be pressed.
	Key Key
	// Plus is true when the key was written as "+" or "Plus" (Key is then
	// KeyEqual, the key "+" is typed on in US layouts). Such a shortcut
	// also matches Shift+Equal and the keypad plus; see Match.
	Plus bool
}

// ParseShortcut reads a shortcut such as "Primary+S", "Primary+Shift+Z",
// "Ctrl+Tab", "Alt+F4", "F5", "⌘S" or "⇧⌘S".
//
// Modifier names, any case, joined to each other and to the key with
// "+": Primary (ModPrimary: Command on macOS, Control elsewhere), Ctrl or
// Control (ModCtrl), Shift (ModShift), Alt, Option or Opt (ModAlt), and
// Super, Cmd, Command, Win or Meta (ModSuper). The macOS glyphs ⌃ ⇧ ⌥ ⌘
// may come first, with no "+" after them. Ctrl always means the Control
// key, also on macOS; write Primary for "Command on a Mac, Control
// elsewhere". Primary and Ctrl name the same key on Linux and Windows,
// so "Primary+Ctrl+F" collapses to Ctrl+F there (and is Ctrl+Command+F on
// macOS). Naming one modifier twice ("Ctrl+Control+S") is an error.
//
// The key is any name ParseKey takes or one of the Apple key glyphs
// String writes on macOS (⌫ ⌦ ⎋ ↩ ⌤ ⇥ ⇞ ⇟ ↖ ↘ ← → ↑ ↓), so "Page Down", "Esc", "KP+" and
// "Num+" work. "+" and "Plus" ("Ctrl++", "Ctrl+Plus") give KeyEqual with
// Plus set; "KP+" is the keypad plus alone, "Ctrl+=" the Equal key alone.
//
// It returns an error wrapping ErrBadShortcut for anything it can't read,
// including "" and a modifier with no key ("Primary+").
func ParseShortcut(s string) (Shortcut, error) {
	sc, ok := parseShortcutFor(s, runtime.GOOS == "darwin")
	if !ok {
		return Shortcut{}, fmt.Errorf("%w: %q", ErrBadShortcut, s)
	}
	return sc, nil
}

// MustParseShortcut is ParseShortcut that panics on an error, for
// package-level tables of fixed shortcuts.
func MustParseShortcut(s string) Shortcut {
	sc, err := ParseShortcut(s)
	if err != nil {
		panic(err)
	}
	return sc
}

// parseShortcutFor is ParseShortcut with Primary resolved for macOS (mac
// true) or for Linux and Windows, so tests on one cover the other.
func parseShortcutFor(s string, mac bool) (sc Shortcut, ok bool) {
	primary := ModCtrl
	if mac {
		primary = ModSuper
	}
	// seen records the modifier names used (bit per name class, Primary
	// separate from Ctrl and Super), to reject repeats without making the
	// answer depend on the platform.
	var seen uint8
	add := func(class uint8, m Mods) bool {
		if seen&class != 0 {
			return false
		}
		seen |= class
		sc.Mods |= m
		return true
	}
	const (
		cCtrl uint8 = 1 << iota
		cShift
		cAlt
		cSuper
		cPrimary
	)
	s = strings.TrimSpace(s)
	for {
		var good bool
		switch {
		case strings.HasPrefix(s, "⌘"):
			good = add(cSuper, ModSuper)
		case strings.HasPrefix(s, "⇧"):
			good = add(cShift, ModShift)
		case strings.HasPrefix(s, "⌥"):
			good = add(cAlt, ModAlt)
		case strings.HasPrefix(s, "⌃"):
			good = add(cCtrl, ModCtrl)
		default:
			goto names
		}
		if !good {
			return Shortcut{}, false
		}
		_, n := utf8.DecodeRuneInString(s)
		s = s[n:]
	}
names:
	if strings.HasSuffix(s, "+") && !strings.HasSuffix(s, "++") {
		// "KP+", "Ctrl+Num+": the keypad plus, which would otherwise
		// split into a keypad prefix and an empty key.
		i := strings.LastIndex(s[:len(s)-1], "+")
		switch strings.ToLower(strings.TrimSpace(s[i+1 : len(s)-1])) {
		case "kp", "num", "numpad", "keypad":
			s = s[:len(s)-1] + " Plus"
		}
	}
	parts := strings.Split(s, "+")
	if strings.HasSuffix(s, "++") || s == "+" { // "Ctrl++": the key is +
		parts = append(parts[:len(parts)-2], "+")
	}
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if i == len(parts)-1 {
			if p == "+" {
				p = "Plus"
			}
			k, ok := parseGlyphKey(p)
			if !ok {
				k, ok = ParseKey(p)
			}
			if !ok {
				return Shortcut{}, false
			}
			sc.Key, sc.Plus = k, strings.EqualFold(p, "plus")
			return sc, true
		}
		var good bool
		switch strings.ToLower(p) {
		case "primary":
			good = add(cPrimary, primary)
		case "ctrl", "control":
			good = add(cCtrl, ModCtrl)
		case "shift":
			good = add(cShift, ModShift)
		case "alt", "option", "opt":
			good = add(cAlt, ModAlt)
		case "cmd", "command", "super", "win", "meta":
			good = add(cSuper, ModSuper)
		}
		if !good {
			return Shortcut{}, false
		}
	}
	return Shortcut{}, false
}

// Match reports whether e is a press (or auto-repeat) of sc with exactly
// sc's modifiers, ignoring Caps Lock and Num Lock. Releases never match,
// nor does the zero Shortcut.
//
// A Plus shortcut ("Ctrl++") also matches the Equal key with Shift added
// (how "+" is typed on US layouts, Ctrl+Shift+=) and the keypad plus
// (KeyKPAdd) with sc's own modifiers. Since its Key is KeyEqual it
// matches Ctrl+= as well.
func (sc Shortcut) Match(e KeyEvent) bool {
	if !e.Pressed || sc.Key == KeyUnknown {
		return false
	}
	m := e.Mods &^ (ModCapsLock | ModNumLock)
	if e.Key == sc.Key && m == sc.Mods {
		return true
	}
	if !sc.Plus || sc.Key != KeyEqual {
		return false
	}
	return (e.Key == KeyEqual && m == sc.Mods|ModShift) || (e.Key == KeyKPAdd && m == sc.Mods)
}

// String formats sc for this platform's menus and help text: "⇧⌘S" on
// macOS (the glyphs in Apple's ⌃⌥⇧⌘ order, no separators) and
// "Ctrl+Shift+S" on Linux and Windows (order Ctrl, Alt, Shift, Super;
// Super reads "Win" on Windows). On macOS keys such as Backspace, Escape,
// Return and the arrows are written as Apple glyphs (⌘⌫, ⇧⌘↩). A Plus
// shortcut's key is written "+".
// The zero Shortcut formats as "". ParseShortcut(sc.String()) gives sc
// back on the same platform.
func (sc Shortcut) String() string { return sc.format(runtime.GOOS) }

// format is String for the given GOOS.
func (sc Shortcut) format(goos string) string {
	if sc.Key == KeyUnknown {
		return ""
	}
	key := keyLabel(sc.Key)
	if goos == "darwin" {
		if g, ok := keyGlyphs[sc.Key]; ok {
			key = g
		}
	}
	if sc.Plus && sc.Key == KeyEqual {
		key = "+"
	}
	var b strings.Builder
	if goos == "darwin" {
		for _, g := range [...]struct {
			m Mods
			s string
		}{{ModCtrl, "⌃"}, {ModAlt, "⌥"}, {ModShift, "⇧"}, {ModSuper, "⌘"}} {
			if sc.Mods.Has(g.m) {
				b.WriteString(g.s)
			}
		}
		b.WriteString(key)
		return b.String()
	}
	super := "Super"
	if goos == "windows" {
		super = "Win"
	}
	for _, g := range [...]struct {
		m Mods
		s string
	}{{ModCtrl, "Ctrl"}, {ModAlt, "Alt"}, {ModShift, "Shift"}, {ModSuper, super}} {
		if sc.Mods.Has(g.m) {
			b.WriteString(g.s)
			b.WriteByte('+')
		}
	}
	b.WriteString(key)
	return b.String()
}

// keyGlyphs are the Apple glyphs menus on macOS use for these keys.
// Return is KeyEnter and Enter is the keypad's (KeyKPEnter), as on a Mac.
var keyGlyphs = map[Key]string{
	KeyBackspace: "⌫", KeyDelete: "⌦", KeyEscape: "⎋", KeyEnter: "↩",
	KeyKPEnter: "⌤", KeyTab: "⇥", KeyPageUp: "⇞", KeyPageDown: "⇟",
	KeyHome: "↖", KeyEnd: "↘", KeyLeft: "←", KeyRight: "→", KeyUp: "↑", KeyDown: "↓",
}

// parseGlyphKey reads one of keyGlyphs' glyphs, on any platform.
func parseGlyphKey(s string) (Key, bool) {
	for k, g := range keyGlyphs {
		if g == s {
			return k, true
		}
	}
	return KeyUnknown, false
}

// keyLabel is the name of k in a shortcut: Key.String with spaces where
// menus usually have them ("Page Down"). ParseKey reads it back.
func keyLabel(k Key) string {
	switch k {
	case KeyPageUp:
		return "Page Up"
	case KeyPageDown:
		return "Page Down"
	case KeyCapsLock:
		return "Caps Lock"
	case KeyScrollLock:
		return "Scroll Lock"
	case KeyNumLock:
		return "Num Lock"
	case KeyPrintScreen:
		return "Print Screen"
	}
	return k.String()
}
