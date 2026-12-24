package widget

import (
	"runtime"
	"slices"
	"strconv"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// noMacKeypad skips on macOS, whose keypad has no Num Lock and only types.
func noMacKeypad(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS's keypad has no Num Lock")
	}
}

// With Num Lock off the keypad moves and deletes in text, and with it on
// only types (#334).
func TestKeypadInTextField(t *testing.T) {
	noMacKeypad(t)
	f := NewTextField("")
	f.SetText("hello world")
	r, _ := newTestRoot(t, 300, 100, Column(f))
	r.SetFocus(f)
	const num, shift = window.ModNumLock, window.ModShift
	sel := func(what string, a, b int) {
		t.Helper()
		if x, y := f.ed.anchor, f.ed.caret; x != a || y != b {
			t.Errorf("%s: selection %d-%d, want %d-%d", what, x, y, a, b)
		}
	}
	f.Select(5, 5)
	press(r, window.KeyKP7, 0)
	sel("KP7", 0, 0)
	press(r, window.KeyKP6, 0)
	sel("KP6", 1, 1)
	press(r, window.KeyKP4, 0)
	sel("KP4", 0, 0)
	press(r, window.KeyKP1, 0)
	sel("KP1", 11, 11)
	press(r, window.KeyKP4, window.ModCtrl)
	sel("Ctrl+KP4", 6, 6)
	press(r, window.KeyKPDecimal, 0)
	if f.Text() != "hello orld" {
		t.Errorf("KPDecimal: %q", f.Text())
	}
	// Shift with Num Lock off extends the selection; with Num Lock on it
	// only chooses the key.
	f.Select(3, 3)
	press(r, window.KeyKP7, shift)
	sel("Shift+KP7", 3, 0)
	f.Select(3, 3)
	press(r, window.KeyKP7, num|shift)
	sel("Num Lock, Shift+KP7", 0, 0)
	// Num Lock on: the key types.
	f.Select(3, 3)
	press(r, window.KeyKP7, num)
	typeText(r, "7")
	if f.Text() != "hel7lo orld" {
		t.Errorf("Num Lock KP7: %q", f.Text())
	}
	sel("Num Lock KP7", 4, 4)
}

// A layout may type a character with Num Lock off or with Shift: such a
// press does not also navigate.
func TestKeypadThatTypes(t *testing.T) {
	noMacKeypad(t)
	f := NewTextField("")
	f.SetText("abc")
	r, _ := newTestRoot(t, 300, 100, Column(f))
	var keys []window.Key
	r.OnKey = func(e *KeyEvent) bool { keys = append(keys, e.Key); return false }
	r.SetFocus(f)
	f.Select(3, 3)
	for _, mods := range []window.Mods{0, window.ModNumLock | window.ModShift} {
		e := window.KeyEvent{Key: window.KeyKP7, Pressed: true, Mods: mods,
			Layout: window.KeyLayout{Position: window.KeyKP7, Typed: '7'}}
		r.Handle(e)
		typeText(r, "7")
		e.Pressed, e.Layout.Typed = false, 0
		r.Handle(e)
	}
	if f.Text() != "abc77" || f.ed.caret != 5 {
		t.Errorf("text %q, caret %d", f.Text(), f.ed.caret)
	}
	if want := []window.Key{window.KeyKP7, window.KeyKP7}; !slices.Equal(keys, want) {
		t.Errorf("OnKey saw %v, want %v", keys, want)
	}
}

// Shortcuts on the keypad's own keys win over navigation; a press that no
// shortcut uses reaches those of the navigation key.
func TestKeypadShortcutWins(t *testing.T) {
	noMacKeypad(t)
	f := NewTextField("")
	f.SetText("hello")
	r, _ := newTestRoot(t, 300, 100, Column(f))
	var ran []string
	act := func(id, key string) *Action {
		a := NewAction(id, id, func() { ran = append(ran, id) })
		a.SetShortcuts(key)
		return a
	}
	r.AddActions(act("kp7", "KP7"), act("ctrl-home", "Ctrl+Alt+Home"), act("ctrl-kp1", "Ctrl+KP1"))
	r.SetFocus(f)
	f.Select(3, 3)
	press(r, window.KeyKP7, 0)
	if f.ed.caret != 3 {
		t.Errorf("KP7 bound: the caret moved to %d", f.ed.caret)
	}
	press(r, window.KeyKP1, window.ModCtrl)
	press(r, window.KeyKP7, window.ModCtrl|window.ModAlt)
	if want := []string{"kp7", "ctrl-kp1", "ctrl-home"}; !slices.Equal(ran, want) {
		t.Errorf("ran %v, want %v", ran, want)
	}
}

