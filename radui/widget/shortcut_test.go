package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

func TestParseShortcut(t *testing.T) {
	cases := []struct {
		in   string
		mods window.Mods
		key  window.Key
		ok   bool
	}{
		{"Ctrl+S", window.ModCtrl, window.KeyS, true},
		{"ctrl+shift+s", window.ModCtrl | window.ModShift, window.KeyS, true},
		{"Alt+F4", window.ModAlt, window.KeyF4, true},
		{"F5", 0, window.KeyF5, true},
		{"Del", 0, window.KeyDelete, true},
		{"Ctrl+Enter", window.ModCtrl, window.KeyEnter, true},
		{"Ctrl++", window.ModCtrl, window.KeyEqual, true},
		{"Ctrl+-", window.ModCtrl, window.KeyMinus, true},
		{"⌘S", window.ModSuper, window.KeyS, true},
		{"⇧⌘S", window.ModSuper | window.ModShift, window.KeyS, true},
		{"Cmd+O", window.ModSuper, window.KeyO, true},
		{"Ctrl+Plus", window.ModCtrl, window.KeyEqual, true},
		{"Ctrl+Page Down", window.ModCtrl, window.KeyPageDown, true},
		{"Ctrl+Shift+Page Up", window.ModCtrl | window.ModShift, window.KeyPageUp, true},
		{"Num Lock", 0, window.KeyNumLock, true},
		{"Alt+Print Screen", window.ModAlt, window.KeyPrintScreen, true},
		{"KP+", 0, window.KeyKPAdd, true},
		{"Num+", 0, window.KeyKPAdd, true},
		{"Ctrl+Num+", window.ModCtrl, window.KeyKPAdd, true},
		{"Ctrl+Numpad Plus", window.ModCtrl, window.KeyKPAdd, true},
		{"Ctrl+KP-", window.ModCtrl, window.KeyKPSubtract, true},
		{"Ctrl+Numpad 5", window.ModCtrl, window.KeyKP5, true},
		{"Keypad Enter", 0, window.KeyKPEnter, true},
		{"Ctrl+Comma", window.ModCtrl, window.KeyComma, true},
		{"", 0, 0, false},
		{"Ctrl+", 0, 0, false},
		{"Hyper+S", 0, 0, false},
		{"Ctrl+Nope", 0, 0, false},
	}
	for _, c := range cases {
		m, k, ok := parseShortcut(c.in)
		if ok != c.ok || (ok && (m != c.mods || k != c.key)) {
			t.Errorf("parseShortcut(%q) = %v, %v, %v; want %v, %v, %v", c.in, m, k, ok, c.mods, c.key, c.ok)
		}
	}
}

// TestParseKeyAll checks ParseKey(k.String()) == k for every key, and
// that the spaced spellings of String's names parse to the same key.
func TestParseKeyAll(t *testing.T) {
	for k := window.Key(1); k < window.Key(200); k++ {
		if s := k.String(); !strings.HasPrefix(s, "Key(") {
			if got, ok := window.ParseKey(s); !ok || got != k {
				t.Errorf("ParseKey(%q) = %v, %v; want %v", s, got, ok, k)
			}
			if got, ok := window.ParseKey(strings.ToUpper(s)); !ok || got != k {
				t.Errorf("ParseKey(%q) = %v, %v; want %v", strings.ToUpper(s), got, ok, k)
			}
		}
	}
	for in, want := range map[string]window.Key{
		"Page Down": window.KeyPageDown, "page up": window.KeyPageUp, "Num Lock": window.KeyNumLock,
		"Caps Lock": window.KeyCapsLock, "Scroll Lock": window.KeyScrollLock, "Print Screen": window.KeyPrintScreen,
		"Left Shift": window.KeyLeftShift, "Right Ctrl": window.KeyRightCtrl, "KP Enter": window.KeyKPEnter,
		"Num+": window.KeyKPAdd, "Num -": window.KeyKPSubtract, "Num*": window.KeyKPMultiply, "Num/": window.KeyKPDivide,
		"Num.": window.KeyKPDecimal, "Num=": window.KeyKPEqual, "Num 0": window.KeyKP0, "Numpad9": window.KeyKP9,
		"Page-Down": window.KeyPageDown, "+": window.KeyEqual,
	} {
		if got, ok := window.ParseKey(in); in != "+" && (!ok || got != want) {
			t.Errorf("ParseKey(%q) = %v, %v; want %v", in, got, ok, want)
		}
	}
}

