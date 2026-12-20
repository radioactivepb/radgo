package window

import (
	"errors"
	"testing"
)

func TestParseShortcutFor(t *testing.T) {
	type want struct {
		mods Mods
		key  Key
		plus bool
	}
	cases := []struct {
		in       string
		mac, oth want
	}{
		{"Primary+S", want{ModSuper, KeyS, false}, want{ModCtrl, KeyS, false}},
		{"primary+shift+z", want{ModSuper | ModShift, KeyZ, false}, want{ModCtrl | ModShift, KeyZ, false}},
		{"Ctrl+Tab", want{ModCtrl, KeyTab, false}, want{ModCtrl, KeyTab, false}},
		{"Control+Page Down", want{ModCtrl, KeyPageDown, false}, want{ModCtrl, KeyPageDown, false}},
		{"Alt+F4", want{ModAlt, KeyF4, false}, want{ModAlt, KeyF4, false}},
		{"Option+Opt+X", want{}, want{}}, // repeated modifier: bad, see below
		{"F5", want{0, KeyF5, false}, want{0, KeyF5, false}},
		{"⌘S", want{ModSuper, KeyS, false}, want{ModSuper, KeyS, false}},
		{"⇧⌘S", want{ModSuper | ModShift, KeyS, false}, want{ModSuper | ModShift, KeyS, false}},
		{"⌃⌥Space", want{ModCtrl | ModAlt, KeySpace, false}, want{ModCtrl | ModAlt, KeySpace, false}},
		{"Cmd+Q", want{ModSuper, KeyQ, false}, want{ModSuper, KeyQ, false}},
		{"Win+E", want{ModSuper, KeyE, false}, want{ModSuper, KeyE, false}},
		{"Meta+E", want{ModSuper, KeyE, false}, want{ModSuper, KeyE, false}},
		{"Primary+Ctrl+F", want{ModSuper | ModCtrl, KeyF, false}, want{ModCtrl, KeyF, false}},
		{"Ctrl++", want{ModCtrl, KeyEqual, true}, want{ModCtrl, KeyEqual, true}},
		{"Primary+Plus", want{ModSuper, KeyEqual, true}, want{ModCtrl, KeyEqual, true}},
		{"Ctrl+=", want{ModCtrl, KeyEqual, false}, want{ModCtrl, KeyEqual, false}},
		{"KP+", want{0, KeyKPAdd, false}, want{0, KeyKPAdd, false}},
		{"Ctrl+Num+", want{ModCtrl, KeyKPAdd, false}, want{ModCtrl, KeyKPAdd, false}},
		{"Ctrl+KP-", want{ModCtrl, KeyKPSubtract, false}, want{ModCtrl, KeyKPSubtract, false}},
		{"+", want{0, KeyEqual, true}, want{0, KeyEqual, true}},
		{"⌘+", want{ModSuper, KeyEqual, true}, want{ModSuper, KeyEqual, true}},
		{" Primary + Esc ", want{ModSuper, KeyEscape, false}, want{ModCtrl, KeyEscape, false}},
	}
	for _, c := range cases {
		for _, mac := range []bool{true, false} {
			w := c.oth
			if mac {
				w = c.mac
			}
			sc, ok := parseShortcutFor(c.in, mac)
			if w.key == KeyUnknown {
				if ok {
					t.Errorf("%q mac=%v: parsed as %+v, want an error", c.in, mac, sc)
				}
				continue
			}
			if !ok || sc != (Shortcut{w.mods, w.key, w.plus}) {
				t.Errorf("%q mac=%v: got %+v %v, want %+v", c.in, mac, sc, ok, w)
			}
		}
	}
}

