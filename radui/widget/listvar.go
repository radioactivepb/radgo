package widget

import (
	"math"
	"weak"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Variable-height rows (#224). A List in this mode keeps a varRows: the
// rows' heights, measured as they come on screen and estimated until
// then. The view is held by an anchor (a row, and the view's top
// relative to that row's top) rather than by its offset, so rows above
// it that are measured, change height, come or go leave what is on
// screen still; with StickToBottom the end of the list holds it
// instead.

// SetVariableHeight switches the list between rows of one height (the
// default, RowHeight) and rows of their own heights, such as chat
// messages, mail previews or wrapped log lines. In a variable-height
// list:
//
//   - Rows are measured only as they come on screen: by MeasureRow
//     when set, else the Row widget's measured height at the list's
//     width, else the Text wrapped to that width (the default rows wrap
//     instead of being cut). Rows not measured yet count as
//     EstimatedRowHeight. Lists of a million rows stay cheap: finding
//     a row or its place is O(log n).
//   - The view stays on its rows when rows above it are measured,
//     change height (RefreshRow, a Row widget that relayouts) or are
//     inserted and removed (InsertRows, RemoveRows): what is on screen
//     does not move.
//   - StickToBottom keeps the view at the end while the list grows.
//
// Selection, the keyboard, reordering and accessibility work as in an
// equal-height list; Page Up and Page Down move about a view's height.
//
// Switching keeps the row at the view's top and redraws every row, as
// Refresh does.
func (l *List) SetVariableHeight(on bool) {
	if on == (l.vh != nil) {
		return
	}
	l.finishDrag(false)
	if on {
		ai, ady := l.viewAnchor()
		// Before the first layout the view has no height to be at the
		// end of: the list starts at its end, whatever was set first.
		atEnd := l.rect.H == 0 || l.AtEnd()
		l.vh = newVarRows(l.count)
		l.vh.anchor, l.vh.dy, l.vh.pinned = ai, ady, atEnd
	} else {
		top, _ := l.visible()
		y, h := l.rowSpan(top)
		frac := 0.0 // how much of the top row is scrolled past
		if h > 0 {
			frac = (l.s.off.Y - y) / h
		}
		l.vh = nil
		l.s.content.H = l.contentH()
		l.setOffsetQuiet(l.rowTop(top) + frac*l.rowH())
	}
	l.Refresh()
}

// VariableHeight reports whether the rows have their own heights (see
// SetVariableHeight).
func (l *List) VariableHeight() bool { return l.vh != nil }

// InsertRows tells the list that n rows were inserted into the model
// before row at (0 for the top, Count() for the end), and adds them.
// Selected rows, the cursor and the Row widgets after at move with
// their rows, and what is on screen stays still: rows inserted above
// the view, or at its top row, go out of sight above it (scroll to them
// to show them), as when a chat loads older messages. The selection
// keeps its rows, so OnSelect is not called. An open inline rename and
// a drag of the list's own rows (OnDragStart) follow their rows too. It
// ends a reorder drag without moving anything. at is clamped to the rows; n <= 0 does
// nothing.
func (l *List) InsertRows(at, n int) {
	if n <= 0 {
		return
	}
	at = min(max(at, 0), l.count)
	l.finishDrag(false)
	l.pressRow = -1
	old := l.count
	ai, ady := l.viewAnchor()
	shift := func(i int) int {
		if i >= at {
			return i + n
		}
		return i
	}
	l.count += n
	l.remapRows(shift, nil)
	if old > 0 {
		l.cursor, l.anchor = shift(l.cursor), shift(l.anchor)
		if at <= ai {
			ai += n
		}
	}
	if v := l.vh; v != nil {
		v.insert(at, n)
		if v.reveal > 0 {
			v.reveal = shift(v.reveal-1) + 1
		}
	}
	l.setViewAnchor(ai, ady)
}

// RemoveRows tells the list that the n rows from row at were removed
// from the model, and drops them. Selected rows, the cursor and the Row
// widgets after them move with their rows; the removed rows leave the
// selection without a call to OnSelect, and a cursor on them goes to
// the row after them (or the new last row). What is on screen stays
// still where it can: the rows below a removed block that held the
// view's top take its place. An open inline rename follows its row, or
// ends without OnRename when its row is removed; a drag of the list's
// own rows (OnDragStart) follows its rows and leaves out removed ones.
// It ends a reorder drag without moving anything. Rows outside the list are ignored.
func (l *List) RemoveRows(at, n int) {
	if at < 0 {
		n += at
		at = 0
	}
	n = min(n, l.count-at)
	if n <= 0 {
		return
	}
	l.finishDrag(false)
	l.pressRow = -1
	ai, ady := l.viewAnchor()
	gone := func(i int) bool { return i >= at && i < at+n }
	shift := func(i int) int {
		switch {
		case i >= at+n:
			return i - n
		case i >= at:
			return at // a removed row: the row after the block
		}
		return i
	}
	l.count -= n
	l.remapRows(shift, gone)
	last := max(0, l.count-1)
	l.cursor, l.anchor = min(shift(l.cursor), last), min(shift(l.anchor), last)
	if gone(ai) {
		ady = min(ady, 0)
	}
	ai = shift(ai)
	if v := l.vh; v != nil {
		v.remove(at, n)
		if v.reveal > 0 {
			v.reveal = min(shift(v.reveal-1), max(0, l.count-1)) + 1
		}
	}
	l.setViewAnchor(ai, ady)
}

// remapRows moves the selection and the Row widgets to the indices
// shift gives them, after dropping the rows gone reports (nil: none).
// A Row widget that moves is rebound to its new index, with itself as
// reuse as in RefreshRow (so its focus and composition stay), since
// its handlers may hold the old index. Call it with l.count already
// changed.
func (l *List) remapRows(shift func(int) int, gone func(int) bool) {
	sel := make(map[int]bool, len(l.selected))
	for i := range l.selected {
		if gone == nil || !gone(i) {
			sel[shift(i)] = true
		}
	}
	l.selected = sel
	l.remapSections(shift, gone)
	rows := make(map[int]Widget, len(l.rows))
	for i, w := range l.rows {
		if gone != nil && gone(i) {
			l.spare = append(l.spare, w)
			continue
		}
		j := shift(i)
		if j != i && l.Row != nil {
			if nw := l.Row(j, w); nw != w {
				l.root.heir(w, l.self)
				l.spare = append(l.spare, w)
				w = nw
			}
			w.WidgetBase().mcOK = false
		}
		rows[j] = w
	}
	l.rows = rows
	l.hoverRow = -1 // the next pointer move finds it
	l.textCache = nil
	if t := l.table; t != nil {
		t.cells = nil // its cell layouts are keyed by the old row indices (#310)
	}
	// Other state that names a row (#308). A slow-click rename waiting
	// on a row is called off, as the pressed row is.
	l.rename.cancelSlow()
	if i := l.clickRow; i >= 0 {
		if gone != nil && gone(i) {
			l.clickRow = -1
		} else {
			l.clickRow = shift(i)
		}
	}
	if h := &l.dnd.held; h.d != nil {
		if gone != nil && gone(h.at.Index) {
			h.gone = true
		} else {
			h.at.Index = shift(h.at.Index)
		}
	}
	if out := l.dnd.outRows; out != nil {
		// A drag of the list's own rows reorders the rows it took
		// where they are now; with all of them gone it goes on, but no
		// longer reorders (as after SetCount).
		moved := make([]int, 0, len(out))
		for _, i := range out {
			if gone == nil || !gone(i) {
				moved = append(moved, shift(i))
			}
		}
		l.dnd.outRows = nil
		if len(moved) > 0 {
			l.dnd.outRows = moved
		}
	}
	if l.rename.field != nil {
		if gone != nil && gone(l.rename.row) {
			l.EndEdit(false) // its row is gone: nothing to commit to
		} else {
			l.rename.row = shift(l.rename.row)
			l.Relayout() // Arrange puts the editor on its row
		}
	}
}

// RefreshRow redraws row i after its data changed: it rebinds its Row
// widget (Row is called with the row's own widget as reuse), and a
// variable-height list measures the row again, keeping the view still
// if it is above it. Rows outside the list are ignored.
func (l *List) RefreshRow(i int) {
	if i < 0 || i >= l.count {
		return
	}
	delete(l.textCache, i)
	if t := l.table; t != nil {
		for k := range t.cells {
			if k[0] == i {
				delete(t.cells, k) // #310
			}
		}
	}
	if l.vh != nil {
		l.vh.staleRow(i)
	}
	if w, ok := l.rows[i]; ok && l.Row != nil {
		if nw := l.Row(i, w); nw != w {
			l.root.heir(w, l.self)
			l.rows[i] = nw
			l.spare = append(l.spare, w)
		}
		l.rows[i].WidgetBase().mcOK = false
	}
	l.Relayout()
	l.Invalidate()
}

// AtEnd reports whether the view is at the end of the list (or the
// rows all fit), for example to offer a "jump to the latest" button
// when it is not.
func (l *List) AtEnd() bool { return l.s.off.Y >= l.s.max().Y-0.5 }

// ScrollToEnd scrolls to the very end of the list, immediately; with
// StickToBottom the view then stays there as the list grows. Unlike
// ScrollToRow(Count()-1), it shows the bottom of a last row taller than
// the list.
func (l *List) ScrollToEnd() {
	if l.s.stopAnim != nil {
		l.s.stopAnim()
		l.s.stopAnim = nil
	}
	v := l.vh
	if v == nil {
		l.s.content.H = l.contentH()
		l.s.setOffset(gfx.Point{X: l.s.off.X, Y: l.s.max().Y})
		l.s.target = l.s.off
		l.syncRows()
		return
	}
	v.pinned = true
	for k := 0; k < 8; k++ {
		l.s.content.H = l.contentH()
		l.setOffsetQuiet(l.s.max().Y)
		l.takeAnchor(false)
		l.syncVar()
		if l.AtEnd() {
			break
		}
	}
	v.pinned = true
}

// estH returns the height of a row not measured yet.
func (l *List) estH() float64 { return l.vh.est(l.EstimatedRowHeight, l.rowH()) }

// contentH returns the height of all the rows, with the room for a
// horizontal scroll bar under them.
func (l *List) contentH() float64 {
	if v := l.vh; v != nil {
		return v.top(l.count, l.estH()) + l.barRoom()
	}
	return float64(l.count)*l.rowH() + l.barRoom()
}

// contentW returns the width of the rows: the list's own but for a Table's
// that scrolls sideways.
func (l *List) contentW() float64 {
	if t := l.table; t != nil {
		return max(l.rect.W, t.contentW())
	}
	return l.rect.W
}

// barRoom returns the height kept free under the last row for the scroll
// bar of a Table that scrolls sideways, so that it covers no row at the
// end; 0 without one.
func (l *List) barRoom() float64 {
	if t := l.table; t != nil && t.ScrollSideways && l.s.content.W > l.s.view.W+0.5 {
		return barWide + barGap
	}
	return 0
}

// rowTop returns row i's top in content coordinates; i == Count() is
// the end of the rows.
func (l *List) rowTop(i int) float64 {
	if v := l.vh; v != nil {
		return v.top(i, l.estH())
	}
	return float64(i) * l.rowH()
}

// rowSpan returns row i's top and height in content coordinates.
func (l *List) rowSpan(i int) (y, h float64) {
	if v := l.vh; v != nil {
		est := l.estH()
		return v.top(i, est), v.height(i, est)
	}
	h = l.rowH()
	return float64(i) * h, h
}

// pageFrom returns the row Page Down (dir 1) or Page Up (-1) moves the
// cursor to from row i, before clamping.
func (l *List) pageFrom(i, dir int) int {
	v := l.vh
	if v == nil {
		return i + dir*max(1, int(l.rect.H/l.rowH())-1)
	}
	est := l.estH()
	y := v.top(i, est) + float64(dir)*max(1, l.rect.H-v.height(i, est))
	j := v.index(y, est)
	if y < 0 {
		j = 0
	}
	if j == i {
		j = i + dir
	}
	return j
}

// gapAt returns the gap between rows nearest to y (content
// coordinates), from 0 to Count(), for a reorder drag.
func (l *List) gapAt(y float64) int {
	if v := l.vh; v != nil {
		if l.count == 0 {
			return 0
		}
		est := l.estH()
		i := v.index(y, est)
		if y >= v.top(i, est)+v.height(i, est)/2 {
			i++
		}
		return max(0, min(i, l.count))
	}
	return max(0, min(int(math.Round(y/l.rowH())), l.count))
}

// viewAnchor returns the row the view is held by and the view's top
// relative to that row's top.
func (l *List) viewAnchor() (row int, dy float64) {
	if v := l.vh; v != nil {
		return v.anchor, v.dy
	}
	h := l.rowH()
	row = max(0, min(int(l.s.off.Y/h), l.count-1))
	return row, l.s.off.Y - float64(row)*h
}

// setViewAnchor holds the view by row at dy and redraws, after the rows
// changed.
func (l *List) setViewAnchor(row int, dy float64) {
	if v := l.vh; v != nil {
		v.anchor, v.dy = max(0, min(row, l.count)), dy
		l.syncVar()
	} else {
		l.s.content.H = l.contentH()
		l.setOffsetQuiet(float64(row)*l.rowH() + dy)
		l.syncRows()
	}
	l.Relayout()
	l.Invalidate()
}

// setOffsetQuiet moves the view to y without copying pixels (the rows
// under it changed) and without the onScroll hook. A wheel glide in
// progress moves with it.
func (l *List) setOffsetQuiet(y float64) {
	s := &l.s
	p := s.snap(gfx.Point{X: s.off.X, Y: y})
	if s.stopAnim != nil {
		s.target = s.snap(gfx.Point{X: s.target.X, Y: s.target.Y + p.Y - s.off.Y})
	} else {
		s.target = p
	}
	if p != s.off {
		s.off = p
		l.accessChanged()
		l.Invalidate()
	}
}

// scrolled is the onScroll hook: the user (or a reveal) moved the view.
func (l *List) scrolled() {
	if l.table != nil {
		l.table.sideScrolled()
	}
	if l.vh != nil {
		l.takeAnchor(true)
	}
	l.syncRows()
	l.hoverScrolled()
}

// hoverScrolled moves the highlight to the row now under a still pointer.
// Only the two rows are painted again, so that the scroll can still copy
// the others.
func (l *List) hoverScrolled() {
	r := l.root
	if r == nil || !l.hovered || r.capture != nil || r.touchHeld() || r.drag != nil && !r.drag.out {
		return
	}
	wr := l.WindowRect()
	i := l.rowAt(gfx.Point{X: r.pointer.X - wr.X, Y: r.pointer.Y - wr.Y})
	if i == l.hoverRow {
		return
	}
	old := l.hoverRow
	l.hoverRow = i
	for _, k := range []int{old, i} {
		if k >= 0 && k < l.count {
			y, h := l.rowSpan(k)
			l.invalidatePart(gfx.Rect{Y: y - l.s.off.Y, W: l.rect.W, H: h})
		}
	}
}

// takeAnchor holds the view by its first visible row that is measured
// (rows that are only estimated may still change), else its top row.
// After a scroll (user) it also notes whether the view is at the end.
func (l *List) takeAnchor(user bool) {
	v := l.vh
	if user {
		v.pinned = l.AtEnd()
		v.reveal = 0
	}
	first, last := l.visible()
	a := first
	for i := first; i < last; i++ {
		if v.fresh(i) {
			a = i
			break
		}
	}
	v.anchor = a
	v.dy = l.s.off.Y - v.top(a, l.estH())
}

// applyAnchor moves the view back to its anchor (or the end) after
// heights changed.
func (l *List) applyAnchor() {
	v := l.vh
	l.s.content.H = l.contentH()
	if l.StickToBottom && v.pinned {
		l.setOffsetQuiet(l.s.max().Y)
		return
	}
	l.setOffsetQuiet(v.top(v.anchor, l.estH()) + v.dy)
}

// syncVar measures the rows on screen, holds the view by its anchor
// while their heights settle, and builds and places the Row widgets.
func (l *List) syncVar() {
	v := l.vh
	r := l.root
	r.hold()
	defer r.release()
	defer l.keepFocus()()
	th := l.Theme()
	ready := th != nil && l.rect.W > 0 && l.rect.H > 0
	// Heights hold for one width and one theme (its fonts and sizes).
	if ready && (l.rect.W != v.width || weak.Make(th) != v.theme) {
		v.width, v.theme = l.rect.W, weak.Make(th)
		v.stale()
		l.textCache = nil
	}
	changed, more := false, false
	// Each pass measures the rows now on screen; measuring can bring
	// other rows on screen (rows shorter than estimated), which the next
	// pass measures. A few passes settle any view.
	for pass := 0; pass < 16; pass++ {
		l.applyAnchor()
		if !ready {
			break
		}
		first, last := l.visible()
		more = false
		for i := first; i < last; i++ {
			if h, ok := l.measureVar(i); ok && v.set(i, h) {
				more = true
			}
		}
		if i, _ := l.stickyRow(); i >= 0 && (i < first || i >= last) {
			if h, ok := l.measureVar(i); ok && v.set(i, h) {
				more = true
			}
		}
		if !more {
			break
		}
		changed = true
	}
	if changed {
		l.Invalidate()
		l.accessChanged()
	}
	if more {
		// Still settling after every pass (estimates far from the real
		// heights): the rows placed now may be painted at an estimated
		// height, so measure again in the next layout.
		l.Relayout()
	}
	l.placeVarRows()
	if !ready {
		return // nothing measured: the anchor stands
	}
	l.takeAnchor(false)
	if i := v.reveal - 1; i >= 0 {
		v.reveal = 0
		l.scrollToVar(i)
	}
}

// measureVar returns row i's height and true, or false when the row
// is already measured and cannot have changed.
func (l *List) measureVar(i int) (float64, bool) {
	v := l.vh
	switch {
	case l.MeasureRow != nil:
		if v.fresh(i) {
			return 0, false
		}
		return l.MeasureRow(i, l.rect.W), true
	case l.Row != nil:
		// Measured on every pass: the cached answer is cheap, and a row
		// whose content changed (it called Relayout) is measured anew.
		w, ok := l.rows[i]
		if !ok {
			// Rows that left the screen in this pass go to spare only in
			// placeVarRows, so a scroll can build a few widgets more than
			// it needs here. Freeing them earlier would lose the row that
			// holds the focus, which placeVarRows hands to setRowKids;
			// the extra widgets stay as spares and are reused.
			w = l.Row(i, l.takeSpare())
			l.rows[i] = w
			w.WidgetBase().mcOK = false
			if !containsWidget(l.children, w) {
				l.children = append(l.children, w)
				l.attachChild(w)
				l.accessChanged()
			}
		}
		return MeasureChild(w, Constraints{MinW: l.rect.W, MaxW: l.rect.W, MaxH: Inf}).H, true
	case v.fresh(i):
		return 0, false
	case l.PaintRow != nil || l.Text == nil:
		return l.rowH(), true
	}
	t := l.Theme()
	face := t.Body()
	lay := l.layoutRow(face, i)
	m := face.Metrics()
	pad := max(0, (l.rowH()-(m.Ascent+m.Descent))/2)
	return lay.Height + 2*pad, true
}

// placeVarRows makes the Row widgets of the rows on screen the list's
// children, at their tops and heights.
func (l *List) placeVarRows() {
	if l.Row == nil && l.placeholder == nil && len(l.children) == 0 {
		return
	}
	r := l.root
	first, last := l.visible()
	sticky, sr := l.stickyRow()
	focusRow := -1
	for i, w := range l.rows {
		if (i < first || i >= last) && i != sticky {
			if r != nil && r.focusWithin(w) {
				focusRow = i
			}
			delete(l.rows, i)
			r.heir(w, l.self)
			l.spare = append(l.spare, w)
		}
	}
	kids := make([]Widget, 0, last-first+1)
	for i := first; i < last && l.Row != nil; i++ {
		w, ok := l.rows[i]
		if !ok {
			w = l.Row(i, l.takeSpare())
			l.rows[i] = w
		}
		kids = append(kids, w)
	}
	kids = l.stickyKids(kids, first, last, sticky)
	l.setRowKids(kids, focusRow)
	est := l.estH()
	v := l.vh
	for i := first; i < last && l.Row != nil; i++ {
		w := l.rows[i]
		w.WidgetBase().SetRect(gfx.Rect{Y: v.top(i, est), W: l.rect.W, H: v.height(i, est)})
		arrangeTree(w)
	}
	l.placeSticky(sticky, sr)
}

// scrollToVar is ScrollToRow for a variable-height list: it reveals the
// row, measures what comes on screen, and reveals it again if its
// height was not what was estimated.
func (l *List) scrollToVar(i int) {
	if l.count == 0 {
		return
	}
	i = max(0, min(i, l.count-1))
	v := l.vh
	if l.s.stopAnim != nil {
		l.s.stopAnim()
		l.s.stopAnim = nil
	}
	for k := 0; k < 4; k++ {
		est := l.estH()
		top, h := v.top(i, est), v.height(i, est)+l.barRoom()
		y := l.s.off.Y
		above := l.pinnedAbove(i) // kept clear for the pinned header
		switch {
		case top-above < y:
			y = top - above
		case top+h > y+l.s.view.H:
			y = min(top-above, top+h-l.s.view.H)
		case k > 0:
			return // shown
		}
		l.s.content.H = l.contentH()
		l.setOffsetQuiet(y)
		v.anchor, v.dy = i, l.s.off.Y-top
		v.pinned = l.AtEnd()
		l.syncVar()
		if l.Theme() == nil || l.rect.Empty() {
			v.reveal = i + 1 // done again once the rows can be measured
			return
		}
	}
}