// TestMatchShortcutPlus: a plus matches Equal with Shift added and the
// keypad plus, with exactly the label's other modifiers.
func TestMatchShortcutPlus(t *testing.T) {
	ev := func(m window.Mods, k window.Key) *KeyEvent { return &KeyEvent{Key: k, Mods: m, Pressed: true} }
	c, sh, alt := window.ModCtrl, window.ModShift, window.ModAlt
	cases := []struct {
		label string
		e     *KeyEvent
		want  bool
	}{
		{"Ctrl++", ev(c, window.KeyEqual), true},
		{"Ctrl++", ev(c|sh, window.KeyEqual), true},
		{"Ctrl+Plus", ev(c|sh, window.KeyEqual), true},
		{"Ctrl++", ev(c, window.KeyKPAdd), true},
		{"Ctrl++", ev(c|window.ModNumLock, window.KeyKPAdd), true},
		{"Ctrl++", ev(c|alt, window.KeyEqual), false},
		{"Ctrl++", ev(c|alt|sh, window.KeyEqual), false},
		{"Ctrl++", ev(c|alt, window.KeyKPAdd), false},
		{"Ctrl++", ev(sh, window.KeyEqual), false},
		{"Ctrl++", ev(c, window.KeyMinus), false},
		{"Ctrl+Shift++", ev(c|sh, window.KeyEqual), true},
		{"Ctrl+Shift++", ev(c|sh, window.KeyKPAdd), true},
		{"Ctrl+Shift++", ev(c, window.KeyEqual), false},
		{"Ctrl+=", ev(c, window.KeyEqual), true},
		{"Ctrl+=", ev(c|sh, window.KeyEqual), false},
		{"Ctrl+=", ev(c, window.KeyKPAdd), false},
		{"Ctrl+KP+", ev(c, window.KeyKPAdd), true},
		{"Ctrl+KP+", ev(c, window.KeyEqual), false},
		{"Ctrl+KP+", ev(c|sh, window.KeyEqual), false},
		{"Ctrl+Page Down", ev(c, window.KeyPageDown), true},
		{"Num Lock", ev(0, window.KeyNumLock), true},
	}
	for _, tc := range cases {
		if got := matchShortcut(tc.label, tc.e); got != tc.want {
			t.Errorf("matchShortcut(%q, %v+%v) = %v; want %v", tc.label, tc.e.Mods, tc.e.Key, got, tc.want)
		}
	}
}

func TestParseKeyRoundTrip(t *testing.T) {
	for _, k := range []window.Key{window.KeyA, window.Key7, window.KeyF12, window.KeyKP3, window.KeyEnter, window.KeyPageDown, window.KeySlash} {
		if got, ok := window.ParseKey(k.String()); !ok || got != k {
			t.Errorf("ParseKey(%q) = %v, %v", k.String(), got, ok)
		}
	}
}

func TestMenuBarShortcutBinds(t *testing.T) {
	var saved, savedAs, sub, off int
	b := NewMenuBar().
		AddMenu("File",
			&MenuItem{Label: "Save", Shortcut: "Ctrl+S", Action: func() { saved++ }},
			&MenuItem{Label: "Save As", Shortcut: "Ctrl+Shift+S", Action: func() { savedAs++ }},
			Sep(),
			&MenuItem{Label: "Off", Shortcut: "Ctrl+Q", Disabled: true, Action: func() { off++ }},
			&MenuItem{Label: "More", Submenu: []*MenuItem{
				{Label: "Sub", Shortcut: "F7", Action: func() { sub++ }},
			}})
	r, _ := newTestRoot(t, 400, 200, Column(b, NewLabel("body")))
	press(r, window.KeyS, window.ModCtrl)
	press(r, window.KeyS, window.ModCtrl|window.ModShift)
	press(r, window.KeyS, window.ModCtrl|window.ModCapsLock) // Caps Lock ignored
	press(r, window.KeyQ, window.ModCtrl)
	press(r, window.KeyF7, 0)
	press(r, window.KeyS, 0) // no modifier: nothing
	if saved != 2 || savedAs != 1 || off != 0 || sub != 1 {
		t.Fatalf("saved %d savedAs %d off %d sub %d; want 2 1 0 1", saved, savedAs, off, sub)
	}

	// Root.OnKey comes first and can take the key.
	r.OnKey = func(e *KeyEvent) bool { return e.Shortcut(window.ModCtrl, window.KeyS) }
	press(r, window.KeyS, window.ModCtrl)
	if saved != 2 {
		t.Errorf("OnKey took Ctrl+S but Save ran")
	}
	r.OnKey = nil

	// A focused widget that uses the key keeps it.
	f := NewTextField("x")
	r.SetContent(Column(b, f))
	r.SetFocus(f)
	f.OnKey = func(e *KeyEvent) bool { return e.Key == window.KeyF7 }
	press(r, window.KeyF7, 0)
	if sub != 1 {
		t.Errorf("focused field took F7 but Sub ran")
	}
	press(r, window.KeyS, window.ModCtrl) // field doesn't use Ctrl+S
	if saved != 3 {
		t.Errorf("Ctrl+S from a focused field: saved %d, want 3", saved)
	}

	// Not while a modal dialog is open, nor when the bar is hidden.
	r.SetFocus(nil)
	l := &Layer{Widget: NewLabel("dlg"), Modal: true, Center: true}
	r.Push(l)
	press(r, window.KeyS, window.ModCtrl)
	r.Pop(l)
	b.SetHidden(true)
	press(r, window.KeyS, window.ModCtrl)
	if saved != 3 {
		t.Errorf("modal or hidden: saved %d, want 3", saved)
	}
}

