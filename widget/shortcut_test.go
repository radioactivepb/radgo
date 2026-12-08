package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/window"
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
