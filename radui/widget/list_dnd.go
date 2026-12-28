package widget

import (
	"math"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Drag and drop of List rows (and so of Table and Tree rows): the list
// as a drag source (OnDragStart) and as a DragTarget (OnDragOver,
// OnDrop). See Drag.

// dragSlop is how far, in logical pixels, a mouse or pen moves with the
// button held before a press becomes a drag (Root.slop).
const dragSlop = 5.0

// springDelay is how long a drag hovers over a closed tree node before
// it opens, or over a tab before it is selected.
const springDelay = 700 * time.Millisecond

// listDnd is a List's drag and drop state.
type listDnd struct {
	pressX   float64 // where the press was, x
	deferred bool    // the press picks on release
	outRows  []int   // the rows of the drag this list started, while it runs
	outDrag  *Drag   // the drag of outRows
	show     bool    // a drop indicator is shown
	at       DropAt  // where
	held     heldDrop
	indent   float64 // the gap line's indent (a Tree's depth)
	spring   int     // the row a closed node waits to open on, or -1
	springID uint64  // the drag it waits for
	unSpring func()  // cancels its timer
	stopAuto func()  // stops scrolling at an edge
}

// usesDrag reports whether a press on a row may start a drag.
func (l *List) usesDrag() bool { return l.Reorderable || l.OnDragStart != nil }

// beginDragOut starts a drag of the pressed rows once the pointer has
// moved far enough; it reports whether the press is now a drag (the
// List's or the Root's) or still waiting.
func (l *List) beginDragOut(pos gfx.Point) bool {
	if math.Hypot(pos.X-l.dnd.pressX, pos.Y+l.s.off.Y-l.pressY) < l.Root().slop() {
		return true
	}
	if !l.selected[l.pressRow] {
		l.pick(l.pressRow, 0, false)
		if l.pressRow < 0 {
			return true // OnSelect changed the rows: no drag (#324)
		}
	}
	rows := l.moved(l.pressRow)
	// What the drag takes is read before OnDragStart, which may change
	// the rows too; outRows follows them (#324).
	var items any = rows
	if l.dragItemsHook != nil {
		items = l.dragItemsHook(rows)
	}
	label, count := l.dragLabel(rows[0]), len(rows)
	oldRows, oldDrag := l.dnd.outRows, l.dnd.outDrag
	l.dnd.outRows = rows
	d := l.OnDragStart(rows)
	now := l.dnd.outRows
	if len(now) != len(rows) || len(now) > 0 && &now[0] != &rows[0] {
		// The rows changed: an earlier drag's no longer name its
		// items, so it no longer reorders.
		oldRows = nil
	}
	rows, l.dnd.outRows = now, oldRows
	r := l.Root()
	if d == nil || r == nil {
		return l.pressRow < 0 // nothing left to reorder
	}
	if d.Source == nil {
		d.Source = l.self
	}
	if d.Items == nil {
		d.Items = items
	}
	if d.Count == 0 {
		d.Count = count
	}
	if d.Label == "" {
		d.Label = label
	}
	l.dnd.outRows, l.dnd.outDrag = rows, d
	end := d.endHook
	d.endHook = func() {
		// Not the rows of the drag that BeginDrag ends this one for.
		if l.dnd.outDrag == d {
			l.dnd.outRows, l.dnd.outDrag = nil, nil
		}
		if end != nil {
			end()
		}
	}
	if !r.BeginDrag(d) {
		l.dnd.outRows, l.dnd.outDrag = oldRows, oldDrag
		return l.pressRow < 0
	}
	return true
}

// dragLabel names row i on a drag image.
func (l *List) dragLabel(i int) string {
	if s := l.editLabel(i); s != "" {
		return s
	}
	if t := l.table; t != nil && t.Cell != nil {
		for _, c := range t.ord() {
			if t.shown(c) {
				return t.Cell(i, c)
			}
		}
	}
	return ""
}

// dropAt returns where d dropped at pos would go and what it would do;
// reorder says the drop moves rows of this Reorderable list within it.
func (l *List) dropAt(d *Drag, pos gfx.Point) (at DropAt, act window.DragAction, reorder bool) {
	own := l.Reorderable && d.Source != nil && d.Source == l.self && l.dnd.outRows != nil
	if l.OnDragOver == nil && !own {
		return DropAt{}, window.DragNone, false
	}
	ask := func(a DropAt) (window.DragAction, bool) {
		if a.On && own && l.selected[a.Index] {
			return window.DragNone, false // onto a row it drags
		}
		// A Tree's folder dragged onto or between what is in it can be
		// copied there, as OnDragOver sees fit, but not moved.
		into := own && l.intoItself(a.Index, movingRows(l.dnd.outRows))
		if l.OnDragOver != nil {
			if act := l.OnDragOver(d, a); act != window.DragNone {
				if into && act != window.DragCopy {
					return window.DragNone, false
				}
				return act, false
			}
		}
		if own && !a.On && !into {
			return window.DragMove, true
		}
		return window.DragNone, false
	}
	if h := l.dnd.held; d != nil && h.d == d {
		// Let go earlier: where it was let go, not what is at pos now.
		if !h.gone {
			if act, reorder := ask(h.at); act != window.DragNone {
				return h.at, act, reorder
			}
		}
		return DropAt{}, window.DragNone, false
	}
	y := pos.Y + l.s.off.Y
	i := l.rowAt(pos)
	if i < 0 {
		gap := l.gapAt(y)
		a := DropAt{Index: gap}
		act, reorder := ask(a)
		return a, act, reorder
	}
	top, h := l.rowSpan(i)
	f := (y - top) / max(h, 1)
	gap := DropAt{Index: i}
	if f >= 0.5 {
		gap.Index = i + 1
	}
	if sh, r := l.stickyRow(); sh == i && pos.Y >= r.Y && pos.Y < r.Y+r.H {
		// The pinned header: measure against where it is drawn, not its
		// own place scrolled away above. The gaps around that place are
		// far from the view, so its only gap is the one at its bottom
		// edge, before the first row shown under it (#328).
		f = (pos.Y - r.Y) / max(r.H, 1)
		gap.Index = l.gapAt(r.Y + r.H + l.s.off.Y)
	}
	try := []DropAt{{Index: i, On: true}, gap}
	if f < 0.25 || f > 0.75 {
		try[0], try[1] = gap, try[0]
	}
	for _, a := range try {
		if act, reorder := ask(a); act != window.DragNone {
			return a, act, reorder
		}
	}
	return DropAt{}, window.DragNone, false
}

// DragOver shows where d would drop and returns what it would do
// (DragTarget). The list takes drags when OnDragOver is set, and its
// own rows when Reorderable.
func (l *List) DragOver(d *Drag, pos gfx.Point) window.DragAction {
	l.dragSpring(d, pos)
	l.dragAutoScroll(pos)
	at, act, _ := l.dropAt(d, pos)
	if act == window.DragNone {
		l.hideDrop()
		return act
	}
	if !l.dnd.show || l.dnd.at != at {
		l.dnd.show, l.dnd.at = true, at
		l.dnd.indent = 0
		if l.dropIndentHook != nil && !at.On {
			l.dnd.indent = l.dropIndentHook(at.Index)
		}
		l.Invalidate()
	}
	return act
}

// DragLeave hides the drop indicator (DragTarget).
func (l *List) DragLeave(*Drag) { l.hideDrop() }

// DragDrop drops d (DragTarget): a reorder of the list's own rows goes
// to OnMove, anything else to OnDrop.
func (l *List) DragDrop(d *Drag, pos gfx.Point, action window.DragAction) {
	l.hideDrop()
	at, act, reorder := l.dropAt(d, pos)
	if act == window.DragNone {
		return
	}
	if reorder {
		rows := l.dnd.outRows
		l.dnd.outRows = nil
		d.reordered = true                   // the rows stay: not a move for OnEnd
		l.move(rows, min(at.Index, l.count)) // OnDragOver may remove rows
		return
	}
	if l.OnDrop != nil {
		l.OnDrop(d, at, action)
	}
}

func (l *List) hideDrop() {
	if l.dnd.show {
		l.dnd.show = false
		l.Invalidate()
	}
}

// paintDrop draws the drop indicator: a ring around the row a drop goes
// onto, or a line in the gap it goes into.
func (l *List) paintDrop(p *Painter) {
	at, show := l.dnd.held.shown(l.root, l.dnd.at, l.dnd.show)
	if !show {
		return
	}
	indent := l.dnd.indent
	if !l.dnd.show {
		indent = 0
		if l.dropIndentHook != nil && !at.On {
			indent = l.dropIndentHook(at.Index)
		}
	}
	t := p.Theme
	sh, sr := l.stickyRow()
	if at.On && at.Index < l.count {
		y, h := l.rowSpan(at.Index)
		y -= l.s.off.Y
		if at.Index == sh {
			y = sr.Y // the pinned header, where it is drawn
		}
		r := gfx.Rect{X: 2, Y: y + 1, W: l.rect.W - 4, H: h - 2}
		p.FillRound(r, 3, t.Accent.WithAlpha(40))
		p.StrokeRound(r, 3, 2, t.Accent)
		return
	}
	y := l.rowTop(at.Index) - l.s.off.Y
	if sh >= 0 && y < sr.Y+sr.H {
		y = sr.Y + sr.H // a gap under the pinned header: show it at its edge
	}
	y = clamp(y, 1, l.rect.H-1)
	x0, x1 := 4+indent, l.rect.W-4
	dot := x0 + 1
	if l.rtl() {
		x0, x1 = 4, l.rect.W-4-indent
		dot = x1 - 1
	}
	if x1 > x0 {
		p.Fill(gfx.Rect{X: x0, Y: y - 1, W: x1 - x0, H: 2}, t.Accent)
		p.FillCircle(dot, y, 3, t.Accent)
	}
}

// dragAutoScroll scrolls the list while a drag hovers near its top or
// bottom edge.
func (l *List) dragAutoScroll(pos gfx.Point) {
	r := l.Root()
	if r == nil || l.dnd.stopAuto != nil || !l.dragNearEdge(pos) {
		return
	}
	last := time.Time{}
	l.dnd.stopAuto = r.Animate(func(now time.Time) bool {
		p := l.ToLocal(r.pointer)
		if r.Dragging() == nil || !l.dragNearEdge(p) || l.Root() != r {
			l.dnd.stopAuto = nil
			return false
		}
		dt := 0.016
		if !last.IsZero() {
			dt = min(now.Sub(last).Seconds(), 0.1)
		}
		last = now
		edge := l.rowH()
		v := (p.Y - (l.rect.H - edge)) * 12
		if p.Y < edge {
			v = -(edge - p.Y) * 12
		}
		l.s.setOffset(gfx.Point{X: l.s.off.X, Y: l.s.off.Y + v*dt})
		l.syncRows()
		r.refreshDrag()
		return true
	})
}

// dragNearEdge reports whether pos (the list's coordinates) is inside
// the list, within a row of its top or bottom.
func (l *List) dragNearEdge(pos gfx.Point) bool {
	edge := l.rowH()
	return pos.X >= 0 && pos.X < l.rect.W && pos.Y >= 0 && pos.Y < l.rect.H &&
		(pos.Y < edge || pos.Y > l.rect.H-edge)
}

// dragSpring opens a closed tree node a drag hovers over for a moment
// (springHook), so the items can be dropped inside it.
func (l *List) dragSpring(d *Drag, pos gfx.Point) {
	i := l.rowAt(pos)
	if i == l.dnd.spring && d.id == l.dnd.springID {
		return
	}
	if l.dnd.unSpring != nil {
		l.dnd.unSpring()
		l.dnd.unSpring = nil
	}
	l.dnd.spring, l.dnd.springID = i, d.id
	r := l.Root()
	if i < 0 || l.springHook == nil || r == nil {
		return
	}
	open := l.springHook(i)
	if open == nil {
		return
	}
	l.dnd.unSpring = r.After(springDelay, func() {
		l.dnd.unSpring = nil
		p := l.ToLocal(r.pointer)
		if r.Dragging() == nil || l.Root() != r || l.rowAt(p) != i || p.X < 0 || p.X >= l.rect.W {
			l.dnd.spring = -1
			return
		}
		open()
		l.dnd.spring = -1
		r.refreshDrag()
	})
}
