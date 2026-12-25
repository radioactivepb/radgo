package keys

import "testing"

// The modifier combinations of the golden table, in column order.
var goldenMods = []struct {
	name string
	m    Mods
}{
	{"none", Mods{}},
	{"shift", Mods{Shift: true}},
	{"ctrl", Mods{Ctrl: true}},
	{"alt", Mods{Alt: true}},
	{"ctrl+shift", Mods{Ctrl: true, Shift: true}},
	{"ctrl+alt", Mods{Ctrl: true, Alt: true}},
}

// TestGoldenKeys checks every non-character key against what xterm sends
// with TERM=xterm-256color, for each modifier combination, in normal and
// application cursor mode. Rows: none, shift, ctrl, alt, ctrl+shift,
// ctrl+alt.
func TestGoldenKeys(t *testing.T) {
	cursor := func(f string) [6]string {
		return [6]string{"\x1b[" + f, "\x1b[1;2" + f, "\x1b[1;5" + f, "\x1b[1;3" + f, "\x1b[1;6" + f, "\x1b[1;7" + f}
	}
	ss3 := func(f string) [6]string {
		c := cursor(f)
		c[0] = "\x1bO" + f
		return c
	}
	tilde := func(n string) [6]string {
		return [6]string{"\x1b[" + n + "~", "\x1b[" + n + ";2~", "\x1b[" + n + ";5~", "\x1b[" + n + ";3~", "\x1b[" + n + ";6~", "\x1b[" + n + ";7~"}
	}
	// Shift is always part of F13-F24, so shift alone changes nothing and
	// ctrl and ctrl+shift agree.
	shifted := func(pre, post string) [6]string {
		return [6]string{pre + "2" + post, pre + "2" + post, pre + "6" + post, pre + "4" + post, pre + "6" + post, pre + "8" + post}
	}
	type row struct {
		name string
		key  Code
		want [6]string
		app  *[6]string // differs in application cursor mode
	}
	appOf := func(r [6]string, first string) *[6]string { r[0] = first; return &r }
	rows := []row{
		{"up", KeyUp, cursor("A"), appOf(cursor("A"), "\x1bOA")},
		{"down", KeyDown, cursor("B"), appOf(cursor("B"), "\x1bOB")},
		{"right", KeyRight, cursor("C"), appOf(cursor("C"), "\x1bOC")},
		{"left", KeyLeft, cursor("D"), appOf(cursor("D"), "\x1bOD")},
		{"home", KeyHome, cursor("H"), appOf(cursor("H"), "\x1bOH")},
		{"end", KeyEnd, cursor("F"), appOf(cursor("F"), "\x1bOF")},
		{"insert", KeyInsert, tilde("2"), nil},
		{"delete", KeyDelete, tilde("3"), nil},
		{"pgup", KeyPageUp, tilde("5"), nil},
		{"pgdn", KeyPageDown, tilde("6"), nil},
		{"f1", KeyF1, ss3("P"), nil},
		{"f2", KeyF1 + 1, ss3("Q"), nil},
		{"f3", KeyF1 + 2, ss3("R"), nil},
		{"f4", KeyF1 + 3, ss3("S"), nil},
		{"f5", KeyF1 + 4, tilde("15"), nil},
		{"f6", KeyF1 + 5, tilde("17"), nil},
		{"f7", KeyF1 + 6, tilde("18"), nil},
		{"f8", KeyF1 + 7, tilde("19"), nil},
		{"f9", KeyF1 + 8, tilde("20"), nil},
		{"f10", KeyF10, tilde("21"), nil},
		{"f11", KeyF11, tilde("23"), nil},
		{"f12", KeyF12, tilde("24"), nil},
		{"f13", KeyF13, shifted("\x1b[1;", "P"), nil},
		{"f14", KeyF13 + 1, shifted("\x1b[1;", "Q"), nil},
		{"f15", KeyF13 + 2, shifted("\x1b[1;", "R"), nil},
		{"f16", KeyF13 + 3, shifted("\x1b[1;", "S"), nil},
		{"f17", KeyF13 + 4, shifted("\x1b[15;", "~"), nil},
		{"f18", KeyF13 + 5, shifted("\x1b[17;", "~"), nil},
		{"f19", KeyF13 + 6, shifted("\x1b[18;", "~"), nil},
		{"f20", KeyF13 + 7, shifted("\x1b[19;", "~"), nil},
		{"f21", KeyF13 + 8, shifted("\x1b[20;", "~"), nil},
		{"f22", KeyF13 + 9, shifted("\x1b[21;", "~"), nil},
		{"f23", KeyF13 + 10, shifted("\x1b[23;", "~"), nil},
		{"f24", KeyF24, shifted("\x1b[24;", "~"), nil},
		{"tab", KeyTab, [6]string{"\t", "\x1b[Z", "\t", "\x1b\t", "\x1b[Z", "\x1b\t"}, nil},
		{"enter", KeyEnter, [6]string{"\r", "\r", "\r", "\x1b\r", "\r", "\x1b\r"}, nil},
		{"kp enter", KeyKPEnter, [6]string{"\r", "\r", "\r", "\x1b\r", "\r", "\x1b\r"}, nil},
		{"backspace", KeyBackspace, [6]string{"\x7f", "\x7f", "\x08", "\x1b\x7f", "\x08", "\x1b\x08"}, nil},
		{"escape", KeyEscape, [6]string{"\x1b", "\x1b", "\x1b", "\x1b\x1b", "\x1b", "\x1b\x1b"}, nil},
	}
	for _, r := range rows {
		for app := 0; app < 2; app++ {
			want := r.want
			if app == 1 && r.app != nil {
				want = *r.app
			}
			for i, gm := range goldenMods {
				got := string(legacy(r.key, gm.m, Modes{AppCursor: app == 1}))
				if got != want[i] {
					t.Errorf("%s %s app=%v: got %q, want %q", gm.name, r.name, app == 1, got, want[i])
				}
			}
		}
	}
	// Alt+Shift+Tab.
	if got := string(legacy(KeyTab, Mods{Alt: true, Shift: true}, Modes{})); got != "\x1b\x1b[Z" {
		t.Errorf("alt+shift tab: got %q", got)
	}
}

