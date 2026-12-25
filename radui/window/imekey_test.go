package window

import "testing"

// TestIMEKeyEnds: a key after a dead key puts no control character in the
// committed text (#376). The dead key cases with a control character are
// what macOS 27 gave for real key presses on the US layout; made-up NSEvents
// do not carry the dead key on to the next one, so no test opens a window.
func TestIMEKeyEnds(t *testing.T) {
	for _, c := range []struct {
		name, marked, commit string
		command, erase       bool
		text                 string
		pass                 bool
	}{
		{"dead key, e", "´", "é", false, false, "é", false},
		{"dead key, x", "´", "´x", false, false, "´x", false},
		{"dead key, Backspace", "´", "´\b", false, true, "", false},
		{"dead key, Backspace as a command", "´", "´", true, true, "", false},
		{"dead key, Return", "´", "´\r", false, false, "´", true},
		{"dead key, Escape", "´", "´\x1b", false, false, "´", true},
		{"dead key, Delete", "´", "´\x7f", false, false, "´", true},
		{"dead key, Ctrl+C", "´", "´\x03", false, false, "´", true},
		{"Japanese, Return takes the candidate", "にほん", "日本", false, false, "日本", false},
		{"Korean, Return ends the syllable and is a Return", "한", "한", true, false, "한", true},
		{"Japanese, Backspace over the last kana", "に", "", false, true, "", false},
	} {
		text, pass := imeKeyEnds(c.marked, c.commit, c.command, c.erase)
		if text != c.text || pass != c.pass {
			t.Errorf("%s: %q, %v, want %q, %v", c.name, text, pass, c.text, c.pass)
		}
	}
}

// TestIMEModeKey: only Eisu and Kana take the way through sendEvent: on
// macOS (#494).
func TestIMEModeKey(t *testing.T) {
	for code := range uint16(128) {
		if got, want := imeModeKey(code, 0), code == 102 || code == 104; got != want {
			t.Errorf("key code %d: %v, want %v", code, got, want)
		}
	}
	for _, code := range []uint16{102, 104} {
		if !imeModeKey(code, ModShift|ModCapsLock|ModNumLock) {
			t.Errorf("key code %d with Shift and the locks: false", code)
		}
		for _, m := range []Mods{ModCtrl, ModAlt, ModSuper} {
			if imeModeKey(code, m) {
				t.Errorf("key code %d with modifier %v: true", code, m)
			}
		}
	}
}
