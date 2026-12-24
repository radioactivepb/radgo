package keys

import "testing"

// TestGoldenKitty checks EncodeKitty against the kitty keyboard protocol
// specification (https://sw.kovidgoyal.net/kitty/keyboard-protocol/): its
// examples, its tables of functional keys, and what kitty itself sends in
// the cases the text leaves open. "legacy" means the protocol leaves the
// key to the legacy encoder.
func TestGoldenKitty(t *testing.T) {
	const (
		d      = KittyDisambiguate
		ev     = KittyEventTypes
		alt    = KittyAlternates
		all    = KittyAllKeys
		txt    = KittyText
		legacy = "<legacy>"
	)
	var (
		shift = Mods{Shift: true}
		ctrl  = Mods{Ctrl: true}
		altM  = Mods{Alt: true}
		super = Mods{Super: true}
		caps  = Mods{Caps: true}
		num   = Mods{Num: true}
	)
	a := func(m Mods, text string) Key { return Key{Code: 'a', Shifted: 'A', Text: text, Mods: m} }
	fn := func(code rune, m Mods) Key { return Key{Code: code, Mods: m} }
	rel := func(k Key) Key { k.Event, k.Text = Release, ""; return k }
	rep := func(k Key) Key { k.Event = Repeat; return k }

	tests := []struct {
		name  string
		flags uint8
		key   Key
		want  string
	}{
		// Nothing asked for that changes presses: all legacy.
		{"no flags", 0, a(Mods{}, "a"), legacy},
		{"alternates alone", alt, a(ctrl, ""), legacy},
		{"text alone", txt, fn(KittyEscape, Mods{}), legacy},

		// Disambiguate: text stays text...
		{"a", d, a(Mods{}, "a"), "a"},
		{"shift+a", d, a(shift, "A"), "A"},
		{"caps a", d, a(caps, "A"), "A"},
		{"ü", d, Key{Code: 'ü', Text: "ü"}, "ü"},
		// ...Esc and modified keys become CSI u, with the unshifted key.
		{"esc", d, fn(KittyEscape, Mods{}), "\x1b[27u"},
		{"ctrl+a", d, a(ctrl, ""), "\x1b[97;5u"},
		{"alt+a", d, a(altM, ""), "\x1b[97;3u"},
		{"ctrl+shift+a", d, a(Mods{Ctrl: true, Shift: true}, ""), "\x1b[97;6u"},
		{"ctrl+alt+a", d, a(Mods{Ctrl: true, Alt: true}, ""), "\x1b[97;7u"},
		{"shift+alt+a", d, a(Mods{Shift: true, Alt: true}, ""), "\x1b[97;4u"},
		{"super+a", d, a(super, ""), "\x1b[97;9u"},
		{"ctrl+i", d, Key{Code: 'i', Mods: ctrl}, "\x1b[105;5u"},
		{"ctrl+m", d, Key{Code: 'm', Mods: ctrl}, "\x1b[109;5u"},
		{"ctrl+[", d, Key{Code: '[', Mods: ctrl}, "\x1b[91;5u"},
		{"ctrl+space", d, Key{Code: ' ', Mods: ctrl}, "\x1b[32;5u"},
		{"alt+[", d, Key{Code: '[', Mods: altM}, "\x1b[91;3u"},
		// Lock modifiers show on escape codes, not on text.
		{"ctrl+a caps num", d, a(Mods{Ctrl: true, Caps: true, Num: true}, ""), "\x1b[97;197u"},
		// Enter, Tab and Backspace keep their bytes; with modifiers they
		// are told apart from Ctrl+M, Ctrl+I and Ctrl+H.
		{"enter", d, fn(KittyEnter, Mods{}), "\r"},
		{"tab", d, fn(KittyTab, Mods{}), "\t"},
		{"backspace", d, fn(KittyBackspace, Mods{}), "\x7f"},
		{"enter numlock", d, fn(KittyEnter, num), "\r"},
		{"shift+enter", d, fn(KittyEnter, shift), "\x1b[13;2u"},
		{"ctrl+enter", d, fn(KittyEnter, ctrl), "\x1b[13;5u"},
		{"shift+tab", d, fn(KittyTab, shift), "\x1b[9;2u"},
		{"ctrl+shift+tab", d, fn(KittyTab, Mods{Ctrl: true, Shift: true}), "\x1b[9;6u"},
		{"ctrl+backspace", d, fn(KittyBackspace, ctrl), "\x1b[127;5u"},
		{"alt+esc", d, fn(KittyEscape, altM), "\x1b[27;3u"},

		// Functional keys: CSI 1 ; mods letter, CSI n ; mods ~, CSI n ; mods u.
		{"up", d, fn(KittyUp, Mods{}), "\x1b[A"},
		{"down", d, fn(KittyDown, Mods{}), "\x1b[B"},
		{"right", d, fn(KittyRight, Mods{}), "\x1b[C"},
		{"left", d, fn(KittyLeft, Mods{}), "\x1b[D"},
		{"home", d, fn(KittyHome, Mods{}), "\x1b[H"},
		{"end", d, fn(KittyEnd, Mods{}), "\x1b[F"},
		{"ctrl+up", d, fn(KittyUp, ctrl), "\x1b[1;5A"},
		{"up numlock", d, fn(KittyUp, num), "\x1b[1;129A"},
		{"insert", d, fn(KittyInsert, Mods{}), "\x1b[2~"},
		{"delete", d, fn(KittyDelete, Mods{}), "\x1b[3~"},
		{"shift+delete", d, fn(KittyDelete, shift), "\x1b[3;2~"},
		{"pgup", d, fn(KittyPageUp, Mods{}), "\x1b[5~"},
		{"pgdn", d, fn(KittyPageDown, Mods{}), "\x1b[6~"},
		{"f1", d, fn(KittyF1, Mods{}), "\x1b[P"},
		{"f2", d, fn(KittyF1+1, Mods{}), "\x1b[Q"},
		{"f3", d, fn(KittyF1+2, Mods{}), "\x1b[13~"},
		{"f4", d, fn(KittyF1+3, Mods{}), "\x1b[S"},
		{"shift+f1", d, fn(KittyF1, shift), "\x1b[1;2P"},
		{"ctrl+f3", d, fn(KittyF1+2, ctrl), "\x1b[13;5~"},
		{"f5", d, fn(KittyF1+4, Mods{}), "\x1b[15~"},
		{"f6", d, fn(KittyF1+5, Mods{}), "\x1b[17~"},
		{"f7", d, fn(KittyF1+6, Mods{}), "\x1b[18~"},
		{"f8", d, fn(KittyF1+7, Mods{}), "\x1b[19~"},
		{"f9", d, fn(KittyF1+8, Mods{}), "\x1b[20~"},
		{"f10", d, fn(KittyF1+9, Mods{}), "\x1b[21~"},
		{"f11", d, fn(KittyF1+10, Mods{}), "\x1b[23~"},
		{"f12", d, fn(KittyF1+11, Mods{}), "\x1b[24~"},
		{"f13", d, fn(KittyF13, Mods{}), "\x1b[57376u"},
		{"ctrl+f24", d, fn(KittyF13+11, ctrl), "\x1b[57387;5u"},
		{"f35", d, fn(KittyF35, Mods{}), "\x1b[57398u"},
		{"menu", d, fn(KittyMenu, Mods{}), "\x1b[57363u"},
		{"print screen", d, fn(KittyPrintScreen, Mods{}), "\x1b[57361u"},
		{"pause", d, fn(KittyPause, Mods{}), "\x1b[57362u"},
		{"mute", d, fn(KittyMuteVolume, Mods{}), "\x1b[57440u"},
		{"media play", d, fn(KittyMediaPlay, Mods{}), "\x1b[57428u"},

		// The keypad: digits are text with NumLock, everything else is
		// its own key.
		{"kp 1 numlock", d, Key{Code: KittyKP0 + 1, Text: "1", Mods: num}, "1"},
		{"ctrl+kp 1", d, fn(KittyKP0+1, ctrl), "\x1b[57400;5u"},
		{"kp enter", d, fn(KittyKPEnter, Mods{}), "\x1b[57414u"},
		{"kp home", d, fn(KittyKPHome, Mods{}), "\x1b[57423u"},
		{"kp begin", d, fn(KittyKPBegin, Mods{}), "\x1b[E"},
		{"kp delete", d, fn(KittyKPDelete, Mods{}), "\x1b[57426u"},
		{"kp 9", all, fn(KittyKP0+9, Mods{}), "\x1b[57408u"},
		{"kp separator", all, fn(KittyKPSeparator, Mods{}), "\x1b[57416u"},
		// Without disambiguate the keypad is the main block.
		{"kp enter, events only", ev, fn(KittyKPEnter, Mods{}), "\r"},
		{"kp home, events only", ev, fn(KittyKPHome, Mods{}), "\x1b[H"},
		{"kp 5 release, events only", ev, rel(fn(KittyKP0+5, Mods{})), "\x1b[53;1:3u"},
		{"kp + release, events only", ev, rel(fn(KittyKPAdd, Mods{})), "\x1b[43;1:3u"},

		// Modifier keys are only keys when all keys are reported.
		{"shift key", d, fn(KittyLeftShift, shift), ""},
		{"caps lock key", d | ev, fn(KittyCapsLock, caps), ""},
		{"shift key, all", all, fn(KittyLeftShift, shift), "\x1b[57441;2u"},
		{"right ctrl key, all", all, fn(KittyRightControl, ctrl), "\x1b[57448;5u"},
		{"ctrl key release, all", all | ev, rel(fn(KittyLeftControl, Mods{})), "\x1b[57442;1:3u"},
		{"alt key release, no events", all, rel(fn(KittyLeftAlt, Mods{})), ""},
		{"caps lock key, all", all, fn(KittyCapsLock, caps), "\x1b[57358;65u"},
		{"altgr key, all", all, fn(KittyISOLevel3Shift, Mods{}), "\x1b[57453u"},

		// Event types (the spec's list: key;mods:type).
		{"release unasked", d, rel(a(ctrl, "")), ""},
		{"ctrl+a repeat", d | ev, rep(a(ctrl, "")), "\x1b[97;5:2u"},
		{"ctrl+a release", d | ev, rel(a(ctrl, "")), "\x1b[97;5:3u"},
		{"a press", d | ev, a(Mods{}, "a"), "a"},
		{"a repeat", d | ev, rep(a(Mods{}, "a")), "a"},
		{"a release", d | ev, rel(a(Mods{}, "a")), "\x1b[97;1:3u"},
		{"shift+a release", d | ev, rel(a(shift, "A")), "\x1b[97;2:3u"},
		{"up repeat", d | ev, rep(fn(KittyUp, Mods{})), "\x1b[1;1:2A"},
		{"up release", d | ev, rel(fn(KittyUp, Mods{})), "\x1b[1;1:3A"},
		{"ctrl+up release", d | ev, rel(fn(KittyUp, ctrl)), "\x1b[1;5:3A"},
		{"f5 release", d | ev, rel(fn(KittyF1+4, Mods{})), "\x1b[15;1:3~"},
		{"esc release", d | ev, rel(fn(KittyEscape, Mods{})), "\x1b[27;1:3u"},
		// Enter, Tab and Backspace have no release without "all keys".
		{"enter repeat", d | ev, rep(fn(KittyEnter, Mods{})), "\r"},
		{"enter release", d | ev, rel(fn(KittyEnter, Mods{})), ""},
		{"tab release", d | ev, rel(fn(KittyTab, num)), ""},
		{"backspace release", d | ev, rel(fn(KittyBackspace, Mods{})), ""},
		{"shift+enter release", d | ev, rel(fn(KittyEnter, shift)), "\x1b[13;2:3u"},
		{"enter release, all", all | ev, rel(fn(KittyEnter, Mods{})), "\x1b[13;1:3u"},
		// Event types on their own leave presses alone where they can.
		{"ctrl+a, events only", ev, a(ctrl, ""), legacy},
		{"ctrl+a repeat, events only", ev, rep(a(ctrl, "")), "\x1b[97;5:2u"},
		{"ctrl+a release, events only", ev, rel(a(ctrl, "")), "\x1b[97;5:3u"},
		{"esc, events only", ev, fn(KittyEscape, Mods{}), "\x1b"},
		{"esc release, events only", ev, rel(fn(KittyEscape, Mods{})), "\x1b[27;1:3u"},
		{"up, events only", ev, fn(KittyUp, Mods{}), "\x1b[A"},

		// All keys as escape codes.
		{"a, all", all, a(Mods{}, "a"), "\x1b[97u"},
		{"shift+a, all", all, a(shift, "A"), "\x1b[97;2u"},
		{"caps a, all", all, a(caps, "A"), "\x1b[97;65u"},
		{"enter, all", all, fn(KittyEnter, Mods{}), "\x1b[13u"},
		{"tab, all", all, fn(KittyTab, Mods{}), "\x1b[9u"},
		{"backspace, all", all, fn(KittyBackspace, Mods{}), "\x1b[127u"},
		{"esc, all", all, fn(KittyEscape, Mods{}), "\x1b[27u"},
		{"space, all", all, Key{Code: ' ', Text: " "}, "\x1b[32u"},
		{"a release, all", all | ev, rel(a(Mods{}, "a")), "\x1b[97;1:3u"},
		{"a repeat, all", all | ev, rep(a(Mods{}, "a")), "\x1b[97;1:2u"},

		// Associated text (the spec: shift+a -> CSI 97;2;65u).
		{"shift+a, text", all | txt, a(shift, "A"), "\x1b[97;2;65u"},
		{"a, text", all | txt, a(Mods{}, "a"), "\x1b[97;;97u"},
		{"a repeat, text", all | txt | ev, rep(a(Mods{}, "a")), "\x1b[97;1:2;97u"},
		{"a release, text", all | txt | ev, rel(a(Mods{}, "a")), "\x1b[97;1:3u"},
		{"ctrl+a, text", all | txt, a(ctrl, ""), "\x1b[97;5u"},
		{"kp 1, text", all | txt, Key{Code: KittyKP0 + 1, Text: "1", Mods: num}, "\x1b[57400;129;49u"},
		{"enter, text", all | txt, fn(KittyEnter, Mods{}), "\x1b[13u"},
		{"several code points", all | txt, Key{Code: 'a', Text: "á"}, "\x1b[97;;97:769u"},
		// Text with no key (the spec's alt+a -> CSI 0;;229u), as a
		// composed character arrives.
		{"composed å", all | txt, Key{Text: "å"}, "\x1b[0;;229u"},
		{"composed å, no text flag", all, Key{Text: "å"}, "å"},
		{"composed å, disambiguate", d, Key{Text: "å"}, "å"},
		{"no key, no text", all, Key{}, ""},
		// Control characters are never text.
		{"control text", all | txt, Key{Code: 'a', Text: "\x01"}, "\x1b[97u"},
		{"C1 text", d, Key{Code: 'a', Text: "\u0085"}, "\x1b[97u"},

		// Alternate keys: shifted only with Shift, base layout after an
		// empty field when alone.
		{"ctrl+shift+a, alternates", d | alt, a(Mods{Ctrl: true, Shift: true}, ""), "\x1b[97:65;6u"},
		{"ctrl+a, alternates", d | alt, a(ctrl, ""), "\x1b[97;5u"},
		{"ctrl+shift+=", d | alt, Key{Code: '=', Shifted: '+', Mods: Mods{Ctrl: true, Shift: true}}, "\x1b[61:43;6u"},
		{"ctrl+с", d | alt, Key{Code: 'с', Shifted: 'С', Base: 'c', Mods: ctrl}, "\x1b[1089::99;5u"},
		{"ctrl+shift+с", d | alt, Key{Code: 'с', Shifted: 'С', Base: 'c', Mods: Mods{Ctrl: true, Shift: true}}, "\x1b[1089:1057:99;6u"},
		{"ctrl+с, no alternates", d, Key{Code: 'с', Shifted: 'С', Base: 'c', Mods: ctrl}, "\x1b[1089;5u"},
		{"shift+a, all, alternates, text", all | alt | txt, a(shift, "A"), "\x1b[97:65;2;65u"},
		{"с is still text", d | alt, Key{Code: 'с', Base: 'c', Text: "с"}, "с"},
		{"functional keys have none", d | alt, Key{Code: KittyUp, Shifted: 'x', Base: 'y', Mods: shift}, "\x1b[1;2A"},
		{"ctrl+с, events and alternates", ev | alt, Key{Code: 'с', Base: 'c', Mods: ctrl}, "\x1b[1089::99;5u"},
	}
	for _, tt := range tests {
		got, ok := EncodeKitty(tt.key, tt.flags)
		s := string(got)
		if !ok {
			s = legacy
			if got != nil {
				t.Errorf("%s: bytes %q along with ok=false", tt.name, got)
			}
		}
		if s != tt.want {
			t.Errorf("%s (flags %d): got %q, want %q", tt.name, tt.flags, s, tt.want)
		}
	}
}

