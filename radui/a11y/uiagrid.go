package a11y

// The Scroll, ScrollItem, Grid, GridItem, Table and TableItem patterns
// of the Windows adapter (UIA_DESIGN.md section 4.4; radgo #65). No build
// tag, like the rest of the provider.
//
// All numbers in the model are the app's and all arguments a client's:
// nothing here indexes with one or lets one overflow.

import (
	"cmp"
	"math"
	"slices"
)

// bindGridMethods puts these patterns' methods into comIfaces.
func bindGridMethods(set func(ifaceIndex, string, func(*comObject, *callArgs) uintptr)) {
	set(uiScroll, "Scroll", scrollBy)
	set(uiScroll, "SetScrollPercent", setScrollPercent)
	set(uiScroll, "get_HorizontalScrollPercent", readScroll(func(h, v scrollAxis) float64 { return h.percent() }))
	set(uiScroll, "get_VerticalScrollPercent", readScroll(func(h, v scrollAxis) float64 { return v.percent() }))
	set(uiScroll, "get_HorizontalViewSize", readScroll(func(h, v scrollAxis) float64 { return h.viewSize() }))
	set(uiScroll, "get_VerticalViewSize", readScroll(func(h, v scrollAxis) float64 { return v.viewSize() }))
	set(uiScroll, "get_HorizontallyScrollable", readBool(uiScroll, func(n *Node) bool { h, _ := axes(n.Scroll); return h.can() }))
	set(uiScroll, "get_VerticallyScrollable", readBool(uiScroll, func(n *Node) bool { _, v := axes(n.Scroll); return v.can() }))

	set(uiScrollItem, "ScrollIntoView", scrollIntoView)

	set(uiGrid, "GetItem", getItem)
	set(uiGrid, "get_RowCount", readI4(uiGrid, func(n *Node) int32 { return count32(n.Grid.Rows) }))
	set(uiGrid, "get_ColumnCount", readI4(uiGrid, func(n *Node) int32 { return count32(n.Grid.Cols) }))

	set(uiGridItem, "get_Row", readI4(uiGridItem, func(n *Node) int32 { return count32(n.Cell.Row) }))
	set(uiGridItem, "get_Column", readI4(uiGridItem, func(n *Node) int32 { return count32(n.Cell.Col) }))
	set(uiGridItem, "get_RowSpan", readI4(uiGridItem, func(n *Node) int32 { return count32(cellSpan(n.Cell.RowSpan)) }))
	set(uiGridItem, "get_ColumnSpan", readI4(uiGridItem, func(n *Node) int32 { return count32(cellSpan(n.Cell.ColSpan)) }))
	set(uiGridItem, "get_ContainingGrid", containingGrid)

	set(uiTable, "GetRowHeaders", noHeaders(uiTable))
	set(uiTable, "GetColumnHeaders", columnHeaders)
	set(uiTable, "get_RowOrColumnMajor", readI4(uiTable, func(*Node) int32 { return rowOrColumnMajorRow }))

	set(uiTableItem, "GetRowHeaderItems", noHeaders(uiTableItem))
	set(uiTableItem, "GetColumnHeaderItems", columnHeaderItems)
}

// count32 is a row or column number as UIA's int: never negative.
func count32(v int) int32 { return int32(max(0, min(int64(v), math.MaxInt32))) }

// cellSpan is a Cell's span: 0, and anything below, means 1.
func cellSpan(v int) int { return max(1, v) }

// patternsAt is patternsOf with what depends on where the node is:
// ScrollItem under a node that scrolls, GridItem and TableItem only for
// a cell of a grid, and TextChild only for a link in a text.
func (s *uiaSnap) patternsAt(id uint64, n *Node) ifaceSet {
	set := patternsOf(n)
	if set&setOf(uiGridItem, uiTableItem) != 0 && s.gridOf(id) == 0 {
		set &^= setOf(uiGridItem, uiTableItem)
	}
	if set.has(uiTextChild) {
		if _, _, ok := s.linkText(id); !ok {
			set &^= setOf(uiTextChild)
		}
	}
	if id != s.tree.Root && s.ancestor(id, func(p *Node) bool { return p.Scroll != nil }) != 0 {
		set |= setOf(uiScrollItem)
	}
	return set
}

// ancestor is the nearest exposed ancestor of id that is ok, or 0.
func (s *uiaSnap) ancestor(id uint64, ok func(*Node) bool) uint64 {
	for range maxDepth {
		p, has := s.parent[id]
		if !has {
			break
		}
		if n := s.tree.Nodes[p]; n != nil && ok(n) {
			return p
		}
		id = p
	}
	return 0
}

// gridOf is the grid a node is in, or 0.
func (s *uiaSnap) gridOf(id uint64) uint64 {
	return s.ancestor(id, func(p *Node) bool { return p.Grid != nil })
}

