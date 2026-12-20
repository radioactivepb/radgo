package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// fieldBtnNode finds the node named name with role role in r's tree.
func fieldBtnNode(r *Root, role a11y.Role, name string) *a11y.Node {
	return findNode(r.AccessTree("t"), role, name)
}

// fieldBtnMenu returns the open popup menu, or nil.
func fieldBtnMenu(r *Root) *menu {
	for i := len(r.layers) - 1; i >= 0; i-- {
		if m, ok := r.layers[i].Widget.(*menu); ok {
			return m
		}
	}
	return nil
}

// The clear and reveal buttons are child buttons a screen reader can
// press; the reveal toggle reports the state, the text stays bullets.
func TestFieldButtonsAccess(t *testing.T) {
	f := NewPasswordField("Password")
	f.SetRevealButton(true)
	f.SetClearButton(true)
	f.SetText("secret")
	r, _ := newTestRoot(t, 400, 300, Column(f).WithAlign(AlignStart))
	r.Frame()

	rv := fieldBtnNode(r, a11y.RoleToggleButton, "Show password")
	if rv == nil {
		t.Fatal("no Show password toggle in the tree")
	}
	if rv.States&a11y.Checked != 0 || rv.Bounds.Empty() {
		t.Fatalf("toggle states %v bounds %+v", rv.States, rv.Bounds)
	}
	r.HandleAccess(a11y.Request{Node: rv.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if !f.Revealed() {
		t.Fatal("Click on the toggle did not reveal")
	}
	tr := r.AccessTree("t")
	if n := findNode(tr, a11y.RoleToggleButton, "Show password"); n == nil || n.States&(a11y.Checked|a11y.Pressed) != a11y.Checked|a11y.Pressed {
		t.Fatalf("revealed toggle not checked: %+v", n)
	}
	for _, n := range tr.Nodes {
		if n.Text != nil && strings.Contains(n.Text.Value, "secret") || strings.Contains(n.Name+n.Description, "secret") {
			t.Fatalf("revealed password reached the tree: %+v", n)
		}
	}
	r.HandleAccess(a11y.Request{Node: rv.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if f.Revealed() {
		t.Fatal("second Click did not hide")
	}

	cl := fieldBtnNode(r, a11y.RoleButton, "Clear")
	if cl == nil {
		t.Fatal("no Clear button in the tree")
	}
	// Only Click is taken.
	if r.HandleAccess(a11y.Request{Node: cl.ID, Kind: a11y.SetText, Str: "x"}); f.Text() != "secret" {
		t.Fatalf("SetText on the clear button changed the text to %q", f.Text())
	}
	r.HandleAccess(a11y.Request{Node: cl.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if f.Text() != "" {
		t.Fatalf("Clear left %q", f.Text())
	}
	if fieldBtnNode(r, a11y.RoleButton, "Clear") != nil {
		t.Error("Clear button still in the tree of an empty field")
	}
	// A stale node for a hidden button does nothing.
	f.SetText("abc")
	f.SetReadOnly(true)
	r.HandleAccess(a11y.Request{Node: cl.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if f.Text() != "abc" {
		t.Fatalf("Clear on a read-only field: %q", f.Text())
	}

	// Translated labels.
	r.SetStrings(Strings{Clear: "Leeren", ShowPassword: "Passwort anzeigen"})
	f.SetReadOnly(false)
	if fieldBtnNode(r, a11y.RoleButton, "Leeren") == nil || fieldBtnNode(r, a11y.RoleToggleButton, "Passwort anzeigen") == nil {
		t.Fatal("button names not translated")
	}

	// A plain field shows neither.
	p := NewTextField("x")
	p.SetText("y")
	r2, _ := newTestRoot(t, 400, 300, Column(p))
	r2.Frame()
	if fieldBtnNode(r2, a11y.RoleButton, "Clear") != nil || fieldBtnNode(r2, a11y.RoleToggleButton, "") != nil {
		t.Fatal("buttons on a field without them")
	}
}

// The context menu of a password field with a reveal button has a
// checked Show password item, and the keyboard opens it.
func TestFieldButtonsMenu(t *testing.T) {
	f := NewPasswordField("")
	f.SetText("secret")
	other := NewTextField("")
	r, _ := newTestRoot(t, 400, 300, Column(f, other).WithAlign(AlignStart))
	r.Frame()
	for _, it := range f.EditMenu() {
		if it.Label == "Show password" {
			t.Fatal("Show password item without SetRevealButton")
		}
	}
	f.SetRevealButton(true)
	items := f.EditMenu()
	last := items[len(items)-1]
	if last.Label != "Show password" || last.Checked == nil || *last.Checked {
		t.Fatalf("last item %q checked %v", last.Label, last.Checked)
	}
	last.Action()
	if !f.Revealed() {
		t.Fatal("menu item did not reveal")
	}
	if it := f.EditMenu(); !*it[len(it)-1].Checked {
		t.Fatal("item not checked while revealed")
	}
	f.EditMenu()[len(items)-1].Action()
	if f.Revealed() {
		t.Fatal("menu item did not hide")
	}
	for _, it := range other.EditMenu() {
		if it.Label == "Show password" {
			t.Fatal("Show password on a plain field")
		}
	}

	// Shift+F10 and the Menu key open the focused field's menu.
	f.Focus()
	for _, k := range []struct {
		key  window.Key
		mods window.Mods
	}{{window.KeyF10, window.ModShift}, {window.KeyMenu, 0}} {
		press(r, k.key, k.mods)
		m := fieldBtnMenu(r)
		if m == nil {
			t.Fatalf("%v: no menu", k.key)
		}
		if got := m.items[len(m.items)-1].Label; got != "Show password" {
			t.Fatalf("%v: menu ends with %q", k.key, got)
		}
		press(r, window.KeyEscape, 0)
		if fieldBtnMenu(r) != nil {
			t.Fatal("Escape left the menu open")
		}
		if r.Focus() != Widget(f) {
			t.Fatal("focus not back on the field")
		}
	}
	// Choosing the item by keyboard reveals.
	press(r, window.KeyF10, window.ModShift)
	press(r, window.KeyEnd, 0)
	press(r, window.KeyEnter, 0)
	if !f.Revealed() {
		t.Fatal("End, Enter in the keyboard-opened menu did not reveal")
	}
	// Plain F10 is not a context menu key.
	press(r, window.KeyF10, 0)
	if fieldBtnMenu(r) != nil {
		t.Fatal("plain F10 opened the context menu")
	}

	// A TextArea and a CodeEditor let the key through too.
	for _, w := range []Widget{NewTextArea(), NewCodeEditor()} {
		r3, _ := newTestRoot(t, 400, 300, Column(w))
		r3.Frame()
		r3.SetFocus(w)
		press(r3, window.KeyMenu, 0)
		if fieldBtnMenu(r3) == nil {
			t.Fatalf("%T: Menu key opened nothing", w)
		}
	}
}