func TestGoldenKeypad(t *testing.T) {
	app := Modes{AppKeypad: true}
	for key, want := range map[Code]string{
		KeyKP0: "\x1bOp", KeyKP5: "\x1bOu", KeyKP9: "\x1bOy",
		KeyKPEnter: "\x1bOM", KeyKPMultiply: "\x1bOj", KeyKPAdd: "\x1bOk", KeyKPSubtract: "\x1bOm",
		KeyKPDecimal: "\x1bOn", KeyKPDivide: "\x1bOo", KeyKPEqual: "\x1bOX", KeyKPSeparator: "\x1bOl",
	} {
		if got := string(encodeKeypad(key, Mods{}, app)); got != want {
			t.Errorf("key %d: got %q, want %q", key, got, want)
		}
		if got := encodeKeypad(key, Mods{Shift: true}, app); string(got) != want {
			t.Errorf("shift key %d: got %q, want %q", key, got, want)
		}
		// Normal keypad mode, NumLock on (#364), or Ctrl/Alt held: the
		// caller's usual path.
		for _, c := range []struct {
			m Mods
			o Modes
		}{{Mods{}, Modes{}}, {Mods{Num: true}, app}, {Mods{Ctrl: true}, app}, {Mods{Alt: true}, app}} {
			if got := encodeKeypad(key, c.m, c.o); got != nil {
				t.Errorf("key %d %+v %+v: got %q, want nil", key, c.m, c.o, got)
			}
		}
	}
	// NumLock off: KP_Home and KP_Up keep their cursor-key meaning.
	for _, key := range []Code{KeyKPHome, KeyKPUp, KeyKPBegin, Key1} {
		if got := encodeKeypad(key, Mods{}, app); got != nil {
			t.Errorf("key %d: got %q, want nil", key, got)
		}
	}
}

func TestGoldenMouse(t *testing.T) {
	cases := []struct {
		name   string
		m      Mouse
		format MouseFormat
		want   string
	}{
		{"sgr left press", Mouse{Button: MouseLeft}, FormatSGR, "\x1b[<0;1;1M"},
		{"sgr left release", Mouse{Button: MouseLeft, Release: true}, FormatSGR, "\x1b[<0;1;1m"},
		{"sgr right release keeps button", Mouse{Button: MouseRight, X: 9, Y: 4, Release: true}, FormatSGR, "\x1b[<2;10;5m"},
		{"sgr ctrl+shift middle", Mouse{Button: MouseMiddle, Mods: Mods{Ctrl: true, Shift: true}, X: 2, Y: 3}, FormatSGR, "\x1b[<21;3;4M"},
		{"sgr drag", Mouse{Button: MouseLeft, Motion: true, X: 5, Y: 6}, FormatSGR, "\x1b[<32;6;7M"},
		{"sgr motion no button", Mouse{Button: MouseNone, Motion: true, X: 5, Y: 6}, FormatSGR, "\x1b[<35;6;7M"},
		{"sgr wheel up", Mouse{Button: MouseWheelUp, X: 1, Y: 1}, FormatSGR, "\x1b[<64;2;2M"},
		{"sgr wheel down alt", Mouse{Button: MouseWheelDown, Mods: Mods{Alt: true}, X: 1, Y: 1}, FormatSGR, "\x1b[<73;2;2M"},
		{"sgr back", Mouse{Button: MouseBack}, FormatSGR, "\x1b[<128;1;1M"},
		{"sgr beyond 223", Mouse{Button: MouseLeft, X: 299, Y: 499}, FormatSGR, "\x1b[<0;300;500M"},
		{"legacy left press", Mouse{Button: MouseLeft}, FormatX10, "\x1b[M !!"},
		{"legacy release", Mouse{Button: MouseRight, Release: true}, FormatX10, "\x1b[M#!!"},
		{"legacy release keeps mods", Mouse{Button: MouseLeft, Mods: Mods{Ctrl: true}, Release: true}, FormatX10, "\x1b[M3!!"},
		{"legacy wheel down", Mouse{Button: MouseWheelDown, X: 2, Y: 1}, FormatX10, "\x1b[Ma#\""},
		{"legacy wheel release", Mouse{Button: MouseWheelUp, Release: true}, FormatX10, ""},
		{"legacy drag", Mouse{Button: MouseLeft, Motion: true}, FormatX10, "\x1b[M@!!"},
		{"legacy last cell", Mouse{Button: MouseLeft, X: 222, Y: 222}, FormatX10, "\x1b[M \xff\xff"},
		{"legacy past 223", Mouse{Button: MouseLeft, X: 223}, FormatX10, ""},
		{"legacy back", Mouse{Button: MouseBack}, FormatX10, "\x1b[M\xa0!!"},
		{"sgr left of the screen", Mouse{X: -1}, FormatSGR, ""},
		{"sgr above the screen", Mouse{Y: -1}, FormatSGR, ""},
		{"legacy left of the screen", Mouse{X: -30}, FormatX10, ""},
		{"sgr takes no pixels", Mouse{X: 3, PixelX: 40}, FormatSGR, "\x1b[<0;4;1M"},
		{"legacy back release", Mouse{Button: MouseBack, Release: true}, FormatX10, "\x1b[M#!!"},
	}
	for _, c := range cases {
		if got := string(EncodeMouse(c.m, c.format)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