func TestSearchFieldOnKeySeesEnterEscape(t *testing.T) {
	var submits, keys int
	s := NewSearchField("find", nil)
	s.OnSubmit = func(string) { submits++ }
	r, _ := newTestRoot(t, 300, 80, Column(s))
	r.SetFocus(s)
	typeText(r, "abc")

	// OnKey that takes Enter and Escape: the field leaves them alone.
	s.OnKey = func(e *KeyEvent) bool {
		if e.Key == window.KeyEnter || e.Key == window.KeyEscape {
			if e.Pressed {
				keys++
			}
			return true
		}
		return false
	}
	press(r, window.KeyEnter, 0)
	press(r, window.KeyEscape, 0)
	if keys != 2 || submits != 0 || s.Text() != "abc" {
		t.Fatalf("OnKey took Enter/Escape: keys %d submits %d text %q; want 2 0 abc", keys, submits, s.Text())
	}

	// OnKey that passes them on: Enter submits, Escape clears, and OnKey
	// runs once per key, not twice.
	calls := 0
	s.OnKey = func(e *KeyEvent) bool {
		if e.Pressed {
			calls++
		}
		return false
	}
	press(r, window.KeyEnter, 0)
	press(r, window.KeyEscape, 0)
	press(r, window.KeyLeft, 0)
	if submits != 1 || s.Text() != "" || calls != 3 {
		t.Errorf("submits %d text %q OnKey calls %d; want 1, empty, 3", submits, s.Text(), calls)
	}
}

// A disabled MenuBar, or one inside a disabled container, gets no input,
// so its shortcuts don't run either.
func TestMenuBarShortcutDisabled(t *testing.T) {
	saved := 0
	b := NewMenuBar().AddMenu("File", &MenuItem{Label: "Save", Shortcut: "Ctrl+S", Action: func() { saved++ }})
	box := Column(b)
	r, _ := newTestRoot(t, 400, 200, Column(box, NewLabel("body")))
	b.SetDisabled(true)
	press(r, window.KeyS, window.ModCtrl)
	b.SetDisabled(false)
	box.SetDisabled(true)
	press(r, window.KeyS, window.ModCtrl)
	if saved != 0 {
		t.Fatalf("disabled menu bar ran Save %d times", saved)
	}
	box.SetDisabled(false)
	press(r, window.KeyS, window.ModCtrl)
	if saved != 1 {
		t.Errorf("re-enabled menu bar: saved %d, want 1", saved)
	}
}

// "Primary+" binds window.ModPrimary (Command on macOS, Control
// elsewhere); "Ctrl+" binds Control on every platform.
func TestMenuBarPrimaryShortcut(t *testing.T) {
	var saved, tabbed int
	b := NewMenuBar().AddMenu("File",
		&MenuItem{Label: "Save", Shortcut: "Primary+S", Action: func() { saved++ }},
		&MenuItem{Label: "Next Tab", Shortcut: "Ctrl+Tab", Action: func() { tabbed++ }},
	)
	press := func(m window.Mods, k window.Key) bool {
		return b.Shortcut(&KeyEvent{Key: k, Mods: m, Pressed: true})
	}
	if !press(window.ModPrimary, window.KeyS) || saved != 1 {
		t.Errorf("Primary+S not bound to ModPrimary (saved %d)", saved)
	}
	other := window.ModSuper
	if window.ModPrimary == window.ModSuper {
		other = window.ModCtrl
	}
	if press(other, window.KeyS) || saved != 1 {
		t.Errorf("Primary+S bound to %v too", other)
	}
	if !press(window.ModCtrl, window.KeyTab) || tabbed != 1 || press(window.ModSuper, window.KeyTab) {
		t.Errorf("Ctrl+Tab must bind Control only (tabbed %d)", tabbed)
	}
}

// Menus show (and read out) a label that parses in the platform's form,
// and other text as written.
func TestShortcutText(t *testing.T) {
	for in, want := range map[string]string{
		"Primary+S":       window.Shortcut{Mods: window.ModPrimary, Key: window.KeyS}.String(),
		"primary+shift+z": window.Shortcut{Mods: window.ModPrimary | window.ModShift, Key: window.KeyZ}.String(),
		"Ctrl+Tab":        window.Shortcut{Mods: window.ModCtrl, Key: window.KeyTab}.String(),
		"F2":              "F2",
		"Space bar":       "Space bar",
		"":                "",
	} {
		if got := shortcutText(in); got != want {
			t.Errorf("shortcutText(%q) = %q, want %q", in, got, want)
		}
	}
	if !macKeys {
		if got := shortcutText("Primary+Shift+Z"); got != "Ctrl+Shift+Z" {
			t.Errorf("got %q", got)
		}
	}
}
