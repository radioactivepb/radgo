package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// After the model shrinks, a Shift selection never selects rows past Count.
func TestListShrinkThenShiftSelect(t *testing.T) {
	l := NewList(10, func(i int) string { return "r" })
	l.Multi = true
	newTestRoot(t, 200, 200, l)
	l.Focus()
	l.pick(9, 0, false)
	l.SetCount(5)
	press(l.root, window.KeyUp, window.ModShift)
	for _, i := range l.Selected() {
		if i >= l.Count() {
			t.Fatalf("selected row %d out of range (count %d)", i, l.Count())
		}
	}
	if len(l.Selected()) == 0 {
		t.Fatal("nothing selected")
	}
}
