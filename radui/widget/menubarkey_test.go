package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// F10 opens the first menu of the bar from anywhere in the window, and the
// keys go on from there; F10 and Escape close it and give the focus back.
func TestMenuBarF10(t *testing.T) {
	ran := ""
	item := func(s string) *MenuItem { return &MenuItem{Label: s, Action: func() { ran = s }} }
	bar := NewMenuBar().AddMenu("File", item("Open")).
		AddMenu("Edit", item("Copy"), &MenuItem{Label: "More", Submenu: []*MenuItem{item("Deep")}})
	bar.InWindow = true
	field := NewTextField("")
	r, _ := newTestRoot(t, 400, 300, Column(bar, field))
	field.Focus()
	for _, k := range []window.Key{window.KeyF10, window.KeyEscape} {
		press(r, window.KeyF10, 0)
		if bar.open != 0 {
			t.Fatalf("F10: menu %d is open, want 0", bar.open)
		}
		press(r, k, 0)
		if bar.open != -1 || r.Focus() != Widget(field) {
			t.Fatalf("%v: menu %d is open, focus on %T", k, bar.open, r.Focus())
		}
	}
	press(r, window.KeyF10, 0)
	press(r, window.KeyRight, 0)
	press(r, window.KeyDown, 0)
	press(r, window.KeyRight, 0) // into the submenu
	press(r, window.KeyF10, 0)
	if bar.open != -1 || len(r.Layers()) != 0 {
		t.Errorf("F10 in a submenu: menu %d and %d layers are left", bar.open, len(r.Layers()))
	}
	press(r, window.KeyF10, 0)
	press(r, window.KeyRight, 0)
	press(r, window.KeyEnter, 0)
	if ran != "Copy" {
		t.Errorf("ran %q, want Copy", ran)
	}
}

// F10 stays with whoever uses it, and does nothing behind a dialog, on a
// bar that takes no input, or on one in the system menu bar.
func TestMenuBarF10Elsewhere(t *testing.T) {
	bar := NewMenuBar().AddMenu("File", &MenuItem{Label: "Open"})
	bar.InWindow = true
	r, _ := newTestRoot(t, 400, 300, Column(bar, NewTextField("")))
	closed := func(why string) {
		t.Helper()
		if press(r, window.KeyF10, 0); bar.open >= 0 {
			t.Fatalf("%s: F10 opened the menu", why)
		}
	}
	r.OnKey = func(e *KeyEvent) bool { return e.Key == window.KeyF10 }
	closed("OnKey")
	r.OnKey = nil
	bar.SetDisabled(true)
	closed("disabled")
	bar.SetDisabled(false)
	bar.SetHidden(true)
	closed("hidden")
	bar.SetHidden(false)
	bar.native = true
	closed("native")
	bar.native = false
	r.Layout()
	d := NewDialog("Title", NewLabel("text"))
	d.AddButton("OK", ButtonPrimary, nil)
	r.ShowDialog(d)
	closed("dialog")
}
