package widget

import (
	"math"
	"slices"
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
	// Hidden leaves the column out: it is not drawn, read out or
	// offered for sorting, and its Width is kept, so it comes back as
	// wide as it was. Change it with Table.ShowColumn, or set it and
	// call Relayout. The column's index does not change: Cell, OnSort
	// and the rest still count hidden columns.
	Hidden bool
	// NoHide keeps the column out of reach of the column menu
	// (Table.ColumnMenu): the menu shows it checked but disabled. Use it
	// for the column that names the row.
	NoHide bool
	// Clickable makes a plain left click on one of the column's cells
	// call Table.OnCellClick, and Space on the row with the keyboard
	// cursor call it for the first shown Clickable column: a check box
	// column (TableCell.PaintCheck) toggles by mouse and keyboard.
	Clickable bool
	// ReadOnly keeps the column's cells from being edited when the
	// table's OnEdit is set: Enter, F2 and a double click leave them
	// alone and Tab skips them. New in 0.3.
	ReadOnly bool
}

// TableCell is a cell for Table.PaintCell to draw. The painter is
// clipped to the cell. Its Paint methods draw the cells most tables
// need, within Rect, following Align and the layout direction.
type TableCell struct {
	// Row and Col are the cell's row and column indexes.
	Row, Col int
	// Text is Table.Cell(Row, Col).
	Text string
	// Rect is the cell's content box in the painter's coordinates: the
	// cell less the theme's Padding at both sides.
	Rect gfx.Rect
	// State is the row's state. Color is the text colour that goes with
	// it: the theme's Text, or SelectionText on a selected row.
	State RowState
	Color gfx.Color
	// Align is the column's Align as the table's own text cells use
	// it: in a right-to-left layout (Painter.Direction) AlignStart and
	// AlignEnd are turned into AlignRight and AlignLeft.
	Align text.Align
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
// With ScrollSideways set the columns may be wider than the table, which
// then scrolls sideways, its header with its rows.
//
// Cells can be drawn by the app (PaintCell: an icon with text, a check
// box, a progress bar, a badge) and clicked (OnCellClick), and columns
// hidden (TableColumn.Hidden); with ColumnMenu set a right click on the
// header offers to show or hide columns. With OnEdit set the cells are
// edited in place.
//
// With ReorderColumns set the user moves a column by dragging its
// header sideways. Moving a column changes where it is shown, not its
// index: Columns, Cell, OnSort and the rest keep counting columns as
// the app made them, and ColumnOrder gives the order they are shown in.
//
// Make one with NewTable; the zero Table has no rows. TreeTable is a
// Table whose rows are a Tree's.
type Table struct {
	Base
	// Columns are the columns, shown in reading order (left to right,
	// or right to left in a right-to-left layout) unless they were
	// moved (ReorderColumns, SetColumnOrder). The table writes a
	// column's Width when the user resizes it.
	Columns []TableColumn
	// Cell returns the text of a cell. It must be set.
	Cell func(row, col int) string
	// OnSort is called when a header is clicked, with the column and
	// direction to sort by; the app sorts its rows and calls Refresh.
	// Leave it nil for a table that does not sort.
	//
	// The table knows rows by their numbers only, so the selection
	// stays on the same numbers, which now show other rows: OnSort must
	// put it where its rows went (List().SetSelected), or a following
	// Delete acts on the wrong ones. A TreeTable's selection follows its
	// nodes by itself, and a TableOf sorts its rows too.
	OnSort func(col int, ascending bool)
	// PaintCell, if set, is called to draw each cell of a shown column
	// and reports whether it did; for false the table draws the cell's
	// text as usual. Use TableCell's Paint methods or draw anything.
	// Cell must still be set, as without PaintCell: it gives each
	// cell's text, which screen readers read and PaintCell gets as
	// TableCell.Text, so give a drawn cell a fitting word ("Done",
	// "42%") too. With PaintCell set, Cell is called for every cell
	// painted.
	PaintCell func(p *Painter, c TableCell) bool
	// OnCellClick is called for a plain left click (no modifier key)
	// on a cell of a Clickable column (TableColumn.Clickable), after
	// the click has selected the row, and for Space (see Clickable). A
	// double click's second press does not call it. Change the data and
	// call Refresh.
	OnCellClick func(row, col int)
	// ColumnMenu makes a right click on the header open a menu with a
	// check item per column, to show or hide it (ColumnMenuItems). It
	// never hides the last shown column. Without it a right click on
	// the header opens the Table's ContextMenu, if any. The menu cannot
	// be reached from the keyboard on its own: put ColumnMenuItems in a
	// menu that can, such as a View menu or the rows' context menu.
	ColumnMenu bool
	// ReorderColumns lets the user move a column by dragging its header
	// sideways and dropping it between two others; a plain click on a
	// header still sorts, on release. Dragging cannot reach the keyboard:
	// offer MoveColumn in a menu too, such as "Move Column Left".
	ReorderColumns bool
	// OnColumnsChange, if set, is called when the user shows or hides a
	// column (ColumnMenu, ColumnMenuItems), resizes one by dragging
	// a header edge, or moves one by dragging its header
	// (ReorderColumns), after the table holds the change; read the new
	// layout from Columns (Hidden, Width) and ColumnOrder to keep it.
	// ShowColumn, setting Columns, SetColumnOrder and MoveColumn do not
	// call it. New in 0.3.
	OnColumnsChange func()
	// OnEdit, if set, makes the cells editable in place (all but those
	// of ReadOnly columns): a double click on a cell, or Enter or F2 on
	// the cursor row, opens a text field over the cell holding its text
	// (Cell). Enter or Tab commits the edit and Escape cancels it;
	// Tab and Shift+Tab then go on to the next or previous editable
	// cell, along the row and on to the next row. OnEdit is called for
	// a commit that changed the text, with the cell and the new text:
	// store it and return true, or return false to reject it, which
	// keeps the field open with the user's text (after Enter or Tab) so
	// it can be put right. A click elsewhere commits too; a rejected
	// text is then dropped. Only the user's edits call OnEdit. OnEdit
	// may itself call EndEdit, EditCell or move the focus: the editor
	// then closes without calling OnEdit again, and its answer stands.
	//
	// Enter and F2 edit the column last clicked on the row, or the
	// first editable column. With OnEdit set, Enter no longer activates
	// the row (List.OnActivate), nor does a double click on an
	// editable cell. The field's accessible name is the column's
	// Title, or Strings.EditCell for a column without one. New in 0.3.
	// See EditOnF2 to keep Enter and a double click for the row.
	OnEdit func(row, col int, text string) bool
	// EditOnF2 keeps Enter and a double click for opening the row while
	// OnEdit is set, as in a file manager's details view: they call
	// List.OnActivate, and only F2 and EditCell open the editor. Mark
	// every column but the name ReadOnly to make F2 a rename.
	EditOnF2 bool
	// ScrollSideways lets the columns be wider than the table, which then
	// scrolls sideways, the header with the rows: with the wheel and
	// Shift, a touchpad, a finger or the scroll bar at the bottom.
	// Without it, what does not fit is cut off. The column a cell editor
	// opens on, or that Space clicks, comes into view by itself, and
	// ScrollToColumn shows any other.
	//
	// From the keyboard, Right and Left show the next column past the
	// edge, and with Ctrl (Command on macOS) they go a whole view on. In
	// a TreeTable, where plain Right and Left open and close nodes, only
	// the latter do.
	//
	// Dragging a column's edge past the table's makes the column wider
	// and scrolls along. Columns of Width 0 still share the room the
	// others leave, each at least its MinWidth wide, so give wide data a
	// Width, or a MinWidth it can be read at. Call Relayout after
	// changing ScrollSideways on a table that is showing.
	//
	// Experimental: new in 1.4.
	ScrollSideways bool

	curCol  int // the column last clicked or edited, which Enter edits
	list    *List
	widths  []float64 // computed, logical pixels
	sortCol int
	sortAsc bool
	hover   int // header column under the pointer, -1
	drag    int // column whose right edge is being dragged, -1
	dragX   float64
	dragW   float64
	cursor  window.Cursor
	// order holds the column indexes in reading order; nil is their
	// own order. ord repairs it when Columns changes length.
	order  []int
	press  int     // header column pressed while ReorderColumns, -1
	pressX float64 // where it was pressed
	moving bool    // the press has become a move of column press
	moveX  float64 // the pointer's x during the move
	// starts caches where the columns start, by index, with the end of
	// the last one after them; nil when the widths or the order changed.
	starts []float64
	side   tableSide // scrolling sideways (tablesideways.go)
	// keepsRows says that OnSort tells the list where each row went (TableOf).
	keepsRows bool
	// tree draws the hierarchy in one column of a TreeTable, or is nil.
	tree    tableTree
	cellIDs tableCellIDs // the cells' accessibility IDs
	cells   map[[2]int]*text.Layout
	cellRTL bool // the direction cells was laid out for
	// cellFace is the face cells was laid out with (#219).
	cellFace *text.Face
}

// NewTable returns a table of rows rows.
func NewTable(cols []TableColumn, rows int, cell func(row, col int) string) *Table {
	t := &Table{Columns: cols, Cell: cell}
	t.init()
	t.list = NewList(rows, nil)
	t.list.PaintRow = t.paintRow
	t.list.table = t
	t.Add(t.list)
	return t
}

// init sets the fields whose zero value is not "none".
func (t *Table) init() {
	t.sortCol, t.hover, t.drag, t.press, t.curCol = -1, -1, -1, -1, -1
}

// List returns the rows: use it for the selection, OnSelect, OnActivate,
// Multi, SetCount and scrolling. Its SetCount, InsertRows, RemoveRows
// and RefreshRow redraw the cells they change; after other changes to
// the data call Table.Refresh.
func (t *Table) List() *List { return t.list }

// Refresh redraws the cells after the data changed. The selection and an
// open cell editor stay on their row numbers: if rows changed places,
// see OnSort about the selection, and end an edit first (EndEdit), or it
// commits into whatever its row shows now.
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

// EditCell opens the in-place editor on a cell, as a double click
// does (see OnEdit), and reports whether it opened: not when OnEdit is
// nil, the cell is out of range, its column is hidden or ReadOnly, or
// the table cannot take the keyboard focus. An open edit is committed
// first. Call it from a menu item or to start editing a row just added.
func (t *Table) EditCell(row, col int) bool {
	if !t.editable(col) || t.Disabled() {
		return false
	}
	t.curCol = col
	return t.list.rename.beginCell(t.list, row, col)
}

// EditingCell returns the cell the editor is open on, or -1, -1.
func (t *Table) EditingCell() (row, col int) {
	if e := &t.list.rename; e.field != nil && e.col >= 0 {
		return e.row, e.col
	}
	return -1, -1
}

// EndEdit closes the cell editor, if one is open: with commit set its
// text goes to OnEdit (if changed; a rejected text is dropped), else it
// is dropped.
func (t *Table) EndEdit(commit bool) {
	if _, c := t.EditingCell(); c >= 0 {
		t.list.EndEdit(commit)
	}
}

// editable reports whether the cells of column col can be edited.
func (t *Table) editable(col int) bool {
	return t.OnEdit != nil && t.Cell != nil && col >= 0 && col < len(t.Columns) &&
		!t.Columns[col].Hidden && !t.Columns[col].ReadOnly
}

// editCol returns the column Enter and F2 edit: the one last clicked or
// edited, else the first editable one in shown order, or -1.
func (t *Table) editCol() int {
	if t.editable(t.curCol) {
		return t.curCol
	}
	for _, c := range t.ord() {
		if t.editable(c) {
			return c
		}
	}
	return -1
}

// editName is the accessible name of the editor of column col.
func (t *Table) editName(col int) string {
	if s := t.Columns[col].Title; s != "" {
		return s
	}
	return stringsOf(t).EditCell
}

// editStep commits the open cell edit and opens the next editable cell
// in shown order (the previous for back), wrapping to the next row.
// Past the last cell, or before the first, the edit just ends. A
// rejected text keeps the editor where it is.
func (t *Table) editStep(back bool) {
	l := t.list
	row, col := t.EditingCell()
	if col < 0 {
		return
	}
	if !l.rename.endKeep(l, true, true) {
		return
	}
	if _, c := t.EditingCell(); c >= 0 {
		return // OnEdit opened another cell itself
	}
	if t.editCol() < 0 {
		return // OnEdit took every editable column away
	}
	row = l.rename.row // where the edited row went, if OnEdit moved it
	d := 1
	if back {
		d = -1
	}
	// Walk the columns in shown order (ColumnOrder), not by index.
	o := t.ord()
	n := len(o)
	i := slices.Index(o, col)
	if i < 0 {
		return // the app took the column away
	}
	// One editable column exists, so this ends within n+1 steps of
	// each row it reaches.
	for {
		i += d
		if i >= n {
			i, row = 0, row+1
		} else if i < 0 {
			i, row = n-1, row-1
		}
		if row < 0 || row >= l.count {
			return
		}
		if t.editable(o[i]) {
			t.EditCell(row, o[i])
			return
		}
	}
}

// cellBox returns column col's part of the row rectangle r (list
// coordinates, which are the table's across): where the cell editor goes.
func (t *Table) cellBox(col int, r gfx.Rect) gfx.Rect {
	if !t.shown(col) {
		return gfx.Rect{X: r.X, Y: r.Y, H: r.H}
	}
	c := t.colRect(col, r.H)
	return gfx.Rect{X: c.X, Y: r.Y, W: c.W, H: r.H}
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

// ShowColumn shows or hides column col (TableColumn.Hidden). It does
// nothing for a column out of range.
func (t *Table) ShowColumn(col int, show bool) { t.showColumn(col, show) }

// showColumn is ShowColumn; it reports whether the column changed.
func (t *Table) showColumn(col int, show bool) bool {
	if col < 0 || col >= len(t.Columns) || t.Columns[col].Hidden == !show {
		return false
	}
	t.Columns[col].Hidden = !show
	if !show && t.drag == col {
		t.endDrag()
	}
	if _, c := t.EditingCell(); !show && c == col {
		t.list.EndEdit(false)
	}
	t.cells = nil
	t.Relayout()
	t.Invalidate()
	return true
}

// columnsChanged calls OnColumnsChange, if set.
func (t *Table) columnsChanged() {
	if t.OnColumnsChange != nil {
		t.OnColumnsChange()
	}
}

// shownCount returns how many columns are not hidden.
func (t *Table) shownCount() int {
	n := 0
	for _, c := range t.Columns {
		if !c.Hidden {
			n++
		}
	}
	return n
}

// ColumnMenuItems returns a check item per column, by title, that shows
// or hides it: the menu ColumnMenu opens. Columns without a title are
// left out. The item of the only shown column, and of NoHide columns,
// is disabled. Choosing an item calls OnColumnsChange.
//
// The items may be kept, in a View menu say: choosing one reads the
// column as it is then, and refreshes the check marks and disabled
// state of every item of the same call. A change made another way
// (ShowColumn, the header's own menu) shows in kept items at the next
// choice of one of them; build the items again when the menu opens to
// have it at once.
func (t *Table) ColumnMenuItems() []*MenuItem {
	type colItem struct {
		it  *MenuItem
		col int
		on  bool
	}
	var ents []*colItem
	refresh := func() {
		shown := t.shownCount()
		for _, e := range ents {
			if e.col >= len(t.Columns) {
				e.it.Disabled = true
				continue
			}
			c := t.Columns[e.col]
			e.on = !c.Hidden
			e.it.Disabled = c.NoHide && e.on || e.on && shown <= 1
		}
	}
	var items []*MenuItem
	for _, i := range t.ord() {
		c := t.Columns[i]
		if c.Title == "" {
			continue
		}
		e := &colItem{col: i}
		e.it = &MenuItem{
			Label:   c.Title,
			Checked: &e.on,
			Action: func() {
				if i >= len(t.Columns) {
					return
				}
				c := t.Columns[i]
				if !c.Hidden && (c.NoHide || t.shownCount() <= 1) {
					refresh() // never hide a NoHide or the last shown column
					return
				}
				if t.showColumn(i, c.Hidden) {
					t.columnsChanged()
				}
				refresh()
			},
		}
		ents = append(ents, e)
		items = append(items, e.it)
	}
	refresh()
	return items
}

// ColumnOrder returns the column indexes in the order the columns are
// shown, in reading order, hidden columns included: [0 1 2] until a
// column is moved.
func (t *Table) ColumnOrder() []int { return slices.Clone(t.ord()) }

// SetColumnOrder shows the columns in order, which lists every column
// index once, in reading order, as ColumnOrder returns it. It ignores
// an order that does not, and does not call OnColumnsChange.
func (t *Table) SetColumnOrder(order []int) {
	if !isColumnOrder(order, len(t.Columns)) {
		return
	}
	t.setOrder(slices.Clone(order))
}

// MoveColumn moves column col to position pos of ColumnOrder, counting
// hidden columns; pos is clamped to the first or last position. It does
// nothing for a column out of range, and does not call OnColumnsChange.
func (t *Table) MoveColumn(col, pos int) {
	if col < 0 || col >= len(t.Columns) {
		return
	}
	o := slices.DeleteFunc(slices.Clone(t.ord()), func(k int) bool { return k == col })
	t.setOrder(slices.Insert(o, max(0, min(pos, len(o))), col))
}

func (t *Table) setOrder(o []int) {
	if slices.Equal(o, t.ord()) {
		return
	}
	t.order = o
	t.starts = nil
	t.cells = nil
	t.Relayout()
	t.Invalidate()
}

// isColumnOrder reports whether o lists each of 0 to n-1 once.
func isColumnOrder(o []int, n int) bool {
	if len(o) != n {
		return false
	}
	seen := make([]bool, n)
	for _, k := range o {
		if k < 0 || k >= n || seen[k] {
			return false
		}
		seen[k] = true
	}
	return true
}

// ord returns the column indexes in reading order. After the app
// changed the number of columns, the order is repaired: indexes past
// the last column are dropped and new columns go at the end.
func (t *Table) ord() []int {
	n := len(t.Columns)
	if len(t.order) == n {
		return t.order // always a permutation: see the repair below
	}
	seen := make([]bool, n)
	o := make([]int, 0, n)
	for _, k := range t.order {
		if k < n && !seen[k] {
			seen[k] = true
			o = append(o, k)
		}
	}
	for k := range n {
		if !seen[k] {
			o = append(o, k)
		}
	}
	t.order = o
	t.starts = nil
	return o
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
	t.starts = nil
	fixed, flex := 0.0, 0
	for i, c := range t.Columns {
		if c.Hidden {
			continue
		}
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
	if t.ScrollSideways {
		share = t.fairShare(max(0, w-fixed), flex)
	}
	for i, c := range t.Columns {
		if c.Width <= 0 && !c.Hidden {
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
	t.syncSide()
	t.list.SetRect(gfx.Rect{Y: h, W: t.rect.W, H: max(0, t.rect.H-h)})
}

// placeColumns gives the columns their widths for the table's own, and
// drops the cell layouts if one changed.
func (t *Table) placeColumns() {
	old := slices.Clone(t.widths)
	t.layoutColumns(t.rect.W - 2)
	if !slices.Equal(old, t.widths) {
		t.cells = nil
	}
}

// colX returns the start edge of column i as laid out left to right, in
// table coordinates, less what the table is scrolled sideways; colRect
// and mirror place it on screen. The columns before it in ColumnOrder
// come first. For -1 it is the end of the last column.
func (t *Table) colX(i int) float64 {
	o := t.ord()
	n := len(t.Columns)
	if t.starts == nil {
		t.starts = make([]float64, n+1)
		x := 1.0
		for _, k := range o {
			t.starts[k] = x
			if k < len(t.widths) {
				x += t.widths[k]
			}
		}
		t.starts[n] = x
	}
	if i < 0 || i >= n {
		i = n
	}
	return t.starts[i] - t.sideways()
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
	x := t.colX(i) + t.widths[i]
	if t.rtl() {
		return t.rect.W - x
	}
	return x
}

// shown reports whether column i is laid out and not hidden.
func (t *Table) shown(i int) bool {
	return i < len(t.widths) && i < len(t.Columns) && !t.Columns[i].Hidden
}

// edgeAt returns the column whose end edge is near x, or -1. Hidden
// columns have no edge.
func (t *Table) edgeAt(x float64) int {
	for i := range t.widths {
		if t.shown(i) && math.Abs(t.endX(i)-x) <= 4 {
			return i
		}
	}
	return -1
}

// colAt returns the column at x, or -1.
func (t *Table) colAt(x float64) int {
	for i := range t.widths {
		if c := t.colRect(i, 1); t.shown(i) && x >= c.X && x < c.X+c.W {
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
	view := p.view()
	if !touches(view, hdr, 1) {
		return // the rows are the list's
	}
	p.FillRound(hdr, th.Radius, th.Surface)
	p.Fill(gfx.Rect{Y: h / 2, W: t.rect.W, H: h / 2}, th.Surface)
	p.Save()
	p.Clip(hdr)
	defer p.Restore()
	face := th.Font(TypeLabel)
	last := -1 // the last shown column, which has no divider after it
	for _, i := range t.ord() {
		if t.shown(i) {
			last = i
		}
	}
	for _, i := range t.ord() {
		if !t.shown(i) || t.outOfView(i) {
			continue
		}
		c := t.Columns[i]
		// Laid out left to right, then mirrored right to left.
		x, w := t.colX(i), t.widths[i]
		if !touches(view, t.mirror(gfx.Rect{X: x, W: w, H: h}), overflowMargin) {
			continue
		}
		if t.moving && i == t.press {
			p.Fill(t.mirror(gfx.Rect{X: x, W: w, H: h}), th.ControlPress)
		} else if i == t.hover && (t.OnSort != nil || t.ReorderColumns) && t.drag < 0 && !t.moving {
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
		if i != last {
			p.Fill(t.mirror(gfx.Rect{X: x + w - 1, Y: 6, W: 1, H: h - 12}), th.Border)
		}
	}
	p.Fill(gfx.Rect{Y: h - 1, W: t.rect.W, H: 1}, th.Border)
	if t.moving {
		// Where the column would land.
		x := t.colX(-1) // past the last column
		if b := t.dropBefore(); b >= 0 {
			x = t.colX(b)
		}
		p.Fill(t.mirror(gfx.Rect{X: x - 1, W: 2, H: h}), th.Accent)
	}
}

// paintRow draws a row's cells (the list's PaintRow).
func (t *Table) paintRow(p *Painter, i int, r gfx.Rect, st RowState) {
	th := p.Theme
	face := th.Body()
	col := th.Text
	if st.Selected {
		col = th.SelectionText
	}
	view := p.view()
	for _, c := range t.ord() {
		if !t.shown(c) || t.outOfView(c) {
			continue
		}
		column := t.Columns[c]
		x, w := t.colX(c), t.widths[c]
		if !touches(view, t.mirror(gfx.Rect{X: x, Y: r.Y, W: w, H: r.H}), 1) {
			continue // a cell is clipped to its box
		}
		if t.tree != nil && c == t.tree.column() {
			cr := t.mirror(gfx.Rect{X: x, Y: r.Y, W: w, H: r.H})
			p.Save()
			p.Clip(cr)
			t.tree.paintNode(p, i, cr, st)
			p.Restore()
			continue
		}
		if t.PaintCell != nil && t.Cell != nil {
			p.Save()
			p.Clip(t.mirror(gfx.Rect{X: x, Y: r.Y, W: w, H: r.H}))
			box := t.mirror(gfx.Rect{X: x + th.Padding, W: max(1, w-2*th.Padding)})
			done := t.PaintCell(p, TableCell{
				Row: i, Col: c, Text: t.Cell(i, c),
				Rect:  gfx.Rect{X: box.X, Y: r.Y, W: box.W, H: r.H},
				State: st, Color: col,
				Align: t.visualAlign(column.Align),
			})
			p.Restore()
			if done {
				continue
			}
		}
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
	if t.moving {
		return window.CursorMove
	}
	return t.cursor
}

// Event handles an input event for the Table and reports whether it used it (Widget).
func (t *Table) Event(e Event) bool {
	if ke, ok := e.(*KeyEvent); ok {
		return t.keyEvent(ke) || t.sideKey(ke)
	}
	pe, ok := e.(*PointerEvent)
	if !ok {
		return false
	}
	h := t.headerH()
	switch pe.Kind {
	case PointerScroll:
		return pe.Pos.Y < h && t.sideWheel(pe)
	case PointerMove, PointerEnter:
		if t.drag >= len(t.Columns) {
			// The app took the column away during the resize (#199).
			t.endDrag()
		}
		if t.press >= len(t.Columns) {
			t.endPress() // the app took the column away
		}
		if t.press >= 0 {
			slop := 4.0
			if r := t.Root(); r != nil && r.touch.emu {
				slop = touchSlop // a finger jitters more
			}
			if !t.moving && math.Abs(pe.Pos.X-t.pressX) > slop {
				t.moving = true
				if r := t.Root(); r != nil {
					r.updateCursor()
				}
			}
			if t.moving && pe.Pos.X != t.moveX {
				t.moveX = pe.Pos.X
				t.Invalidate()
			}
			if t.moving {
				t.sideDrag(pe.Pos.X)
			}
			return true
		}
		if t.drag >= 0 && t.ScrollSideways {
			t.sideDrag(pe.Pos.X)
			t.resizeSideways()
			return true
		}
		if t.drag >= 0 {
			d := pe.Pos.X - t.dragX
			if t.rtl() {
				d = -d // the end edge is the left one
			}
			// The dragged edge stays in a table that does not
			// scroll sideways, to be dragged back (and with it the
			// columns it pushed out). A column that reaches past the
			// table already can only get narrower.
			room := t.rect.W - 1 - t.colX(t.drag)
			w := max(t.Columns[t.drag].minW(), min(t.dragW+d, max(t.dragW, room)))
			if w != t.Columns[t.drag].Width {
				t.Columns[t.drag].Width = w
				t.Relayout()
				t.columnsChanged()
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
		if pe.Pos.Y < h && pe.Button == window.ButtonRight && t.ColumnMenu {
			if r := t.Root(); r != nil && !t.Disabled() {
				if items := t.ColumnMenuItems(); len(items) > 0 {
					wr := t.WindowRect()
					r.popupMenu(t, items, gfx.Rect{X: wr.X + pe.Pos.X, Y: wr.Y + pe.Pos.Y}, window.PopupBelow, nil)
				}
			}
			return true
		}
		if pe.Pos.Y >= h || pe.Button != window.ButtonLeft {
			return false
		}
		// The widths are those of the last layout; Columns may have
		// become shorter since (#199).
		if i := t.edgeAt(pe.Pos.X); i >= 0 && i < len(t.Columns) {
			t.drag, t.dragX, t.dragW = i, pe.Pos.X, t.widths[i]
			t.pressSide(pe.Pos.X)
			// Columns before it keep their widths while it changes;
			// hidden ones keep the width they come back at.
			for _, k := range t.ord() {
				if k == i {
					break
				}
				if !t.Columns[k].Hidden && k < len(t.widths) {
					t.Columns[k].Width = t.widths[k]
				}
			}
			return true
		}
		c := t.colAt(pe.Pos.X)
		if c < 0 || c >= len(t.Columns) {
			return true
		}
		if t.ReorderColumns && !t.Disabled() {
			// Sorts on release, unless the press becomes a move.
			t.press, t.pressX, t.moving = c, pe.Pos.X, false
			t.pressSide(pe.Pos.X)
			return true
		}
		t.sortBy(c)
		return true
	case PointerUp, PointerCancel:
		if t.press >= 0 {
			c, moving := t.press, t.moving
			before := t.dropBefore()
			t.endPress()
			switch {
			case pe.Kind == PointerCancel || c >= len(t.Columns):
			case moving:
				t.moveBefore(c, before)
			case t.colAt(pe.Pos.X) == c && pe.Pos.Y >= 0 && pe.Pos.Y < h:
				t.sortBy(c)
			}
			return true
		}
		if t.drag >= 0 {
			t.endDrag()
			return true
		}
		return pe.Pos.Y < h
	}
	return false
}

// sortBy sorts by column c as a click on its header does: ascending,
// or the other way if it is already the sort column.
func (t *Table) sortBy(c int) {
	if t.OnSort == nil {
		return
	}
	asc := c != t.sortCol || !t.sortAsc
	t.sortCol, t.sortAsc = c, asc
	t.Invalidate()
	if l := t.list; t.tree == nil && !t.keepsRows {
		// OnSort reorders the rows unseen: a waiting drop can't follow
		// its row (a TreeTable's follows its node, a TableOf's its item).
		l.forgetDrop(l.count)
	}
	t.OnSort(c, asc)
}

// endPress ends a press on a header of a ReorderColumns table.
func (t *Table) endPress() {
	if t.moving {
		t.Invalidate()
	}
	t.press, t.moving = -1, false
	t.stopSide()
	if r := t.Root(); r != nil {
		r.updateCursor()
	}
}

// dropBefore returns the shown column that the column being moved would
// be put before if dropped at moveX, or -1 for after the last one.
func (t *Table) dropBefore() int {
	x := t.moveX
	if t.rtl() {
		x = t.rect.W - x // laid out left to right
	}
	for _, k := range t.ord() {
		if t.shown(k) && x < t.colX(k)+t.widths[k]/2 {
			return k
		}
	}
	return -1
}

// moveBefore moves column col before column before (-1: to the end) and
// calls OnColumnsChange if that changed the order.
func (t *Table) moveBefore(col, before int) {
	if col == before {
		return
	}
	o := slices.DeleteFunc(slices.Clone(t.ord()), func(k int) bool { return k == col })
	pos := len(o)
	if before >= 0 {
		pos = slices.Index(o, before)
	}
	if pos < 0 {
		return
	}
	o = slices.Insert(o, pos, col)
	if slices.Equal(o, t.ord()) {
		return
	}
	t.setOrder(o)
	t.columnsChanged()
}

// rowText joins a row's cells for assistive technologies, in the order
// the columns are shown.
func (t *Table) rowText(i int) string {
	if t.Cell == nil {
		return ""
	}
	parts := make([]string, 0, len(t.Columns))
	for _, c := range t.ord() {
		if !t.Columns[c].Hidden {
			parts = append(parts, t.Cell(i, c))
		}
	}
	return strings.Join(parts, ", ")
}

// keyEvent handles a key the rows did not use: Space clicks the cursor
// row's cell in the first shown Clickable column, unless a type-ahead
// search is under way.
func (t *Table) keyEvent(e *KeyEvent) bool {
	l := t.list
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	if t.OnCellClick == nil || !e.Pressed || e.Key != window.KeySpace || m != 0 || l.typingAhead() || l.cursor < 0 || l.cursor >= l.count || t.Disabled() {
		return false
	}
	for _, i := range t.ord() {
		if c := t.Columns[i]; !c.Hidden && c.Clickable {
			t.ScrollToColumn(i)
			t.OnCellClick(l.cursor, i)
			return true
		}
	}
	return false
}

// cellClick calls OnCellClick for the cell of row at x (list
// coordinates, which are the table's across), if its column is
// Clickable: the list calls it for a plain left click on a row.
func (t *Table) cellClick(row int, x float64) {
	if c := t.colAt(x); t.OnCellClick != nil && c >= 0 && c < len(t.Columns) && t.Columns[c].Clickable {
		t.OnCellClick(row, c)
	}
}
