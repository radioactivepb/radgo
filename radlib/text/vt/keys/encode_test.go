package keys

import "testing"

// lay is a character key at pos on a layout where it types plain, shifted with
// Shift, and typed now.
func lay(code, pos Code, plain, shifted, typed rune, m Mods) Key {
	k := Key{Code: code, Position: pos, Plain: plain, Shifted: shifted, Typed: typed, Mods: m}
	if !m.Ctrl && !m.Alt && typed != 0 {
		k.Text = string(typed)
	}
	return k
}

func TestEncodeKey(t *testing.T) {
	var none Mods
	shift, ctrl, alt, super, num := Mods{Shift: true}, Mods{Ctrl: true}, Mods{Alt: true}, Mods{Super: true}, Mods{Num: true}
	cs, ca := Mods{Ctrl: true, Shift: true}, Mods{Ctrl: true, Alt: true}
	app := Modes{AppKeypad: true, AppCursor: true}
	kitty := func(f KittyFlags) Modes { return Modes{KittyFlags: f} }
	const d, ev, alts, all, txt = KittyDisambiguate, KittyEventTypes, KittyAlternates, KittyAllKeys, KittyText
	with := func(k Key, text string) Key { k.Text = text; return k }
	dead := func(k Key) Key { k.Dead = true; return k }
	used := func(k Key, u Mods) Key { k.Used = u; return k }
	event := func(k Key, e Event) Key { k.Event = e; return k }
	release := func(k Key) Key { k.Event, k.Text, k.Typed = Release, "", 0; return k }
	ru := func(m Mods) Key { return lay(0, KeyC, 'с', 'С', 'с', m) }
	ü := func(m Mods) Key { return lay(0, KeyLeftBracket, 'ü', 'Ü', 'ü', m) }
	for _, c := range []struct {
		name  string
		k     Key
		modes Modes
		want  string
	}{
		{"a", USKey(KeyA, none), Modes{}, "a"},
		{"Shift+a", USKey(KeyA, shift), Modes{}, "A"},
		{"Ctrl+a", USKey(KeyA, ctrl), Modes{}, "\x01"},
		{"Alt+Shift+1", USKey(Key1, Mods{Alt: true, Shift: true}), Modes{}, "\x1b!"},
		{"Ctrl+Alt+a", USKey(KeyA, ca), Modes{}, "\x1b\x01"},
		{"Up", Key{Code: KeyUp}, Modes{}, "\x1b[A"},
		{"Up, application cursor keys", Key{Code: KeyUp}, app, "\x1bOA"},
		{"Ctrl+Up", Key{Code: KeyUp, Mods: ctrl}, app, "\x1b[1;5A"},
		{"Enter", Key{Code: KeyEnter}, Modes{Newline: true}, "\r\n"},
		{"Shift+Tab", Key{Code: KeyTab, Mods: shift}, Modes{}, "\x1b[Z"},
		{"a Shift key", Key{Code: KeyLeftShift, Mods: shift}, Modes{}, ""},
		{"no key", Key{}, Modes{}, ""},
		{"text alone", Key{Text: "漢字"}, Modes{}, "漢字"},
		{"a release", release(USKey(KeyA, none)), Modes{}, ""},
		{"Super+a", USKey(KeyA, super), Modes{}, "a"},

		// Text decides.
		{"a dead key", lay(0, KeyEqual, '´', '`', 0, none), Modes{}, ""},
		{"a dead key, kitty", lay(0, KeyEqual, '´', '`', 0, none), kitty(d), ""},
		{"a dead key with Ctrl", dead(lay(0, KeyEqual, '´', '`', 0, ctrl)), Modes{}, ""},
		{"Typed not given, Ctrl", Key{Code: KeyC, Plain: 'c', Mods: ctrl}, Modes{}, "\x03"},
		{"Typed not given, Alt", Key{Plain: 'ü', Shifted: 'Ü', Mods: Mods{Alt: true}}, Modes{}, "\x1bü"},
		{"Typed not given, Alt+Shift", Key{Plain: 'ü', Shifted: 'Ü', Mods: Mods{Alt: true, Shift: true}}, Modes{}, "\x1bÜ"},
		{"Typed not given, Alt with Caps Lock", Key{Plain: 'ü', Shifted: 'Ü', Mods: Mods{Alt: true, Caps: true}}, Modes{}, "\x1bÜ"},
		{"Typed not given, Alt with Caps Lock and a digit", Key{Plain: '1', Shifted: '!', Mods: Mods{Alt: true, Caps: true}}, Modes{}, "\x1b1"},
		{"Typed and Shifted not given, Alt+Shift", Key{Plain: 'ü', Mods: Mods{Alt: true, Shift: true}}, Modes{}, "\x1bü"},
		{"after a dead key", with(lay(KeyX, KeyX, 'x', 'X', 'x', none), "´x"), Modes{}, "´x"},
		{"no text", Key{Code: KeyA}, Modes{}, ""},
		{"no text, layout not known", with(Key{Code: KeyQ}, "é"), kitty(all), "\x1b[233u"},
		{"control characters are no text", with(Key{Code: KeyEnter}, "\r"), Modes{}, "\r"},

		// Layouts.
		{"Russian Ctrl+C", ru(ctrl), Modes{}, "\x03"},
		{"Russian Ctrl+A beside AZERTY", lay(KeyA, KeyQ, 'й', 'Й', 'й', ctrl), Modes{}, "\x01"},
		{"Russian Alt+C", ru(alt), Modes{}, "\x1bс"},
		{"German Ctrl+ü", ü(ctrl), Modes{}, "ü"},
		{"German Ctrl+ü, modifyOtherKeys", ü(ctrl), Modes{ModifyOtherKeys: 2}, "\x1b[27;5;252~"},
		{"German Ctrl+Shift+7", lay(Key7, Key7, '7', '/', '/', cs), Modes{}, "\x1f"},
		{"AltGr as Ctrl+Alt", with(used(lay(KeyQ, KeyQ, 'q', 'Q', '@', ca), ca), "@"), Modes{}, "@"},
		{"AltGr as Ctrl+Alt, all keys", with(used(lay(KeyQ, KeyQ, 'q', 'Q', '@', ca), ca), "@"), kitty(all | txt), "\x1b[113;;64u"},
		{"Option+a", with(used(lay(KeyA, KeyA, 'a', 'A', 'å', alt), alt), "å"), Modes{}, "å"},
		{"Ctrl+Option+a", used(lay(KeyA, KeyA, 'a', 'A', 'å', ca), alt), Modes{}, "\x01"},
		{"Ctrl+Shift+Option+-", used(lay(KeyMinus, KeyMinus, '-', '_', '—', Mods{Ctrl: true, Shift: true, Alt: true}), alt), Modes{}, "\x1f"},

		// The keypad.
		{"keypad 5", USKey(KeyKP5, num), app, "5"},
		{"keypad 5, no Num Lock", USKey(KeyKP5, none), app, "\x1bOu"},
		{"keypad 5 that navigates", Key{Code: KeyKPBegin}, app, "\x1bOE"},
		{"keypad 7 that navigates, kitty", Key{Code: KeyKPHome}, kitty(d), "\x1b[57423u"},
		{"keypad 0, Ctrl", USKey(KeyKP0, Mods{Ctrl: true, Num: true}), Modes{}, "0"},
		{"keypad 4, Ctrl", USKey(KeyKP4, Mods{Ctrl: true, Num: true}), Modes{}, "4"},
		{"keypad 4, Ctrl, no text and no Num Lock", Key{Code: KeyKP4, Mods: ctrl}, app, "4"},
		{"keypad 4, Ctrl, modifyOtherKeys", USKey(KeyKP4, Mods{Ctrl: true, Num: true}), Modes{ModifyOtherKeys: 2}, "4"},
		{"keypad 4, Ctrl, kitty", USKey(KeyKP4, Mods{Ctrl: true, Num: true}), kitty(d), "\x1b[57403;133u"},
		{"keypad 4, Alt", USKey(KeyKP4, Mods{Alt: true, Num: true}), Modes{}, "\x1b4"},
		{"keypad 4, Ctrl+Alt", USKey(KeyKP4, Mods{Ctrl: true, Alt: true, Num: true}), Modes{}, "\x1b4"},
		{"keypad 4 that navigates, Ctrl", Key{Code: KeyKPLeft, Mods: ctrl}, Modes{}, "\x1b[1;5D"},
		{"keypad /, Ctrl", USKey(KeyKPDivide, ctrl), Modes{}, "/"},
		{"keypad decimal key, Ctrl", Key{Code: KeyKPDecimal, Plain: ',', Mods: ctrl}, Modes{}, ","},
		{"4, Ctrl", USKey(Key4, ctrl), Modes{}, "\x1c"},
		{"keypad Enter", Key{Code: KeyKPEnter}, app, "\x1bOM"},
		{"keypad +, kitty first", USKey(KeyKPAdd, none), Modes{AppKeypad: true, KittyFlags: d}, "+"},
		{"keypad +, flags for no press", USKey(KeyKPAdd, none), Modes{AppKeypad: true, KittyFlags: alts}, "\x1bOk"},
		{"a decimal key that types a comma", with(Key{Code: KeyKPDecimal, Mods: num}, ","), kitty(all), "\x1b[57416;129u"},
		{"its layout does not matter", with(Key{Code: KeyKP7, Plain: '7', Shifted: '7', Typed: '7'}, "7"), kitty(all), "\x1b[57406u"},

		// modifyOtherKeys.
		{"Ctrl+Shift+a", USKey(KeyA, cs), Modes{ModifyOtherKeys: 2}, "\x1b[27;6;65~"},
		{"Ctrl+Shift+a, layout not known", Key{Code: KeyA, Mods: cs}, Modes{ModifyOtherKeys: 2}, "\x1b[27;6;65~"},
		{"Ctrl+Enter", Key{Code: KeyEnter, Mods: ctrl}, Modes{ModifyOtherKeys: 1}, "\x1b[27;5;13~"},
		{"a", USKey(KeyA, none), Modes{ModifyOtherKeys: 2}, "a"},

		// kitty.
		{"kitty a", USKey(KeyA, none), kitty(d), "a"},
		{"kitty Escape", Key{Code: KeyEscape}, kitty(d), "\x1b[27u"},
		{"kitty Ctrl+a", USKey(KeyA, ctrl), kitty(d), "\x1b[97;5u"},
		{"kitty Super+a", USKey(KeyA, super), kitty(d), "\x1b[97;9u"},
		{"kitty comes before modifyOtherKeys", USKey(KeyA, ctrl), Modes{KittyFlags: d, ModifyOtherKeys: 2}, "\x1b[97;5u"},
		{"kitty Russian Ctrl+C", ru(ctrl), kitty(d | alts), "\x1b[1089::99;5u"},
		{"kitty German Ctrl+Shift+7", lay(Key7, Key7, '7', '/', '/', cs), kitty(d | alts), "\x1b[55:47;6u"},
		{"kitty event types leave Ctrl+a", USKey(KeyA, ctrl), kitty(ev), "\x01"},
		{"kitty repeat", event(USKey(KeyA, ctrl), Repeat), kitty(d | ev), "\x1b[97;5:2u"},
		{"kitty release", release(USKey(KeyA, none)), kitty(d | ev), "\x1b[97;1:3u"},
		{"kitty release, not asked for", release(USKey(KeyA, none)), kitty(d), ""},
		{"kitty all keys", USKey(Key1, shift), kitty(all | txt | alts), "\x1b[49:33;2;33u"},
		{"kitty a Shift key", Key{Code: KeyLeftShift, Mods: shift}, kitty(all), "\x1b[57441;2u"},
		{"kitty composed text", Key{Text: "å"}, kitty(all | txt), "\x1b[0;;229u"},
	} {
		b := Encode(c.k, c.modes)
		if got := string(b); got != c.want {
			t.Errorf("%s: %q, want %q\n%+v in %+v", c.name, got, c.want, c.k, c.modes)
		}
		if len(b) == 0 && b != nil {
			t.Errorf("%s: empty, want nil", c.name)
		}
	}
}

