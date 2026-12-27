package widget

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Drag and drop onto a TabBar's tabs (DragTarget). See Drag.

// tabDnd is a TabBar's drag and drop state.
type tabDnd struct {
	over     int    // the tab a drop would go onto, or -1
	spring   int    // the tab waiting to be selected, or -1
	springID uint64 // the drag it waits for
	unSpring func() // cancels its timer
	held     *Drag  // a drop that waits for its data (tabItem.held)
}

// DragOver shows which tab d would drop onto and returns what it would
// do (DragTarget). A drag that hovers over a tab for a moment selects
// it, so the items can be dropped into what it shows, whether or not
// the bar takes drops (OnDragOver).
func (t *TabBar) DragOver(d *Drag, pos gfx.Point) window.DragAction {
	i := t.dropTab(d, pos)
	t.dragSpring(d, i)
	act := window.DragNone
	if i >= 0 && t.OnDragOver != nil {
		act = t.OnDragOver(d, i)
	}
	over := -1
	if act != window.DragNone {
		over = i
	}
	if over != t.dnd.over {
		t.dnd.over = over
		t.Invalidate()
	}
	return act
}

// DragLeave hides the drop indicator (DragTarget).
func (t *TabBar) DragLeave(*Drag) {
	if t.dnd.over >= 0 {
		t.dnd.over = -1
		t.Invalidate()
	}
}

// DragDrop drops d onto the tab under pos through OnDrop (DragTarget).
func (t *TabBar) DragDrop(d *Drag, pos gfx.Point, action window.DragAction) {
	t.DragLeave(d)
	i := t.dropTab(d, pos)
	if i >= 0 && t.OnDragOver != nil && t.OnDrop != nil && t.OnDragOver(d, i) != window.DragNone {
		t.OnDrop(d, i, action)
	}
}

// dragSpring selects tab i after a drag has hovered over it for a
// moment.
func (t *TabBar) dragSpring(d *Drag, i int) {
	if i == t.dnd.spring && d.id == t.dnd.springID {
		return
	}
	if t.dnd.unSpring != nil {
		t.dnd.unSpring()
		t.dnd.unSpring = nil
	}
	t.dnd.spring, t.dnd.springID = i, d.id
	r := t.Root()
	if i < 0 || i == t.sel || r == nil {
		return
	}
	t.dnd.unSpring = r.After(springDelay, func() {
		t.dnd.unSpring = nil
		t.dnd.spring = -1
		if j, _ := t.tabAt(t.ToLocal(r.pointer)); r.Dragging() != nil && t.Root() == r && j == i {
			t.pick(i)
			r.refreshDrag()
		}
	})
}

// paintDrop rings the tab a drop would go onto.
func (t *TabBar) paintDrop(p *Painter) {
	i := t.dnd.over
	if r := t.root; i < 0 && r != nil && t.dnd.held != nil && r.late == t.dnd.held {
		i = t.heldTab() // not in another Root: the drop does not come there
	}
	if i >= 0 && i+1 < len(t.tabX) {
		r := t.tabRect(i)
		p.StrokeRound(r.Inset(1), p.Theme.Radius, 2, p.Theme.Accent)
	}
}
