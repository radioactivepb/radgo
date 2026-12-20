package widget

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// rightPress presses and releases the right button at x, y.
func rightPress(r *Root, x, y float64) {
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: false, X: x, Y: y})
}

// A right press on a row of a List, a Table, a Tree or a ListOf selects
// the row and opens the widget's ContextMenu (#289); the List used to
// take every press, so the Root's right-click fallback never ran.
func TestRowRightClickContextMenu289(t *testing.T) {
	label := func(i int) string { return fmt.Sprint("row ", i) }
	type rowWidget struct {
		name string
		w    Widget       // the widget with the ContextMenu
		list func() *List // the List whose rows are clicked
	}
	l := NewList(10, label)
	tb := NewTable([]TableColumn{{Title: "A"}, {Title: "B"}}, 10, func(r, c int) string { return fmt.Sprint(r, c) })
	tr := NewTree([]int{0, 1, 2, 3, 4}, func(int) []int { return nil }, label)
	lo := NewListOf([]string{"a", "b", "c", "d"}, func(s string) string { return s })
	cases := []rowWidget{
		{"List", l, func() *List { return l }},
		{"Table", tb, tb.List},
		{"Tree", tr, func() *List { return &tr.List }},
		{"ListOf", lo, func() *List { return lo.List }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			opened := 0
			c.w.WidgetBase().ContextMenu = func() []*MenuItem {
				opened++
				return []*MenuItem{{Label: "Copy"}}
			}
			r, _ := newTestRoot(t, 300, 300, c.w)
			lst := c.list()
			lr := lst.WindowRect()
			h := lst.rowH()
			x, y := lr.X+20, lr.Y+h*2+h/2
			before := len(r.layers)
			rightPress(r, x, y)
			if opened != 1 || len(r.layers) != before+1 {
				t.Fatalf("right press: ContextMenu called %d times, layers %d -> %d", opened, before, len(r.layers))
			}
			if lst.SelectedIndex() != 2 {
				t.Errorf("right press selected %d, want 2", lst.SelectedIndex())
			}
			// The press focused the list (the Tree or ListOf that is it);
			// the menu gives the focus back.
			press(r, window.KeyEscape, 0)
			if f := r.Focus(); len(r.layers) != before || f != Widget(lst) && f != c.w {
				t.Errorf("after Escape: layers %d, focus %T, want the list", len(r.layers), r.Focus())
			}
		})
	}
}

// A right press below the last row opens the ContextMenu too, and keeps
// the selection.
func TestListRightClickEmptyArea289(t *testing.T) {
	l := NewList(2, func(i int) string { return fmt.Sprint(i) })
	opened := 0
	l.ContextMenu = func() []*MenuItem { opened++; return []*MenuItem{{Label: "Paste"}} }
	r, _ := newTestRoot(t, 300, 300, l)
	l.Select(1)
	lr := l.WindowRect()
	rightPress(r, lr.X+20, lr.Y+lr.H-5)
	if opened != 1 || l.SelectedIndex() != 1 {
		t.Errorf("opened %d, selected %d", opened, l.SelectedIndex())
	}
}

// Left presses are unchanged: they pick and are not passed on, so they
// never open the ContextMenu, and a double click still activates.
func TestListLeftClickUnchanged289(t *testing.T) {
	l := NewList(10, func(i int) string { return fmt.Sprint(i) })
	opened, activated := 0, -1
	l.ContextMenu = func() []*MenuItem { opened++; return []*MenuItem{{Label: "Copy"}} }
	l.OnActivate = func(i int) { activated = i }
	r, _ := newTestRoot(t, 300, 300, l)
	lr := l.WindowRect()
	h := l.rowH()
	x, y := lr.X+20, lr.Y+h*3+h/2
	if !l.Event(&PointerEvent{Kind: PointerDown, Pos: l.ToLocal(gfx.Point{X: x, Y: y}), Button: window.ButtonLeft, Clicks: 1}) {
		t.Error("List did not take a left press")
	}
	l.Event(&PointerEvent{Kind: PointerUp, Pos: l.ToLocal(gfx.Point{X: x, Y: y}), Button: window.ButtonLeft, Clicks: 1})
	click(r, x, y)
	click(r, x, y)
	if opened != 0 || l.SelectedIndex() != 3 || activated != 3 {
		t.Errorf("opened %d, selected %d, activated %d", opened, l.SelectedIndex(), activated)
	}
}
