//go:build darwin

package tray

import "testing"

// A click that was still queued when SetMenu replaced the menu runs the
// item the user chose (#390). The maps are filled as SetMenu fills them,
// without AppKit, which needs the main thread.
func TestReplacedMenuClick(t *testing.T) {
	var ran []string
	item := func(name string) *MenuItem {
		return &MenuItem{Label: name, OnClick: func() { ran = append(ran, name) }}
	}
	tr := &Tray{}
	show := func(tag int, it *MenuItem) {
		tr.newMaps()
		tr.items[tag], tr.parents[tag] = it, []*MenuItem{it}
	}
	show(1, item("old"))
	show(2, item("new"))
	tr.click(1)
	tr.click(2)
	tr.click(3)
	if len(ran) != 2 || ran[0] != "old" || ran[1] != "new" {
		t.Errorf("ran %q, want old and new", ran)
	}
}
