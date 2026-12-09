package widget

import (
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radui-go/window"
)

// parseShortcut reads a MenuItem.Shortcut label such as "Ctrl+S",
// "Ctrl+Shift+S", "Alt+F4", "F5", "⌘S" or "⇧⌘S". Modifier names are
// Ctrl (Control, ⌃), Shift (⇧), Alt (Option, ⌥) and Cmd (Command,
// Super, Win, Meta, ⌘), any case. Ctrl means the Ctrl key on every
// platform; write "⌘" or "Cmd" for the macOS Command key. It reports
// false for labels it can't read, which then bind nothing.
//
// Plus ("Ctrl++", "Ctrl+Plus") reads as the Equal key, the one "+" is
// typed on; see matchShortcut for how it matches. Key names are those of
// window.ParseKey, so "Page Down", "Num Lock", "KP+" and "Num+" work.
func parseShortcut(s string) (window.Mods, window.Key, bool) {
	m, k, _, ok := parseShortcutPlus(s)
	return m, k, ok
}

// parseShortcutPlus is parseShortcut that also reports whether the key
// was written as a plus ("+" or "Plus", not "KP+").
func parseShortcutPlus(s string) (mods window.Mods, key window.Key, plus, ok bool) {
	s = strings.TrimSpace(s)
	for {
		switch {
		case strings.HasPrefix(s, "⌘"):
			mods |= window.ModSuper
		case strings.HasPrefix(s, "⇧"):
			mods |= window.ModShift
		case strings.HasPrefix(s, "⌥"):
			mods |= window.ModAlt
		case strings.HasPrefix(s, "⌃"):
			mods |= window.ModCtrl
		default:
			goto names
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
			plus = strings.EqualFold(p, "plus")
			k, ok := window.ParseKey(p)
			if !ok {
				return 0, 0, false, false
			}
			return mods, k, plus, true
		}
		switch strings.ToLower(p) {
		case "ctrl", "control":
			mods |= window.ModCtrl
		case "shift":
			mods |= window.ModShift
		case "alt", "option", "opt":
			mods |= window.ModAlt
		case "cmd", "command", "super", "win", "meta":
			mods |= window.ModSuper
		default:
			return 0, 0, false, false
		}
	}
	return 0, 0, false, false
}

// matchShortcut reports whether e triggers the shortcut label s. A
// label is matched with exactly its modifiers, ignoring Caps Lock and
// Num Lock, with one extension: a plus ("Ctrl++" or "Ctrl+Plus") also
// matches the Equal key with Shift added (how "+" is typed on US layouts,
// Ctrl+Shift+=) and the keypad plus key (KeyKPAdd) with the label's own
// modifiers. Because "Plus" and "+" name the Equal key, a plus label also
// matches the Equal key without Shift (Ctrl+= fires "Ctrl++"). Write "KP+"
// to bind the keypad plus alone, "Ctrl+=" to bind the Equal key alone.
// When two items match one press (say "Ctrl+=" and "Ctrl++"), runShortcut
// runs the first in menu order.
func matchShortcut(s string, e *KeyEvent) bool {
	m, k, plus, ok := parseShortcutPlus(s)
	if !ok {
		return false
	}
	if e.Shortcut(m, k) {
		return true
	}
	return plus && (e.Shortcut(m|window.ModShift, window.KeyEqual) || e.Shortcut(m, window.KeyKPAdd))
}

// runShortcut runs the action of the first enabled item in items (and
// their submenus) whose Shortcut matches e.
func runShortcut(items []*MenuItem, e *KeyEvent) bool {
	for _, it := range items {
		if it == nil || it.Separator || it.Disabled {
			continue
		}
		if len(it.Submenu) > 0 {
			if runShortcut(it.Submenu, e) {
				return true
			}
			continue
		}
		if it.Shortcut == "" || it.Action == nil {
			continue
		}
		if matchShortcut(it.Shortcut, e) {
			it.Action()
			return true
		}
	}
	return false
}

// Shortcut runs the item whose Shortcut matches e, if any is enabled,
// and reports whether it did. The Root calls it for every visible,
// enabled MenuBar in its content when a key press reaches it unused (after
// Root.OnKey), unless a modal layer is open; call it yourself for menus
// shown some other way.
func (b *MenuBar) Shortcut(e *KeyEvent) bool {
	for _, items := range b.menus {
		if runShortcut(items, e) {
			return true
		}
	}
	return false
}

// menuShortcut offers e to each visible, enabled MenuBar under w. A
// hidden or disabled widget gets no input, so neither do the menu bars
// inside it.
func menuShortcut(w Widget, e *KeyEvent) bool {
	if w == nil {
		return false
	}
	if b := w.WidgetBase(); b.hidden || b.disabled {
		return false
	}
	if b, ok := w.(*MenuBar); ok && b.Shortcut(e) {
		return true
	}
	for _, c := range w.WidgetBase().Children() {
		if menuShortcut(c, e) {
			return true
		}
	}
	return false
}

// PlatformShortcut turns a shortcut label written for Linux and Windows,
// such as "Ctrl+S" or "Ctrl+Shift+Z", into the platform's own: on macOS
// Ctrl becomes Command ("⌘S", "⌘Shift+Z"), except before Tab, Page Up
// and Page Down, which keep Control as Mac apps do. Elsewhere it returns
// s unchanged. Use it for MenuItem.Shortcut so one label serves every
// platform.
func PlatformShortcut(s string) string {
	if !macKeys {
		return s
	}
	return platformShortcutMac(s)
}

func platformShortcutMac(s string) string {
	if !strings.HasPrefix(s, "Ctrl+") {
		return s
	}
	rest := s[len("Ctrl+"):]
	key := strings.TrimPrefix(rest, "Shift+")
	if key == "Tab" || strings.HasPrefix(key, "Page") {
		return s
	}
	return "⌘" + rest
}