func TestParseShortcutBad(t *testing.T) {
	for _, s := range []string{"", " ", "Primary+", "Ctrl+", "Foo+S", "Ctrl+Ctrl+S", "Ctrl+Control+S",
		"Primary+Primary+S", "⌘⌘S", "⌘Cmd+S", "Ctrl+Nope", "S+Ctrl", "Unknown"} {
		sc, err := ParseShortcut(s)
		if !errors.Is(err, ErrBadShortcut) || sc != (Shortcut{}) {
			t.Errorf("%q: got %+v, %v; want ErrBadShortcut", s, sc, err)
		}
	}
}

func TestMustParseShortcutPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("no panic")
		}
	}()
	MustParseShortcut("Primary+")
}

func TestParseShortcutPrimary(t *testing.T) {
	sc := MustParseShortcut("Primary+S")
	if sc.Mods != ModPrimary || sc.Key != KeyS {
		t.Errorf("got %+v, want ModPrimary+S", sc)
	}
}

func TestShortcutFormat(t *testing.T) {
	cases := []struct {
		sc                 Shortcut
		mac, linux, window string
	}{
		{Shortcut{}, "", "", ""},
		{Shortcut{ModCtrl, KeyS, false}, "⌃S", "Ctrl+S", "Ctrl+S"},
		{Shortcut{ModSuper | ModShift, KeyZ, false}, "⇧⌘Z", "Shift+Super+Z", "Shift+Win+Z"},
		{Shortcut{ModCtrl | ModAlt | ModShift | ModSuper, KeyF5, false}, "⌃⌥⇧⌘F5", "Ctrl+Alt+Shift+Super+F5", "Ctrl+Alt+Shift+Win+F5"},
		{Shortcut{ModCtrl, KeyEqual, true}, "⌃+", "Ctrl++", "Ctrl++"},
		{Shortcut{ModCtrl, KeyEqual, false}, "⌃=", "Ctrl+=", "Ctrl+="},
		{Shortcut{ModCtrl, KeyPageDown, false}, "⌃⇟", "Ctrl+Page Down", "Ctrl+Page Down"},
		{Shortcut{ModSuper, KeyBackspace, false}, "⌘⌫", "Super+Backspace", "Win+Backspace"},
		{Shortcut{ModCtrl, KeyEscape, false}, "⌃⎋", "Ctrl+Escape", "Ctrl+Escape"},
		{Shortcut{ModSuper, KeyEnter, false}, "⌘↩", "Super+Enter", "Win+Enter"},
		{Shortcut{0, KeyDelete, false}, "⌦", "Delete", "Delete"},
		{Shortcut{0, KeyKPEnter, false}, "⌤", "KPEnter", "KPEnter"},
		{Shortcut{ModAlt, KeyTab, false}, "⌥⇥", "Alt+Tab", "Alt+Tab"},
		{Shortcut{ModCtrl, KeyPageUp, false}, "⌃⇞", "Ctrl+Page Up", "Ctrl+Page Up"},
		{Shortcut{0, KeyHome, false}, "↖", "Home", "Home"},
		{Shortcut{0, KeyEnd, false}, "↘", "End", "End"},
		{Shortcut{ModShift, KeyLeft, false}, "⇧←", "Shift+Left", "Shift+Left"},
		{Shortcut{0, KeySpace, false}, "Space", "Space", "Space"},
		{Shortcut{0, KeyKPAdd, false}, "KP+", "KP+", "KP+"},
		{Shortcut{ModSuper, KeyBackslash, false}, "⌘\\", "Super+\\", "Win+\\"},
	}
	for _, c := range cases {
		for goos, want := range map[string]string{"darwin": c.mac, "linux": c.linux, "windows": c.window} {
			if got := c.sc.format(goos); got != want {
				t.Errorf("%+v on %s: got %q, want %q", c.sc, goos, got, want)
			}
		}
	}
}

