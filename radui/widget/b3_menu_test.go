package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// An item with an empty, non-nil Submenu is an item without one: hovering
// across such items must not panic or open an empty child menu.
func TestEmptySubmenuHover(t *testing.T) {
	r, _ := newTestRoot(t, 400, 400, NewLabel("x"))
	items := []*MenuItem{
		{Label: "Recent", Submenu: []*MenuItem{}},
		{Label: "Other", Submenu: []*MenuItem{{Label: "a"}}},
		{Label: "Again", Submenu: []*MenuItem{}},
	}
	r.PopupMenu(items, gfx.Point{X: 10, Y: 10}, nil)
	r.Layout()
	m := r.layers[len(r.layers)-1].Widget.(*menu)
	wr := m.WindowRect()
	for _, i := range []int{0, 1, 2, 1, 0} {
		move(r, wr.X+20, wr.Y+(m.rowY[i]+m.rowY[i+1])/2)
		r.Layout()
		if got, want := m.child != nil, len(items[i].Submenu) > 0; got != want {
			t.Fatalf("hover row %d: child open = %v, want %v", i, got, want)
		}
	}
}
