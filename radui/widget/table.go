package widget

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// TableColumn describes one column of a Table.
type TableColumn struct {
	// Title is the header text.
	Title string
	// Width is the column's width in logical pixels; 0 shares the room
	// the fixed columns leave. Dragging a header edge fixes it.
	Width    float64
	MinWidth float64    // 0 means 40
	Align    text.Align // of the cells; AlignStart by default
}

// Table is a List with columns: a header row of titles that can be
// resized by dragging their edges, and sorted by clicking when OnSort is
// set, over virtualized rows of cells. Selection, keyboard handling and
// activation are the List's (Table.List).
//
// In a right-to-left layout (Base.Direction) the columns run from the
// right, cells and titles take AlignStart as the right edge, the sort
// arrow sits at a header's left and a column is resized by its left
// edge.
//
// Make one with NewTable; the zero Table has no rows.
type Table struct {
	Base
	// Columns are the columns in reading order: left to right, or right
	// to left in a right-to-left layout. The table writes a column's
	// Width when the user resizes it.
	Columns []TableColumn
	// Cell returns the text of a cell. It must be set.
	Cell func(row, col int) string
	// OnSort is called when a header is clicked, with the column and
	// direction to sort by; the app sorts its rows and calls Refresh.
	// Leave it nil for a table that does not sort.
	OnSort func(col int, ascending bool)

	list    *List
	widths  []float64 // computed, logical pixels
	sortCol int
	sortAsc bool
	hover   int // header column under the pointer, -1
	drag    int // column whose right edge is being dragged, -1
	dragX   float64
	dragW   float64
	cursor  window.Cursor
	cells   map[[2]int]*text.Layout
	cellRTL bool // the direction cells was laid out for
	// cellFace is the face cells was laid out with (#219).
	cellFace *text.Face
}

// NewTable returns a table of rows rows.
func NewTable(cols []TableColumn, rows int, cell func(row, col int) string) *Table {
	t := &Table{Columns: cols, Cell: cell, sortCol: -1, hover: -1, drag: -1}
	t.list = NewList(rows, nil)
	t.list.PaintRow = t.paintRow
	t.list.table = t
	t.Add(t.list)
	return t
}

// List returns the rows: use it for the selection, OnSelect, OnActivate,
// Multi, SetCount and scrolling.
func (t *Table) List() *List { return t.list }

// Refresh redraws the cells after the data changed.
func (t *Table) Refresh() {
	t.cells = nil
	t.list.Refresh()
	t.Invalidate()
}

// SetCount changes the number of rows.
func (t *Table) SetCount(n int) {
	t.cells = nil
	t.list.SetCount(n)
}

// SortColumn returns the column the table shows as sorted (-1 for none)
// and its direction.
func (t *Table) SortColumn() (col int, ascending bool) { return t.sortCol, t.sortAsc }

// SetSortColumn marks a column as sorted without calling OnSort.
func (t *Table) SetSortColumn(col int, ascending bool) {
	t.sortCol, t.sortAsc = col, ascending
	t.Invalidate()
}

func (t *Table) headerH() float64 {
	if th := t.Theme(); th != nil {
		return th.ControlHeight
	}
	return 30
}

func (c TableColumn) minW() float64 {
	if c.MinWidth > 0 {
		return c.MinWidth
	}
	return 40
}

// layoutColumns shares the width between the columns.
func (t *Table) layoutColumns(w float64) {
	n := len(t.Columns)
	t.widths = append(t.widths[:0], make([]float64, n)...)
	fixed, flex := 0.0, 0
	for i, c := range t.Columns {
		if c.Width > 0 {
			t.widths[i] = max(c.Width, c.minW())
			fixed += t.widths[i]
		} else {
			flex++
		}
	}
	if flex == 0 {
		return
	}
	share := max(0, w-fixed) / float64(flex)
	for i, c := range t.Columns {
		if c.Width <= 0 {
			t.widths[i] = max(share, c.minW())
		}
	}
}

// Measure returns the size the Table wants within c (Widget).
func (t *Table) Measure(c Constraints) Size {
	h := t.headerH()
	inner := c
	inner.MinH, inner.MaxH = max(0, c.MinH-h), max(0, c.MaxH-h)
	s := MeasureChild(t.list, inner)
	return c.Clamp(Size{s.W, s.H + h})
}