func TestKittyCodeForSym(t *testing.T) {
	for sym, want := range map[uint32]rune{
		0xff1b: KittyEscape, 0xfe20: KittyTab, 0xffbe: KittyF1, 0xffc9: KittyF1 + 11, 0xffca: KittyF13,
		0xffe0: KittyF35, 0xffb0: KittyKP0, 0xffb9: KittyKP0 + 9, 0xff8d: KittyKPEnter, 0xff9d: KittyKPBegin,
		0xffe1: KittyLeftShift, 0xffec: KittyRightSuper, 0xfe03: KittyISOLevel3Shift,
		0x1008ff12: KittyMuteVolume, 'a': 0, 0: 0,
	} {
		if got := KittyCodeForSym(sym); got != want {
			t.Errorf("sym %#x: code %d, want %d", sym, got, want)
		}
	}
	// The numbers the protocol's table gives.
	for code, want := range map[rune]int{
		KittyCapsLock: 57358, KittyMenu: 57363, KittyF13: 57376, KittyF35: 57398, KittyKP0: 57399,
		KittyKPDecimal: 57409, KittyKPBegin: 57427, KittyMediaPlay: 57428, KittyMuteVolume: 57440,
		KittyLeftShift: 57441, KittyRightMeta: 57452, KittyISOLevel5Shift: 57454,
	} {
		if int(code) != want {
			t.Errorf("code %d, want %d", code, want)
		}
	}
}

