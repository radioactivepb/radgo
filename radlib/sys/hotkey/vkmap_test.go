package hotkey

import (
	"errors"
	"testing"
)

func TestWinKey(t *testing.T) {
	for _, tc := range []struct {
		keys    string
		vk, mod uint32
		text    string
	}{
		{"Ctrl+Alt+T", 'T', winModControl | winModAlt | winModNoRepeat, "Ctrl+Alt+T"},
		{"super+shift+f5", 0x74, winModWin | winModShift | winModNoRepeat, "Shift+Win+F5"},
		{"F24", 0x87, winModNoRepeat, "F24"},
		{"F1", 0x70, winModNoRepeat, "F1"},
		{"Ctrl+1", '1', winModControl | winModNoRepeat, "Ctrl+1"},
		{"Ctrl+Space", 0x20, winModControl | winModNoRepeat, "Ctrl+Space"},
		{"Alt+Return", 0x0D, winModAlt | winModNoRepeat, "Alt+Return"},
		{"Ctrl+PageDown", 0x22, winModControl | winModNoRepeat, "Ctrl+PageDown"},
		{"Ctrl+-", 0xBD, winModControl | winModNoRepeat, "Ctrl+Minus"},
		{"Ctrl+=", 0xBB, winModControl | winModNoRepeat, "Ctrl+Equal"},
		{"Ctrl+/", 0xBF, winModControl | winModNoRepeat, "Ctrl+Slash"},
		{"Ctrl+;", 0xBA, winModControl | winModNoRepeat, "Ctrl+Semicolon"},
		{"Ctrl+'", 0xDE, winModControl | winModNoRepeat, "Ctrl+Apostrophe"},
		{"Ctrl+`", 0xC0, winModControl | winModNoRepeat, "Ctrl+Grave"},
		{"Ctrl+[", 0xDB, winModControl | winModNoRepeat, "Ctrl+BracketLeft"},
		{"Ctrl+]", 0xDD, winModControl | winModNoRepeat, "Ctrl+BracketRight"},
		{"Ctrl+\\", 0xDC, winModControl | winModNoRepeat, "Ctrl+Backslash"},
		{"Ctrl+,", 0xBC, winModControl | winModNoRepeat, "Ctrl+Comma"},
		{"Ctrl+.", 0xBE, winModControl | winModNoRepeat, "Ctrl+Period"},
	} {
		c, err := parse(tc.keys)
		if err != nil {
			t.Fatalf("parse(%q): %v", tc.keys, err)
		}
		vk, mod, err := winKey(c)
		if err != nil || vk != tc.vk || mod != tc.mod {
			t.Errorf("winKey(%q) = %#x, %#x, %v; want %#x, %#x", tc.keys, vk, mod, err, tc.vk, tc.mod)
		}
		if got := winText(c); got != tc.text {
			t.Errorf("winText(%q) = %q, want %q", tc.keys, got, tc.text)
		}
	}
	// Every named key the parser knows has a virtual key.
	for _, name := range keyAliases {
		if _, _, err := winKey(combo{key: name}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := winKey(combo{key: "Nope"}); !errors.Is(err, ErrBadKeys) {
		t.Errorf("unknown key: %v", err)
	}
}
