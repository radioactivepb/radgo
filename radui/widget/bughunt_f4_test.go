package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

type f4node struct {
	name string
	kids []*f4node
}

// TestTreeRefreshEndsDrag (#209): Tree.flatten sets List.count
// before Refresh calls List.SetCount, so SetCount sees no change and
// skips the #200 reset of the pressed row and the drag.
func TestTreeRefreshEndsDrag(t *testing.T) {
	var roots []*f4node
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		roots = append(roots, &f4node{name: n})
	}
	tr := NewTree(roots, func(n *f4node) []*f4node { return n.kids }, func(n *f4node) string { return n.name })
	tr.Reorderable = true
	var gotRows []int
	gotTo, called := -1, false
	tr.OnMove = func(rows []int, to int) { gotRows, gotTo, called = append([]int(nil), rows...), to, true }
	r, _ := newTestRoot(t, 200, 400, tr)
	r.Layout()
	h := tr.rowH()
	y := 8*h + h/2 // row 8
	move(r, 50, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 50, Y: y})
	move(r, 50, y-20) // the drag starts
	if !tr.dragging {
		t.Fatal("no drag")
	}
	tr.SetRoots(roots[:3]) // the hierarchy changed under the drag
	r.Layout()
	if tr.dragging {
		t.Errorf("drag survived SetRoots (List.SetCount would end it, #200)")
	}
	move(r, 50, h+2)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 50, Y: h + 2})
	if called {
		for _, row := range gotRows {
			if row < 0 || row >= tr.Count() {
				t.Errorf("OnMove(%v, %d) with Count() = %d: row %d does not exist", gotRows, gotTo, tr.Count(), row)
			}
		}
	}
}

// TestFocusMoveFromFocusOut (#210): a SpinBox commits its typed text
// when it loses the focus and calls OnChange from inside the focus
// move. An OnChange that moves the focus itself (to a summary field,
// say) leaves two widgets marked focused: setFocusReveal goes on to
// focus the click's target without unfocusing the one OnChange chose.
func TestFocusMoveFromFocusOut(t *testing.T) {
	a := NewTextField("a")
	b := NewTextField("b")
	spin := NewSpinBox(0, 100, 1, 1, nil)
	spin.OnChange = func(float64) { a.Focus() }
	r, _ := newTestRoot(t, 400, 300, Column(spin, a, b))
	r.Layout()
	spin.field.Focus()
	spin.field.SetText("42")
	br := b.WindowRect()
	click(r, br.X+5, br.Y+5)
	var focused []string
	Walk(r.Content(), func(w Widget) bool {
		if w.WidgetBase().Focused() {
			switch w {
			case a:
				focused = append(focused, "a")
			case b:
				focused = append(focused, "b")
			default:
				focused = append(focused, "other")
			}
		}
		return true
	})
	if len(focused) != 1 {
		t.Errorf("after the click %d widgets report Focused() (%v); Root.Focus() is b: %v", len(focused), focused, r.Focus() == Widget(b))
	}
	// The move made from the focus-out handler wins (#210).
	if r.Focus() != Widget(a) || !a.Focused() {
		t.Errorf("Root.Focus() is a: %v, a.Focused() %v; want the handler's move to a to win", r.Focus() == Widget(a), a.Focused())
	}
}