// Every key with every modifier set formats and parses back on each
// platform.
func TestShortcutRoundTrip(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		mac := goos == "darwin"
		for k := KeyUnknown + 1; k < keyCount; k++ {
			for m := Mods(0); m < 16; m++ {
				for _, plus := range []bool{false, true} {
					if plus && k != KeyEqual {
						continue
					}
					sc := Shortcut{m, k, plus}
					s := sc.format(goos)
					got, ok := parseShortcutFor(s, mac)
					if !ok || got != sc {
						t.Fatalf("%s: %+v formats as %q, parses as %+v %v", goos, sc, s, got, ok)
					}
				}
			}
		}
	}
}

// Glyphs and names both parse, on every platform.
func TestParseShortcutGlyphKeys(t *testing.T) {
	for k, g := range keyGlyphs {
		for _, in := range []string{g, "⌘" + g, "Ctrl+" + g, "Ctrl+" + keyLabel(k)} {
			for _, mac := range []bool{true, false} {
				sc, ok := parseShortcutFor(in, mac)
				if !ok || sc.Key != k {
					t.Errorf("%q (mac %v): %+v %v, want key %v", in, mac, sc, ok, k)
				}
			}
		}
	}
}

func TestShortcutMatch(t *testing.T) {
	ctrlS := Shortcut{ModCtrl, KeyS, false}
	plus := Shortcut{ModCtrl, KeyEqual, true}
	cases := []struct {
		sc   Shortcut
		e    KeyEvent
		want bool
	}{
		{ctrlS, KeyEvent{Key: KeyS, Mods: ModCtrl, Pressed: true}, true},
		{ctrlS, KeyEvent{Key: KeyS, Mods: ModCtrl | ModCapsLock | ModNumLock, Pressed: true}, true},
		{ctrlS, KeyEvent{Key: KeyS, Mods: ModCtrl, Pressed: true, Repeat: true}, true},
		{ctrlS, KeyEvent{Key: KeyS, Mods: ModCtrl}, false}, // release
		{ctrlS, KeyEvent{Key: KeyS, Mods: ModCtrl | ModShift, Pressed: true}, false},
		{ctrlS, KeyEvent{Key: KeyS, Pressed: true}, false},
		{ctrlS, KeyEvent{Key: KeyA, Mods: ModCtrl, Pressed: true}, false},
		{plus, KeyEvent{Key: KeyEqual, Mods: ModCtrl | ModShift, Pressed: true}, true},
		{plus, KeyEvent{Key: KeyEqual, Mods: ModCtrl, Pressed: true}, true},
		{plus, KeyEvent{Key: KeyKPAdd, Mods: ModCtrl, Pressed: true}, true},
		{plus, KeyEvent{Key: KeyKPAdd, Mods: ModCtrl | ModShift, Pressed: true}, false},
		{Shortcut{ModCtrl, KeyEqual, false}, KeyEvent{Key: KeyEqual, Mods: ModCtrl | ModShift, Pressed: true}, false},
		{Shortcut{ModCtrl, KeyEqual, false}, KeyEvent{Key: KeyKPAdd, Mods: ModCtrl, Pressed: true}, false},
		{Shortcut{}, KeyEvent{Pressed: true}, false},
	}
	for _, c := range cases {
		if got := c.sc.Match(c.e); got != c.want {
			t.Errorf("%+v.Match(%+v) = %v, want %v", c.sc, c.e, got, c.want)
		}
	}
}

func FuzzParseShortcut(f *testing.F) {
	for _, s := range []string{"Primary+S", "⇧⌘S", "Ctrl++", "Ctrl+Num+", "KP+", "+", "Alt+Page Down", "Primary+"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, goos := range []string{"darwin", "linux", "windows"} {
			mac := goos == "darwin"
			sc, ok := parseShortcutFor(s, mac)
			if !ok {
				continue
			}
			back, ok := parseShortcutFor(sc.format(goos), mac)
			if !ok || back != sc {
				t.Fatalf("%s: %q parses as %+v, formats as %q, parses back as %+v %v", goos, s, sc, sc.format(goos), back, ok)
			}
		}
	})
}
