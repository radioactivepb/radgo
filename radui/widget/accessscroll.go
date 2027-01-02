package widget

// Scroll state and table cells for assistive technologies (radgo #65):
// what the widgets put in a11y.Node's Scroll, Grid and Cell, and how the
// scroll requests are carried out.

import (
	"math"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
)

// access returns the scroll state for a node, with step one line (0 for
// the default), or nil before the widget is laid out. Content and offset
// are cut to what the widget can really scroll to (max), so that a
// client at the end reads exactly the end, and X counts from the left in
// either direction.
func (s *scrollState) access(step float64) *a11y.Scroll {
	if s.view.W <= 0 && s.view.H <= 0 {
		return nil
	}
	m := s.max()
	if !s.h {
		m.X = 0
	}
	if !s.v {
		m.Y = 0
	}
	return &a11y.Scroll{
		X: clamp(s.physX(), 0, m.X), Y: clamp(s.off.Y, 0, m.Y),
		ViewW: s.view.W, ViewH: s.view.H,
		ContentW: s.view.W + m.X, ContentH: s.view.H + m.Y,
		Step: step, RightToLeft: s.fromRight(),
	}
}

// accessTo scrolls to x from the left and y from the top at once, for a
// ScrollTo request. NaN leaves an axis where it is.
func (s *scrollState) accessTo(x, y float64) {
	if math.IsNaN(x) {
		x = s.physX()
	}
	if math.IsNaN(y) {
		y = s.off.Y
	}
	if s.fromRight() {
		x = s.max().X - x
	}
	if s.stopAnim != nil {
		s.stopAnim()
		s.stopAnim = nil
	}
	p := gfx.Point{X: x, Y: y}
	s.target = p
	s.setOffset(p)
	s.target = s.off
}

// accScroller is a widget whose own node scrolls: a11y.ScrollTo and
// a11y.ScrollBy move its scroll state, which accScroll brings up to date
// first.
type accScroller interface{ accScroll() *scrollState }

// isScroll reports whether k asks for a scroll, which the Root carries
// out for most widgets.
func isScroll(k a11y.RequestKind) bool {
	return k == a11y.ScrollTo || k == a11y.ScrollBy || k == a11y.ScrollIntoView
}

// accRevealer is a widget that can show one of its virtual nodes, for
// a11y.ScrollIntoView.
type accRevealer interface{ accReveal(key int) }

// accRowHolder is a widget that scrolls rows or tiles made of widgets:
// it can show the one that is or holds child, one of its children.
type accRowHolder interface{ accRevealChild(child Widget) }

// accessReveal scrolls until the node key of w shows (-1 for w itself),
// without moving the focus or the selection: first inside w, then in
// every scrolling ancestor, innermost first, as a focus move does. A
// ScrollView then shows the node, not w as a whole, which may be taller
// than the view.
func (r *Root) accessReveal(w Widget, key int) {
	if v, ok := w.(accRevealer); ok && key >= 0 {
		v.accReveal(key)
	}
	for child, p := w, w.WidgetBase().parent; p != nil; child, p = p, p.WidgetBase().parent {
		if sv, ok := p.(*ScrollView); ok && key >= 0 {
			// Asked for again each time: the ScrollView before moved it.
			if b := r.accessPart(w, key).Intersect(w.WidgetBase().WindowRect()); !b.Empty() {
				sv.showRect(b)
				continue
			}
		}
		switch s := p.(type) {
		case scroller:
			s.ScrollIntoView(w)
		case accRowHolder:
			s.accRevealChild(child)
		}
	}
}

// accessPart returns where w's virtual node key is now, in window
// coordinates, as w itself describes it; empty if it has none or is not
// laid out.
func (r *Root) accessPart(w Widget, key int) gfx.Rect {
	id := r.accessIDOf(w)
	_, c := r.describeAccess(w, w.WidgetBase().WindowRect(), gfx.Rect{}, id)
	for _, v := range c.virtual {
		if v.ID == id|uint64(uint32(key+1)) {
			return v.Bounds
		}
	}
	return gfx.Rect{}
}

func (sv *ScrollView) accScroll() *scrollState { return &sv.s }

func (l *List) accScroll() *scrollState { return &l.s }

func (l *List) accReveal(key int) {
	if l.accRow != nil {
		key = l.accRow(key)
	}
	if key >= 0 && key < l.count {
		l.ScrollToRow(key)
	}
}

func (l *List) accRevealChild(child Widget) {
	for i, w := range l.rows {
		if w == child {
			l.ScrollToRow(i)
			return
		}
	}
}

// accStep is one row, for a11y.Scroll.
func (l *List) accStep() float64 {
	if l.vh != nil {
		return l.estH()
	}
	return l.rowH()
}

func (t *Table) accScroll() *scrollState { return t.list.accScroll() }

func (g *GridView) accScroll() *scrollState { return &g.s }

