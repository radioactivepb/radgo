package keys

import "testing"

func TestEncode(t *testing.T) {
	tests := []struct {
		name string
		key  uint32
		m    Mods
		o    Options
		want string
	}{
		{"a", 30, Mods{}, Options{}, "a"},
		{"shift a", 30, Mods{Shift: true}, Options{}, "A"},
		{"caps a", 30, Mods{Caps: true}, Options{}, "A"},
		{"caps shift a", 30, Mods{Caps: true, Shift: true}, Options{}, "a"},
		{"caps 1", 2, Mods{Caps: true}, Options{}, "1"},
		{"shift 1", 2, Mods{Shift: true}, Options{}, "!"},
		{"ctrl c", 46, Mods{Ctrl: true}, Options{}, "\x03"},
		{"ctrl [", 26, Mods{Ctrl: true}, Options{}, "\x1b"},
		{"ctrl space", KeySpace, Mods{Ctrl: true}, Options{}, "\x00"},
		{"alt x", 45, Mods{Alt: true}, Options{}, "\x1bx"},
		{"enter", KeyEnter, Mods{}, Options{}, "\r"},
		{"backspace", KeyBackspace, Mods{}, Options{}, "\x7f"},
		{"shift tab", KeyTab, Mods{Shift: true}, Options{}, "\x1b[Z"},
		{"up", KeyUp, Mods{}, Options{}, "\x1b[A"},
		{"up app", KeyUp, Mods{}, Options{AppCursor: true}, "\x1bOA"},
		{"ctrl right", KeyRight, Mods{Ctrl: true}, Options{}, "\x1b[1;5C"},
		{"delete", KeyDelete, Mods{}, Options{}, "\x1b[3~"},
		{"shift pgup", KeyPageUp, Mods{Shift: true}, Options{}, "\x1b[5;2~"},
		{"f1", KeyF1, Mods{}, Options{}, "\x1bOP"},
		{"f5", KeyF1 + 4, Mods{}, Options{}, "\x1b[15~"},
		{"f12", KeyF12, Mods{}, Options{}, "\x1b[24~"},
		{"shift alone", KeyLeftShift, Mods{}, Options{}, ""},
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
		if got := string(EncodeRune(c.r, c.ctrl, c.alt)); got != c.want {
			t.Errorf("%q ctrl=%v alt=%v: got %q want %q", c.r, c.ctrl, c.alt, got, c.want)
		}
	}
}