func TestKittyKeypadText(t *testing.T) {
	for code, want := range map[rune]string{
		KittyKP0: "0", KittyKP0 + 9: "9", KittyKPDecimal: ".", KittyKPAdd: "+", KittyKPSeparator: ",",
		KittyKPEnter: "", KittyKPHome: "", KittyKPBegin: "", KittyUp: "", 'a': "",
	} {
		if got := KittyKeypadText(code); got != want {
			t.Errorf("code %d: %q, want %q", code, got, want)
		}
	}
}

func TestKittyKey(t *testing.T) {
	for _, tt := range []struct {
		key  uint32
		m    Mods
		want Key
	}{
		{30, Mods{}, Key{Code: 'a', Shifted: 'A', Text: "a"}},
		{30, Mods{Shift: true}, Key{Code: 'a', Shifted: 'A', Text: "A"}},
		{30, Mods{Caps: true}, Key{Code: 'a', Shifted: 'A', Text: "A"}},
		{30, Mods{Ctrl: true}, Key{Code: 'a', Shifted: 'A'}},
		{2, Mods{Shift: true}, Key{Code: '1', Shifted: '!', Text: "!"}},
		{2, Mods{Caps: true}, Key{Code: '1', Shifted: '!', Text: "1"}},
		{KeySpace, Mods{}, Key{Code: ' ', Text: " "}},
		{KeyEnter, Mods{}, Key{Code: KittyEnter}},
		{KeyF1 + 2, Mods{}, Key{Code: KittyF1 + 2}},
		{KeyF12, Mods{}, Key{Code: KittyF1 + 11}},
		{KeyF24, Mods{}, Key{Code: KittyF13 + 11}},
		{KeyLeftMeta, Mods{}, Key{Code: KittyLeftSuper}},
		{79, Mods{}, Key{Code: KittyKP0 + 1, Text: "1"}},
		{78, Mods{Alt: true}, Key{Code: KittyKPAdd}},
		{KeyKPEnter, Mods{}, Key{Code: KittyKPEnter}},
		{250, Mods{}, Key{}},
	} {
		tt.want.Mods = tt.m
		if got := KittyKey(tt.key, tt.m); got != tt.want {
			t.Errorf("key %d %+v: %+v, want %+v", tt.key, tt.m, got, tt.want)
		}
	}
}