func (g *GridView) accReveal(key int) {
	switch s := key - g.count; {
	case s < 0:
		g.ScrollToTile(key)
	case s < len(g.secStarts):
		g.ScrollToTile(g.secStarts[s]) // with the header above it
	}
}

func (g *GridView) accRevealChild(child Widget) {
	for i, w := range g.tiles {
		if w == child {
			g.ScrollToTile(i)
			return
		}
	}
}

func (a *TextArea) accScroll() *scrollState {
	a.sync(false)
	return &a.s
}

// accReveal scrolls the text to the link key of a RichEditor.
func (a *TextArea) accReveal(key int) {
	if a.root == nil {
		return
	}
	a.sync(false)
	if b := a.root.accessPart(a.self, key); !b.Empty() {
		y := b.Y - a.WindowRect().Y + a.s.off.Y
		a.s.reveal(gfx.Rect{X: a.s.physX(), Y: y - a.pad(), W: 1, H: b.H + 2*a.pad()})
	}
}

func (c *CodeEditor) accScroll() *scrollState {
	c.sync(false)
	return &c.s
}

func (d *DiffView) accScroll() *scrollState {
	d.scrollRange()
	return &d.s
}

// accReveal shows the row of a line or hunk header, leaving the view
// where it is sideways.
func (d *DiffView) accReveal(key int) {
	if d.Theme() == nil {
		return
	}
	k := d.accessLine(key)
	for i, r := range d.rows {
		if r.hunk != k.h || r.header != (k.i < 0) || !r.header && r.a != k.i && r.b != k.i {
			continue
		}
		lh := d.lineH()
		d.s.reveal(gfx.Rect{X: d.s.physX(), Y: d.pad() + float64(i)*lh, W: 1, H: lh})
		return
	}
}

func (m *menu) accReveal(key int) { m.ensureVisible(key) }

func (t *TabBar) accReveal(key int) { t.reveal(key) }

// tableCellIDs keeps the accessibility IDs of a table's cells. A cell's
// ID is aid<<32 | key. There are too many cells to number them by row
// and column, so a key is handed out when a cell comes into view, kept
// while the cell stays there, and not used again.
type tableCellIDs struct {
	aid  uint32
	next uint32
	keys map[[2]int]uint32 // {the row's key, column index} of the cells in the tree
	at   map[uint32][2]int // the same, the other way round
}

// accTable is the table whose cells a widget's subtree holds: TreeTable
// has it too.
func (t *Table) accTable() *Table { return t }

// accessCells starts the cells of a new walk of the rows, and returns a
// function that adds the cells of row i, whose node is row, with the key
// rowKey, and whose place in the list is box.
func (t *Table) accessCells(c *AccessContext) func(i, rowKey int, row *a11y.Node, box gfx.Rect) {
	ids, r := &t.cellIDs, c.root
	if ids.aid == 0 {
		ids.aid = lastAID.Add(1)
	}
	if r.accCellTables == nil {
		r.accCellTables = map[uint32]*Table{}
	}
	r.accCellTables[ids.aid] = t
	old := ids.keys
	ids.keys, ids.at = map[[2]int]uint32{}, map[uint32][2]int{}
	var cols []int // the shown columns in the order they are shown
	for _, k := range t.ord() {
		if !t.Columns[k].Hidden {
			cols = append(cols, k)
		}
	}
	return func(i, rowKey int, row *a11y.Node, box gfx.Rect) {
		for pos, col := range cols {
			at := [2]int{rowKey, col}
			key, ok := old[at]
			if !ok {
				if ids.next == math.MaxUint32 {
					ids.next = 0 // after four billion cells
				}
				ids.next++
				key = ids.next
			}
			ids.keys[at], ids.at[key] = key, at
			var b gfx.Rect
			states := row.States & a11y.Offscreen
			if t.shown(col) {
				cr, off := t.accessSide(t.colRect(col, box.H))
				b = gfx.Rect{X: cr.X, Y: box.Y, W: cr.W, H: box.H}
				if off {
					states |= a11y.Offscreen
				}
			}
			n := &a11y.Node{
				ID:      uint64(ids.aid)<<32 | uint64(key),
				Role:    a11y.RoleTableCell,
				States:  states,
				Bounds:  moved(b, c.origin.X, c.origin.Y),
				Cell:    &a11y.Cell{Row: i, Col: pos},
				Actions: []a11y.Action{a11y.Click},
			}
			if t.Cell != nil {
				n.Name = t.Cell(i, col)
			}
			c.nested = append(c.nested, nestedNode{parent: row, n: n})
		}
	}
}

// cellRow returns the list and the key of the row that a request for the
// cell key is carried out on, or nil for a cell that is gone, and the
// cell's column.
func (t *Table) cellRow(key uint32) (w Widget, row, col int) {
	at, ok := t.cellIDs.at[key]
	if !ok || t.list.self == nil {
		return nil, 0, -1
	}
	return t.list.self, at[0], at[1]
}

// accReveal shows the column of the header key.
func (t *Table) accReveal(key int) { t.ScrollToColumn(key) }
