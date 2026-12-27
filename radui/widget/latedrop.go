package widget

import (
	"slices"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// A drop let go before its data exists (window.DropEvent.Released) goes
// where it was let go also when it arrives much later: a List,
// GridView or TabBar keeps that place by its item while the rows or
// tabs change (#342).

// dropHolder is a drop target that keeps the place of such a drop, from
// holdDrop at the release, at pos, to freeDrop once the wait is over.
type dropHolder interface {
	holdDrop(d *Drag, pos gfx.Point)
	freeDrop(d *Drag)
}

// heldDrop is the place a waiting drop goes to in a List or GridView.
type heldDrop struct {
	d    *Drag // the waiting drop, or nil
	at   DropAt
	gone bool // refused: its item is gone, or may be
}

// follow takes the place from was rows to n; now gives the new row of
// an old one, -1 when its item is gone. The gap after the last row
// stays after the last one.
func (h *heldDrop) follow(was, n int, now func(int) int) {
	switch {
	case h.d == nil || h.gone:
	case !h.at.On && h.at.Index >= was:
		h.at.Index = n
	default:
		if i := now(h.at.Index); i >= 0 {
			h.at.Index = i
		} else {
			h.gone = true
		}
	}
}

// forget is follow when which rows went where is not known. An item is
// refused then. A gap names none: in rows that are flat (no tree, no
// sections, where a gap says what it is in) it stays where it is unless
// there are fewer rows, so files let go between rows are not lost
// because others were added meanwhile.
func (h *heldDrop) forget(was, n int, flat bool) {
	if flat && !h.at.On && n >= was && h.at.Index < was {
		return
	}
	h.follow(was, n, func(int) int { return -1 })
}

// hold keeps at, one of n rows, for d. OnDragOver may have just removed
// that row, which refuses the drop.
func (h *heldDrop) hold(d *Drag, at DropAt, act window.DragAction, n int) {
	gone := act == window.DragNone || at.Index > n || at.On && at.Index == n
	*h = heldDrop{d: d, at: at, gone: gone}
}

// shown is the place to draw in r, given what DragOver last showed (at,
// show): a drag over the widget meanwhile, else the waiting drop's place. A
// widget that moved to another Root meanwhile does not get the drop.
func (h *heldDrop) shown(r *Root, at DropAt, show bool) (DropAt, bool) {
	if show {
		return at, true
	}
	return h.at, h.d != nil && !h.gone && r != nil && r.late == h.d
}

func (l *List) holdDrop(d *Drag, pos gfx.Point) {
	if !l.dnd.show {
		return // not taken by the List's own DragOver
	}
	at, act, _ := l.dropAt(d, pos)
	l.dnd.held.hold(d, at, act, l.count)
	l.hideDrop()
}

// forgetDrop tells the waiting drop that the rows become n others.
func (l *List) forgetDrop(n int) {
	l.dnd.held.forget(l.count, n, !l.byNode && len(l.secRows) == 0)
}

func (l *List) freeDrop(d *Drag) {
	if l.dnd.held.d == d {
		l.dnd.held = heldDrop{}
		l.Invalidate()
	}
}

func (g *GridView) holdDrop(d *Drag, pos gfx.Point) {
	if !g.dnd.show {
		return
	}
	at, act := g.dropAt(d, pos)
	g.dnd.held.hold(d, at, act, g.count)
	g.hideDrop()
}

func (g *GridView) freeDrop(d *Drag) {
	if g.dnd.held.d == d {
		g.dnd.held = heldDrop{}
		g.Invalidate()
	}
}

// A TabBar marks the tab itself, which moves with its item.

func (t *TabBar) holdDrop(d *Drag, pos gfx.Point) {
	if t.dnd.over < 0 {
		return
	}
	t.dnd.held = d
	if i, _ := t.tabAt(pos); i >= 0 {
		t.tabs[i].held = true
	}
	t.DragLeave(d)
}

func (t *TabBar) freeDrop(d *Drag) {
	if t.dnd.held == d {
		t.dnd.held = nil
		for i := range t.tabs {
			t.tabs[i].held = false
		}
		t.Invalidate()
	}
}

// heldTab returns the tab the waiting drop was let go on, or -1.
func (t *TabBar) heldTab() int {
	return slices.IndexFunc(t.tabs, func(it tabItem) bool { return it.held })
}

// dropTab returns the tab d at pos drops onto, or -1.
func (t *TabBar) dropTab(d *Drag, pos gfx.Point) int {
	if d != nil && d == t.dnd.held {
		return t.heldTab()
	}
	i, _ := t.tabAt(pos)
	return i
}