// Arrange places the Table's children in its bounds (Widget).
func (t *Table) Arrange() {
	h := t.headerH()
	old := append([]float64(nil), t.widths...)
	t.layoutColumns(t.rect.W - 2)
	if len(old) != len(t.widths) {
		t.cells = nil
	} else {
		for i := range old {
			if old[i] != t.widths[i] {
				t.cells = nil
				break
			}
		}
	}
	t.list.SetRect(gfx.Rect{Y: h, W: t.rect.W, H: max(0, t.rect.H-h)})
}

// colX returns the start edge of column i as laid out left to right, in
// table coordinates; colRect and mirror place it on screen.
func (t *Table) colX(i int) float64 {
	x := 1.0
	for k := 0; k < i && k < len(t.widths); k++ {
		x += t.widths[k]
	}
	return x
}

// mirror returns r, laid out left to right in table coordinates, where
// it is on screen: reflected in a right-to-left table.
func (t *Table) mirror(r gfx.Rect) gfx.Rect {
	if t.rtl() {
		return mirrorX(r, t.rect.W)
	}
	return r
}

// colRect returns column i's rectangle on screen, h high.
func (t *Table) colRect(i int, h float64) gfx.Rect {
	return t.mirror(gfx.Rect{X: t.colX(i), W: t.widths[i], H: h})
}

// endX returns the x of column i's end edge on screen: its right edge,
// or its left edge right to left.
func (t *Table) endX(i int) float64 {
	if t.rtl() {
		return t.rect.W - t.colX(i+1)
	}
	return t.colX(i + 1)
}

// edgeAt returns the column whose end edge is near x, or -1.
func (t *Table) edgeAt(x float64) int {
	for i := range t.widths {
		if math.Abs(t.endX(i)-x) <= 4 {
			return i
		}
	}
	return -1
}

// colAt returns the column at x, or -1.
func (t *Table) colAt(x float64) int {
	for i := range t.widths {
		if c := t.colRect(i, 1); x >= c.X && x < c.X+c.W {
			return i
		}
	}
	return -1
}

// Paint draws the Table (Widget).
func (t *Table) Paint(p *Painter) {
	th := p.Theme
	h := t.headerH()
	hdr := gfx.Rect{W: t.rect.W, H: h}
	p.FillRound(hdr, th.Radius, th.Surface)
	p.Fill(gfx.Rect{Y: h / 2, W: t.rect.W, H: h / 2}, th.Surface)
	p.Save()
	p.Clip(hdr)
	defer p.Restore()
	face := th.Font(TypeLabel)
	for i, c := range t.Columns {
		if i >= len(t.widths) {
			break
		}
		// Laid out left to right, then mirrored right to left.
		x, w := t.colX(i), t.widths[i]
		if i == t.hover && t.OnSort != nil && t.drag < 0 {
			p.Fill(t.mirror(gfx.Rect{X: x, W: w, H: h}), th.Hover)
		}
		right := th.Padding
		if i == t.sortCol {
			right += 12
			cx := x + w - th.Padding - 4
			if t.rtl() {
				cx = t.rect.W - cx
			}
			dir := 1 // down: descending
			if t.sortAsc {
				dir = 3
			}
			p.Chevron(cx, h/2, 8, dir, 1.5, th.TextMuted)
		}
		box := t.mirror(gfx.Rect{X: x + th.Padding, W: max(1, w-th.Padding-right)})
		lay := face.Layout(c.Title, text.Options{MaxWidth: box.W, Truncate: true, Align: t.visualAlign(c.Align)})
		p.DrawLayout(lay, box.X, (h-lay.Height)/2, th.TextMuted)
		if i < len(t.Columns)-1 {
			p.Fill(t.mirror(gfx.Rect{X: x + w - 1, Y: 6, W: 1, H: h - 12}), th.Border)
		}
	}
	p.Fill(gfx.Rect{Y: h - 1, W: t.rect.W, H: 1}, th.Border)
}