// keyLog records the keys it gets and uses none but those in use.
type keyLog struct {
	Base
	got []string
	use window.Key
}

func (k *keyLog) Measure(c Constraints) Size { return c.Clamp(Size{50, 20}) }
func (k *keyLog) Paint(*Painter)             {}
func (k *keyLog) Event(e Event) bool {
	ke, ok := e.(*KeyEvent)
	if !ok {
		return false
	}
	s := ke.Key.String()
	if ke.Mods.Has(window.ModShift) {
		s = "Shift+" + s
	}
	if !ke.Pressed {
		s += " up"
	}
	k.got = append(k.got, s)
	return ke.Key == k.use
}

// A widget that saw the navigation key pressed sees it released, whatever
// became of Num Lock or Shift in between.
func TestKeypadRelease(t *testing.T) {
	noMacKeypad(t)
	w := &keyLog{}
	w.SetFocusable(true)
	r, _ := newTestRoot(t, 300, 100, Column(w))
	r.SetFocus(w)
	const num, shift = window.ModNumLock, window.ModShift
	send := func(k window.Key, mods window.Mods, pressed, repeat bool) {
		r.Handle(window.KeyEvent{Key: k, Mods: mods, Pressed: pressed, Repeat: repeat})
	}
	check := func(what string, want ...string) {
		t.Helper()
		if !slices.Equal(w.got, want) {
			t.Errorf("%s: %q, want %q", what, w.got, want)
		}
		w.got = nil
	}
	kp, home := window.KeyKP7.String(), window.KeyHome.String()
	send(window.KeyKP7, 0, true, false)
	send(window.KeyKP7, 0, true, true)
	send(window.KeyKP7, num, false, false) // Num Lock went on meanwhile
	check("Num Lock off", kp, home, kp, home, kp+" up", home+" up")

	send(window.KeyKP7, num|shift, true, false)
	send(window.KeyKP7, num|shift, false, false)
	check("Num Lock and Shift", "Shift+"+kp, home, "Shift+"+kp+" up", home+" up")

	send(window.KeyKP7, num, true, false)
	send(window.KeyKP7, 0, false, false) // Num Lock went off meanwhile
	check("Num Lock on", kp, kp+" up")

	// A widget that uses the keypad key gets no other.
	w.use = window.KeyKP7
	send(window.KeyKP7, 0, true, false)
	send(window.KeyKP7, 0, false, false)
	check("used", kp, kp+" up")
}

// Lists, trees and the like move with the keypad, and so does a menu,
// which uses every key it gets.
func TestKeypadInListAndMenu(t *testing.T) {
	noMacKeypad(t)
	l := NewList(100, strconv.Itoa)
	r, _ := newTestRoot(t, 300, 200, l)
	r.SetFocus(l)
	l.Select(5)
	for _, c := range []struct {
		key  window.Key
		want int
	}{{window.KeyKP2, 6}, {window.KeyKP8, 5}, {window.KeyKP1, 99}, {window.KeyKP7, 0}} {
		press(r, c.key, 0)
		if got := l.SelectedIndex(); got != c.want {
			t.Errorf("%v: row %d, want %d", c.key, got, c.want)
		}
	}
	press(r, window.KeyKP2, window.ModNumLock)
	if l.SelectedIndex() != 0 {
		t.Error("KP2 with Num Lock on moved the list")
	}

	var ran string
	item := func(s string) *MenuItem { return &MenuItem{Label: s, Action: func() { ran = s }} }
	r.PopupMenu([]*MenuItem{item("a"), item("b"), item("c")}, gfx.Point{X: 10, Y: 10}, nil)
	press(r, window.KeyKP2, 0)
	press(r, window.KeyKP2, 0)
	press(r, window.KeyKPEnter, 0)
	if ran != "b" {
		t.Errorf("menu ran %q, want b", ran)
	}
}

