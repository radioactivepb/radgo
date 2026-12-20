package widget

import (
	"strings"

	"git.radon.win/radon/radgo/radui/window"
)

// parseShortcut reads a MenuItem.Shortcut label with window.ParseShortcut
// ("Primary+S", "Ctrl+Shift+S", "Alt+F4", "F5", "⌘S", "⇧⌘S"). It reports
// false for labels it can't read, which then bind nothing.
func parseShortcut(s string) (window.Mods, window.Key, bool) {
	sc, err := window.ParseShortcut(s)
	return sc.Mods, sc.Key, err == nil
}

// matchShortcut reports whether e triggers the shortcut label s, by
// window.Shortcut.Match: exactly the label's modifiers, ignoring Caps Lock
// and Num Lock, with one extension: a plus ("Ctrl++" or "Ctrl+Plus") also
// matches the Equal key with Shift added (how "+" is typed on US layouts,
// Ctrl+Shift+=) and the keypad plus key (KeyKPAdd) with the label's own
// modifiers. Because "Plus" and "+" name the Equal key, a plus label also
// matches the Equal key without Shift (Ctrl+= fires "Ctrl++"). Write "KP+"
// to bind the keypad plus alone, "Ctrl+=" to bind the Equal key alone.
// When two items match one press (say "Ctrl+=" and "Ctrl++"), runShortcut
// runs the first in menu order.
func matchShortcut(s string, e *KeyEvent) bool {
	sc, err := window.ParseShortcut(s)
	if err != nil {
		return false
	}
	return sc.Match(window.KeyEvent{Key: e.Key, Code: e.Code, Pressed: e.Pressed, Repeat: e.Repeat, Mods: e.Mods})
}

// shortcutText is how a MenuItem.Shortcut label is shown and read out:
// the platform's form (window.Shortcut.String, so "Primary+S" shows as
// "⌘S" on macOS and "Ctrl+S" elsewhere) when it parses, else the label
// as written.
func shortcutText(s string) string {
	if sc, err := window.ParseShortcut(s); err == nil {
		return sc.String()
	}
	return s
}

// runShortcut runs the action of the first enabled item in items (and
// their submenus) whose Shortcut matches e.
func runShortcut(items []*MenuItem, e *KeyEvent) bool {
	for _, it := range items {
		if it == nil {
			continue
		}
		it.syncAction()
		if it.Separator || it.Disabled {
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
// s unchanged.
//
// Deprecated: write "Primary+" in MenuItem.Shortcut instead ("Primary+S"),
// which the menu binds and shows the platform's way.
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
