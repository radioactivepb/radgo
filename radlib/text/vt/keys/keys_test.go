package keys

import "testing"

func TestEncode(t *testing.T) {
	tests := []struct {
		name string
		key  Code
		m    Mods
		o    Modes
		want string
	}{
		{"a", 30, Mods{}, Modes{}, "a"},
		{"shift a", 30, Mods{Shift: true}, Modes{}, "A"},
		{"caps a", 30, Mods{Caps: true}, Modes{}, "A"},
		{"caps shift a", 30, Mods{Caps: true, Shift: true}, Modes{}, "a"},
		{"caps 1", 2, Mods{Caps: true}, Modes{}, "1"},
		{"shift 1", 2, Mods{Shift: true}, Modes{}, "!"},
		{"ctrl c", 46, Mods{Ctrl: true}, Modes{}, "\x03"},
		{"ctrl [", 26, Mods{Ctrl: true}, Modes{}, "\x1b"},
		{"ctrl space", KeySpace, Mods{Ctrl: true}, Modes{}, "\x00"},
		{"alt x", 45, Mods{Alt: true}, Modes{}, "\x1bx"},
		{"enter", KeyEnter, Mods{}, Modes{}, "\r"},
		{"backspace", KeyBackspace, Mods{}, Modes{}, "\x7f"},
		{"shift tab", KeyTab, Mods{Shift: true}, Modes{}, "\x1b[Z"},
		{"up", KeyUp, Mods{}, Modes{}, "\x1b[A"},
		{"up app", KeyUp, Mods{}, Modes{AppCursor: true}, "\x1bOA"},
		{"ctrl right", KeyRight, Mods{Ctrl: true}, Modes{}, "\x1b[1;5C"},
		{"delete", KeyDelete, Mods{}, Modes{}, "\x1b[3~"},
		{"shift pgup", KeyPageUp, Mods{Shift: true}, Modes{}, "\x1b[5;2~"},
		{"f1", KeyF1, Mods{}, Modes{}, "\x1bOP"},
		{"f5", KeyF1 + 4, Mods{}, Modes{}, "\x1b[15~"},
		{"f12", KeyF12, Mods{}, Modes{}, "\x1b[24~"},
		{"shift alone", KeyLeftShift, Mods{}, Modes{}, ""},
	}
	for _, tc := range tests {
		if got := string(Encode(tc.key, tc.m, tc.o)); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestEncodeRune(t *testing.T) {
	cases := []struct {
		r         rune
		ctrl, alt bool
		want      string
	}{
		{'é', false, false, "é"},
		{'й', false, true, "\x1bй"},
		{'c', true, false, "\x03"},
		{'C', true, false, "\x03"},
		{'й', true, false, ""},
	}
	for _, c := range cases {
		if got := string(EncodeRune(c.r, Mods{Ctrl: c.ctrl, Alt: c.alt})); got != c.want {
			t.Errorf("%q ctrl=%v alt=%v: got %q want %q", c.r, c.ctrl, c.alt, got, c.want)
		}
	}
}
