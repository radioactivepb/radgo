package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// With the pointer resting on the title that opened a menu, Left and Right
// go to the next menu and stay there: only a pointer that moves slides
// between open menus.
func TestMenuBarKeysWithRestingPointer(t *testing.T) {
	item := func(s string) *MenuItem { return &MenuItem{Label: s, Action: func() {}} }
	bar := NewMenuBar().AddMenu("File", item("Open")).AddMenu("Edit", item("Copy")).AddMenu("View", item("Zoom"))
	r, _ := newTestRoot(t, 400, 300, Column(bar, NewTextField("")))
	rest := gfx.Point{X: bar.x[0] + 5, Y: 10}
	again := func() { // what a new popup makes a window system report
		r.Layout()
		r.Handle(window.PointerEvent{Kind: window.PointerLeave, X: rest.X, Y: rest.Y})
		r.Handle(window.PointerEvent{Kind: window.PointerEnter, X: rest.X, Y: rest.Y})
		r.Handle(window.PointerEvent{Kind: window.PointerMove, X: rest.X, Y: rest.Y})
		r.Layout()
	}
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: rest.X, Y: rest.Y})
	click(r, rest.X, rest.Y)
	again()
	for i, k := range []window.Key{window.KeyRight, window.KeyRight, window.KeyLeft} {
		press(r, k, 0)
		again()
		if want := []int{1, 2, 1}[i]; bar.open != want {
			t.Fatalf("key %d: menu %d is open, want %d", i, bar.open, want)
		}
	}
	// Moving on the same title takes the menu back to it.
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: rest.X + 2, Y: rest.Y})
	if bar.open != 0 {
		t.Errorf("after a move on File: menu %d is open, want 0", bar.open)
	}
}