func TestUSKey(t *testing.T) {
	for _, c := range []struct {
		code Code
		m    Mods
		want Key
	}{
		{KeyA, Mods{}, Key{Plain: 'a', Shifted: 'A', Typed: 'a', Text: "a"}},
		{KeyA, Mods{Caps: true}, Key{Plain: 'a', Shifted: 'A', Typed: 'A', Text: "A"}},
		{Key1, Mods{Shift: true, Caps: true}, Key{Plain: '1', Shifted: '!', Typed: '!', Text: "!"}},
		{KeyKP1, Mods{Num: true}, Key{Text: "1"}},
		{KeyF1, Mods{}, Key{}},
		{250, Mods{}, Key{}},
	} {
		c.want.Code, c.want.Position, c.want.Mods = c.code, c.code, c.m
		if got := USKey(c.code, c.m); got != c.want {
			t.Errorf("%d %+v: %+v, want %+v", c.code, c.m, got, c.want)
		}
	}
}

func TestKittyCode(t *testing.T) {
	for c, want := range map[Code]rune{
		KeyA: 'a', Key1: '1', KeySpace: ' ', KeyEnter: kittyEnter, KeyF1 + 2: kittyF1 + 2, KeyF12: kittyF1 + 11, KeyF24: kittyF13 + 11,
		KeyLeftSuper: kittyLeftSuper, KeyKP1: kittyKP0 + 1, KeyKPAdd: kittyKPAdd, KeyKPEnter: kittyKPEnter, KeyKPEnd: kittyKPEnd, 250: 0,
	} {
		if got := kittyCode(c); got != want {
			t.Errorf("key %d is %d, want %d", c, got, want)
		}
	}
}