// paintRow draws a row's cells (the list's PaintRow).
func (t *Table) paintRow(p *Painter, i int, r gfx.Rect, st RowState) {
	th := p.Theme
	face := th.Body()
	col := th.Text
	if st.Selected {
		col = th.SelectionText
	}
	for c := range t.Columns {
		if c >= len(t.widths) {
			break
		}
		x, w := t.colX(c), t.widths[c]
		lay := t.cellLayout(face, i, c, w-2*th.Padding)
		if lay == nil {
			continue
		}
		p.Save()
		p.Clip(t.mirror(gfx.Rect{X: x, Y: r.Y, W: w, H: r.H}))
		p.DrawLayout(lay, t.mirror(gfx.Rect{X: x + th.Padding, W: max(1, w-2*th.Padding)}).X, r.Y+(r.H-lay.Height)/2, col)
		p.Restore()
	}
}

func (t *Table) cellLayout(face *text.Face, row, col int, w float64) *text.Layout {
	if t.Cell == nil {
		return nil
	}
	// A theme change (font, size) gives a new face: drop the layouts
	// made with the old one (#219).
	if rtl := t.rtl(); t.cells == nil || len(t.cells) > 2048 || rtl != t.cellRTL || face != t.cellFace {
		t.cells, t.cellRTL, t.cellFace = map[[2]int]*text.Layout{}, rtl, face
	}
	k := [2]int{row, col}
	if l := t.cells[k]; l != nil {
		return l
	}
	l := face.Layout(t.Cell(row, col), text.Options{MaxWidth: max(1, w), Truncate: true, Align: t.visualAlign(t.Columns[col].Align)})
	t.cells[k] = l
	return l
}

// Cursor shows the resize arrows over a header edge.
func (t *Table) Cursor() window.Cursor {
	if t.drag >= 0 {
		return window.CursorResizeEW
	}
	return t.cursor
}

// Event handles an input event for the Table and reports whether it used it (Widget).
func (t *Table) Event(e Event) bool {
	pe, ok := e.(*PointerEvent)
	if !ok {
		return false
	}
	h := t.headerH()
	switch pe.Kind {
	case PointerMove, PointerEnter:
		if t.drag >= len(t.Columns) {
			// The app took the column away during the resize (#199).
			t.drag = -1
			t.Invalidate()
		}
		if t.drag >= 0 {
			d := pe.Pos.X - t.dragX
			if t.rtl() {
				d = -d // the end edge is the left one
			}
			w := max(t.Columns[t.drag].minW(), t.dragW+d)
			if w != t.Columns[t.drag].Width {
				t.Columns[t.drag].Width = w
				t.Relayout()
			}
			return true
		}
		hov, cur := -1, window.CursorDefault
		if pe.Pos.Y < h {
			if t.edgeAt(pe.Pos.X) >= 0 {
				cur = window.CursorResizeEW
			} else {
				hov = t.colAt(pe.Pos.X)
			}
		}
		if hov != t.hover || cur != t.cursor {
			t.hover, t.cursor = hov, cur
			t.Invalidate()
			if r := t.Root(); r != nil {
				r.updateCursor()
			}
		}
		return pe.Pos.Y < h
	case PointerLeave:
		if t.hover >= 0 || t.cursor != window.CursorDefault {
			t.hover, t.cursor = -1, window.CursorDefault
			t.Invalidate()
		}
	case PointerDown:
		if pe.Pos.Y >= h || pe.Button != window.ButtonLeft {
			return false
		}
		// The widths are those of the last layout; Columns may have
		// become shorter since (#199).
		if i := t.edgeAt(pe.Pos.X); i >= 0 && i < len(t.Columns) {
			t.drag, t.dragX, t.dragW = i, pe.Pos.X, t.widths[i]
			// Columns before it keep their widths while it changes.
			for k := 0; k < i; k++ {
				t.Columns[k].Width = t.widths[k]
			}
			return true
		}
		if c := t.colAt(pe.Pos.X); c >= 0 && c < len(t.Columns) && t.OnSort != nil {
			asc := true
			if c == t.sortCol {
				asc = !t.sortAsc
			}
			t.sortCol, t.sortAsc = c, asc
			t.Invalidate()
			t.OnSort(c, asc)
		}
		return true
	case PointerUp, PointerCancel:
		if t.drag >= 0 {
			t.drag = -1
			t.Invalidate()
			return true
		}
		return pe.Pos.Y < h
	}
	return false
}

// rowText joins a row's cells for assistive technologies.
func (t *Table) rowText(i int) string {
	if t.Cell == nil {
		return ""
	}
	parts := make([]string, len(t.Columns))
	for c := range t.Columns {
		parts[c] = t.Cell(i, c)
	}
	return strings.Join(parts, ", ")
}
