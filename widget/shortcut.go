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
func parseShortcut(s string) (window.Mods, window.Key, bool) {
	var mods window.Mods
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
			k, ok := window.ParseKey(p)
			if !ok {
				return 0, 0, false
			}
			return mods, k, true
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
			return 0, 0, false
		}
	}
	return 0, 0, false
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
		if m, k, ok := parseShortcut(it.Shortcut); ok && e.Shortcut(m, k) {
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
