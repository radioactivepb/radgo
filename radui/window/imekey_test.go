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