// TestModifyOtherKeys checks xterm's CSI 27 ; modifiers ; code ~ form at
// both levels; "" means the key keeps its usual encoding.
func TestModifyOtherKeys(t *testing.T) {
	cs := Mods{Ctrl: true, Shift: true}
	for _, tt := range []struct {
		name   string
		code   rune
		m      Mods
		l1, l2 string
	}{
		{"a", 'a', Mods{}, "", ""},
		{"shift+a", 'A', Mods{Shift: true}, "", ""},
		{"enter", '\r', Mods{}, "", ""},
		{"shift+enter", '\r', Mods{Shift: true}, "\x1b[27;2;13~", "\x1b[27;2;13~"},
		{"ctrl+enter", '\r', Mods{Ctrl: true}, "\x1b[27;5;13~", "\x1b[27;5;13~"},
		{"alt+enter", '\r', Mods{Alt: true}, "", "\x1b[27;3;13~"},
		{"tab", '\t', Mods{}, "", ""},
		{"shift+tab", '\t', Mods{Shift: true}, "", ""},
		{"alt+shift+tab", '\t', Mods{Shift: true, Alt: true}, "", ""},
		{"ctrl+tab", '\t', Mods{Ctrl: true}, "\x1b[27;5;9~", "\x1b[27;5;9~"},
		{"ctrl+shift+tab", '\t', cs, "\x1b[27;6;9~", "\x1b[27;6;9~"},
		{"ctrl+i", 'i', Mods{Ctrl: true}, "", "\x1b[27;5;105~"},
		{"ctrl+shift+i", 'I', cs, "", "\x1b[27;6;73~"},
		{"alt+x", 'x', Mods{Alt: true}, "", "\x1b[27;3;120~"},
		{"ctrl+,", ',', Mods{Ctrl: true}, "\x1b[27;5;44~", "\x1b[27;5;44~"},
		{"ctrl+1", '1', Mods{Ctrl: true}, "\x1b[27;5;49~", "\x1b[27;5;49~"},
		{"ctrl+shift+1", '!', cs, "\x1b[27;6;33~", "\x1b[27;6;33~"},
		{"ctrl+shift+6", '^', cs, "", "\x1b[27;6;94~"},
		{"ctrl+shift+/", '?', cs, "\x1b[27;6;63~", "\x1b[27;6;63~"},
		{"ctrl+2", '2', Mods{Ctrl: true}, "", "\x1b[27;5;50~"},
		{"esc", 0x1b, Mods{}, "", ""},
		{"ctrl+esc", 0x1b, Mods{Ctrl: true}, "", "\x1b[27;5;27~"},
		{"shift+backspace", 0x7f, Mods{Shift: true}, "", "\x1b[27;2;127~"},
		{"ctrl+backspace", 0x7f, Mods{Ctrl: true}, "", "\x1b[27;5;127~"},
		{"ctrl+ж", 'ж', Mods{Ctrl: true}, "", "\x1b[27;5;1078~"},
		{"no code", 0, Mods{Ctrl: true}, "", ""},
	} {
		for level, want := range map[uint8]string{0: "", 1: tt.l1, 2: tt.l2} {
			if got := string(EncodeModifyOther(tt.code, tt.m, level)); got != want {
				t.Errorf("%s at level %d: %q, want %q", tt.name, level, got, want)
			}
		}
	}
}

// TestEncodeRuneShifted: Ctrl with the shifted characters of a US keyboard
// gives xterm's control codes.
func TestEncodeRuneShifted(t *testing.T) {
	for r, want := range map[rune]string{
		'^': "\x1e", '~': "\x1e", '_': "\x1f", '{': "\x1b", '|': "\x1c", '}': "\x1d", '?': "\x7f", '@': "\x00",
	} {
		if got := string(EncodeRune(r, true, false)); got != want {
			t.Errorf("Ctrl+%c: %q, want %q", r, got, want)
		}
	}
	if got := EncodeRune('#', true, false); got != nil {
		t.Errorf("Ctrl+#: %q, want nil", got)
	}
}