// --- Scroll ---

// scrollAxis is one direction of a Scroll. mirrored is a horizontal axis
// that starts at the right: its percent counts from there, as the
// Scroll pattern's guidelines ask of right-to-left languages.
type scrollAxis struct {
	pos, view, content, step float64
	mirrored                 bool
}

// defaultScrollStep is a line where the model names none.
const defaultScrollStep = 40

func axes(s *Scroll) (h, v scrollAxis) {
	if s == nil {
		return h, v
	}
	step := s.Step
	if !(step > 0 && step < math.MaxFloat64) {
		step = defaultScrollStep
	}
	return scrollAxis{s.X, s.ViewW, s.ContentW, step, s.RightToLeft}, scrollAxis{s.Y, s.ViewH, s.ContentH, step, false}
}

// room is how far the axis scrolls, 0 when it cannot, also for sizes
// that are no numbers.
func (a scrollAxis) room() float64 {
	if r := a.content - a.view; a.view >= 0 && r > 0 && r <= math.MaxFloat64 {
		return r
	}
	return 0
}

func (a scrollAxis) can() bool { return a.room() > 0 }

// at is the offset, within the range.
func (a scrollAxis) at() float64 {
	if !(a.pos > 0) {
		return 0
	}
	r := a.room()
	if a.pos > r-1e-6 { // the end, but for rounding: exactly 100 percent
		return r
	}
	return a.pos
}

func (a scrollAxis) percent() float64 {
	if !a.can() {
		return uiaScrollPatternNoScroll
	}
	p := min(1, a.at()/a.room())
	if a.mirrored {
		p = 1 - p
	}
	return p * 100
}

func (a scrollAxis) viewSize() float64 {
	if !a.can() {
		return 100
	}
	return a.view / a.content * 100
}

// offset is the offset at percent p, from the left or top.
func (a scrollAxis) offset(p float64) float64 {
	p /= 100
	if a.mirrored {
		p = 1 - p
	}
	return a.room() * p
}

// by is how far a ScrollAmount moves: a small step is a line, a large
// one a view less a line, and at least a line. An increment goes toward
// 100 percent.
func (a scrollAxis) by(amount int32) float64 {
	if !a.can() {
		return 0
	}
	d := 0.0
	switch amount {
	case scrollAmountLargeDecrement:
		d = -max(a.view-a.step, a.step)
	case scrollAmountSmallDecrement:
		d = -a.step
	case scrollAmountLargeIncrement:
		d = max(a.view-a.step, a.step)
	case scrollAmountSmallIncrement:
		d = a.step
	}
	if a.mirrored {
		d = -d
	}
	return d
}

func readScroll(f func(h, v scrollAxis) float64) func(*comObject, *callArgs) uintptr {
	return func(o *comObject, a *callArgs) uintptr {
		c, hr := pattern(o, uiScroll, false)
		if hr != sOK {
			return uintptr(hr)
		}
		writeF64(a, 0, f(axes(c.n.Scroll)))
		return uintptr(sOK)
	}
}

func scrollBy(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiScroll, true)
	if hr != sOK {
		return uintptr(hr)
	}
	ha, va := a.i32(0), a.i32(1)
	for _, amount := range []int32{ha, va} {
		if amount < scrollAmountLargeDecrement || amount > scrollAmountSmallIncrement {
			return uintptr(eInvalidArg)
		}
	}
	h, v := axes(c.n.Scroll)
	if ha != scrollAmountNoAmount && !h.can() || va != scrollAmountNoAmount && !v.can() {
		return uintptr(uiaEInvalidOperation)
	}
	if ha == scrollAmountNoAmount && va == scrollAmountNoAmount {
		return uintptr(sOK)
	}
	return c.request(Request{Kind: ScrollBy, X: h.by(ha), Y: v.by(va)})
}

func setScrollPercent(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiScroll, true)
	if hr != sOK {
		return uintptr(hr)
	}
	h, v := axes(c.n.Scroll)
	to := [2]float64{math.NaN(), math.NaN()} // leave the axis alone
	change := false
	for k, ax := range []scrollAxis{h, v} {
		p := a.f64(k)
		switch {
		case p == uiaScrollPatternNoScroll: // leave this axis alone
		case !(p >= 0 && p <= 100): // also NaN
			return uintptr(eInvalidArg)
		case !ax.can():
			return uintptr(uiaEInvalidOperation)
		default:
			to[k], change = ax.offset(p), true
		}
	}
	if !change {
		return uintptr(sOK)
	}
	return c.request(Request{Kind: ScrollTo, X: to[0], Y: to[1]})
}