// A list's rename field gets the keypad's navigation, although the list
// uses up the keys the field leaves, and a key that types does not leave
// the field.
func TestKeypadInRenameField(t *testing.T) {
	noMacKeypad(t)
	l := NewList(3, func(int) string { return "hello" })
	l.OnRename = func(int, string) {}
	r, _ := newTestRoot(t, 300, 200, l)
	r.SetFocus(l)
	l.Select(1)
	if !l.BeginEdit(1) {
		t.Fatal("no rename field")
	}
	f := l.rename.field
	f.Select(3, 3)
	press(r, window.KeyKP7, 0)
	if f.ed.caret != 0 {
		t.Errorf("KP7: caret %d", f.ed.caret)
	}
	press(r, window.KeyKP6, 0)
	press(r, window.KeyKPDecimal, 0)
	if f.Text() != "hllo" {
		t.Errorf("KPDecimal: %q", f.Text())
	}
	// Ctrl+keypad goes on past the list and comes back once.
	f.Select(4, 4)
	press(r, window.KeyKP7, window.ModCtrl)
	if f.ed.caret != 0 || l.EditingRow() != 1 || l.SelectedIndex() != 1 {
		t.Errorf("Ctrl+KP7: caret %d, editing %d, row %d", f.ed.caret, l.EditingRow(), l.SelectedIndex())
	}
}

// A ZoomView's 1 and 0 are End and Insert without Num Lock.
func TestKeypadInZoomView(t *testing.T) {
	noMacKeypad(t)
	v := NewZoomView()
	v.SetCanvas(Size{1000, 1000}, func(*Painter, gfx.Rect) {})
	r, _ := newTestRoot(t, 200, 200, v)
	r.SetFocus(v)
	v.SetZoom(2)
	press(r, window.KeyKP1, 0)
	if v.Zoom() != 2 || v.Center().X < 900 || v.Center().Y < 900 {
		t.Errorf("KP1: zoom %v at %v, want 2 at the end corner", v.Zoom(), v.Center())
	}
	press(r, window.KeyKP0, 0)
	if v.Zoom() != 2 {
		t.Errorf("KP0: zoom %v, want 2", v.Zoom())
	}
	press(r, window.KeyKP1, window.ModNumLock)
	if v.Zoom() != 1 {
		t.Errorf("Num Lock KP1: zoom %v, want 1", v.Zoom())
	}
}

// A MenuButton opens with Down whether Num Lock is on or not.
func TestMenuButtonDownWithLocks(t *testing.T) {
	for _, mods := range []window.Mods{window.ModNumLock, window.ModCapsLock, window.ModNumLock | window.ModAlt} {
		m := NewMenuButton("Menu", &MenuItem{Label: "a"})
		r, _ := newTestRoot(t, 300, 200, Column(m))
		r.SetFocus(m)
		press(r, window.KeyDown, mods)
		if len(r.Layers()) != 1 {
			t.Errorf("Down with %v opened no menu", mods)
		}
	}
}

// No widget uses up a keypad key under its own name, so the navigation
// key always gets its turn: OnKey sees every such press.
func TestKeypadNotUsedUp(t *testing.T) {
	area := NewTextArea()
	area.SetText("one\ntwo")
	code := NewCodeEditor()
	code.SetText("one\ntwo")
	rich := NewRichEditor(nil)
	spin := NewSpinBox(0, 100, 50, 1, nil)
	search := NewSearchField("", nil)
	combo := NewComboBox([]string{"a", "b"}, nil)
	table := NewTable([]TableColumn{{Title: "A"}}, 3, func(int, int) string { return "x" })
	tree := NewTree([]string{"a", "b"}, func(string) []string { return nil }, func(s string) string { return s })
	grid := NewGridView(9, func(int) string { return "x" })
	sv := NewScrollView(NewLabel("x"))
	sv.SetFocusable(true)
	for _, w := range []Widget{
		NewTextField(""), area, code, rich, spin, search, combo, table, tree, grid,
		NewList(3, strconv.Itoa), NewSlider(0, 1, 0, nil), sv, NewCheckbox("x", nil), NewButton("x", nil),
		NewTabs().AddTab("a", NewLabel("a")),
	} {
		r, _ := newTestRoot(t, 300, 200, Column(w))
		seen := 0
		r.OnKey = func(e *KeyEvent) bool {
			if e.Key >= window.KeyKP0 && e.Key <= window.KeyKPDecimal {
				seen++
				return true // no navigation: only who used the key counts
			}
			return false
		}
		r.moveFocus(false)
		if r.Focus() == nil {
			t.Errorf("%T: nothing to focus", w)
		}
		keys := []window.Key{window.KeyKP0, window.KeyKP1, window.KeyKP2, window.KeyKP3, window.KeyKP4,
			window.KeyKP6, window.KeyKP7, window.KeyKP8, window.KeyKP9, window.KeyKPDecimal}
		for _, k := range keys {
			press(r, k, 0)
		}
		if seen != len(keys) {
			t.Errorf("%T: OnKey saw %d of %d keypad keys", w, seen, len(keys))
		}
	}
}
