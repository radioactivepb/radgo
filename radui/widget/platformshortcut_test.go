package widget

import "testing"

func TestPlatformShortcutMac(t *testing.T) {
	for in, want := range map[string]string{
		"Ctrl+S": "⌘S", "Ctrl+Shift+Z": "⌘Shift+Z", "Ctrl+Tab": "Ctrl+Tab",
		"Ctrl+Shift+Tab": "Ctrl+Shift+Tab", "Ctrl+Page Down": "Ctrl+Page Down", "F3": "F3", "Alt+F4": "Alt+F4",
	} {
		if got := platformShortcutMac(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
		if m, k, ok := parseShortcut(platformShortcutMac(in)); !ok || k == 0 {
			t.Errorf("%q does not parse back: %v %v %v", platformShortcutMac(in), m, k, ok)
		}
	}
}