func scrollIntoView(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiScrollItem, true)
	if hr != sOK {
		return uintptr(hr)
	}
	return c.request(Request{Kind: ScrollIntoView})
}

// --- Grid and Table ---

// maxGridWalk bounds the nodes a search of a grid visits.
const maxGridWalk = 1 << 18

// walkGrid calls f for the nodes under grid, a grid within it left to
// itself, until f returns false.
func (s *uiaSnap) walkGrid(grid uint64, f func(id uint64, n *Node) bool) {
	stack := s.exposedChildren(grid)
	slices.Reverse(stack)
	for seen := 0; len(stack) > 0 && seen < maxGridWalk; seen++ {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := s.node(id)
		if n == nil || s.parent[id] == 0 {
			continue
		}
		if !f(id, n) {
			return
		}
		if n.Grid == nil {
			cs := s.exposedChildren(id)
			slices.Reverse(cs)
			stack = append(stack, cs...)
		}
	}
}

// cellAt is the cell of grid that covers row and col, or 0.
func (s *uiaSnap) cellAt(grid uint64, row, col int) (found uint64) {
	s.walkGrid(grid, func(id uint64, n *Node) bool {
		c := n.Cell
		if n.Role != RoleTableCell || c == nil || c.Row < 0 || c.Col < 0 {
			return true
		}
		// The differences cannot overflow: both sides are not negative.
		if row >= c.Row && row-c.Row < cellSpan(c.RowSpan) && col >= c.Col && col-c.Col < cellSpan(c.ColSpan) {
			found = id
		}
		return found == 0
	})
	return found
}

// headers are the column headers of grid in column order.
func (s *uiaSnap) headers(grid uint64) []uint64 {
	var ids []uint64
	s.walkGrid(grid, func(id uint64, n *Node) bool {
		if n.Role == RoleColumnHeader {
			ids = append(ids, id)
		}
		return true
	})
	col := func(id uint64) int {
		if c := s.tree.Nodes[id].Cell; c != nil {
			return c.Col
		}
		return 0
	}
	slices.SortStableFunc(ids, func(a, b uint64) int { return cmp.Compare(col(a), col(b)) })
	return ids
}

// giveArray writes the elements of ids, as a SAFEARRAY, to out
// parameter 0.
func (c uiaCall) giveArray(a *callArgs, ids []uint64) uintptr {
	var objs []*comObject
	for _, id := range ids {
		if e := c.w.objFor(c.s, id); e != nil {
			objs = append(objs, e)
		}
	}
	sa := newUnknownArray(objs)
	for _, e := range objs {
		e.release()
	}
	if sa == 0 {
		return uintptr(eOutOfMemory)
	}
	writeWord(a.out(0), sa)
	return uintptr(sOK)
}

func getItem(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiGrid, false)
	if hr != sOK {
		return uintptr(hr)
	}
	row, col := int(a.i32(0)), int(a.i32(1))
	if row < 0 || col < 0 || row >= c.n.Grid.Rows || col >= c.n.Grid.Cols {
		return uintptr(eInvalidArg)
	}
	// A cell out of view has no node: S_OK and no element.
	if id := c.s.cellAt(c.id, row, col); id != 0 {
		give(a, 2, c.w.objFor(c.s, id), uiSimple)
	}
	return uintptr(sOK)
}

func containingGrid(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiGridItem, false)
	if hr != sOK {
		return uintptr(hr)
	}
	if g := c.s.gridOf(c.id); g != 0 {
		give(a, 0, c.w.objFor(c.s, g), uiSimple)
	}
	return uintptr(sOK)
}

// noHeaders answers for row headers: there are none, an empty array.
func noHeaders(i ifaceIndex) func(*comObject, *callArgs) uintptr {
	return func(o *comObject, a *callArgs) uintptr {
		c, hr := pattern(o, i, false)
		if hr != sOK {
			return uintptr(hr)
		}
		return c.giveArray(a, nil)
	}
}

func columnHeaders(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiTable, false)
	if hr != sOK {
		return uintptr(hr)
	}
	return c.giveArray(a, c.s.headers(c.id))
}

// columnHeaderItems gives the headers of the columns a cell covers.
func columnHeaderItems(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiTableItem, false)
	if hr != sOK {
		return uintptr(hr)
	}
	col, n := c.n.Cell.Col, cellSpan(c.n.Cell.ColSpan)
	var ids []uint64
	for _, id := range c.s.headers(c.s.gridOf(c.id)) {
		h := c.s.tree.Nodes[id].Cell
		if h == nil || h.Col < 0 || col < 0 {
			continue
		}
		if h.Col >= col && h.Col-col < n || col >= h.Col && col-h.Col < cellSpan(h.ColSpan) {
			ids = append(ids, id)
		}
	}
	return c.giveArray(a, ids)
}
