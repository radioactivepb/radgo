package widget

import (
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/text"
	"git.radon.win/radon/radui-go/v2/window"
)

// tableCellsTable returns a table of rows rows over Name (flexible),
// Size (80) and Kind (100), whose cells read "r<row>c<col>".
func tableCellsTable(rows int) *Table {
	return NewTable([]TableColumn{{Title: "Name"}, {Title: "Size", Width: 80}, {Title: "Kind", Width: 100}}, rows,
		func(r, c int) string { return "r" + string(rune('0'+r)) + "c" + string(rune('0'+c)) })
}

// tableCellsRightClick right-clicks at x, y (window coordinates).
func tableCellsRightClick(r *Root, x, y float64) {
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: false, X: x, Y: y})
}

func TestTableHiddenColumns(t *testing.T) {
	tb := tableCellsTable(3)
	var sorts []int
	tb.OnSort = func(col int, _ bool) { sorts = append(sorts, col) }
	r, _ := newTestRoot(t, 400, 300, tb)
	r.Frame()
	tb.ShowColumn(1, false)
	r.Frame()
	if tb.widths[1] != 0 || tb.widths[2] != 100 || math.Abs(tb.widths[0]-(398-100)) > 0.01 {
		t.Fatalf("widths with Size hidden %v", tb.widths)
	}
	if tb.Columns[1].Width != 80 {
		t.Errorf("hiding Size changed its Width to %v", tb.Columns[1].Width)
	}
	// The header of Kind now starts where Size did; a click there sorts
	// Kind, by its own index.
	h := tb.headerH()
	click(r, tb.colX(2)+20, h/2)
	if len(sorts) != 1 || sorts[0] != 2 {
		t.Errorf("sorted %v, want [2]", sorts)
	}
	tree := r.AccessTree("t")
	if findNode(tree, a11y.RoleColumnHeader, "Size") != nil {
		t.Error("a hidden column has a header node")
	}
	if findNode(tree, a11y.RoleTableRow, "r0c0, r0c2") == nil {
		t.Error("row text includes a hidden column")
	}
	// Dragging Kind's edge fixes the columns before it, but leaves the
	// hidden one at the width it comes back at.
	edge := tb.endX(2)
	down(r, edge, h/2)
	move(r, edge-20, h/2)
	up(r, edge-20, h/2)
	r.Frame()
	if tb.Columns[1].Width != 80 || tb.Columns[2].Width != 80 {
		t.Errorf("after drag: Size %v (hidden), Kind %v", tb.Columns[1].Width, tb.Columns[2].Width)
	}
	if tb.edgeAt(tb.colX(1)) == 1 {
		t.Error("a hidden column has an edge to drag")
	}
	tb.ShowColumn(1, true)
	r.Frame()
	if tb.widths[1] != 80 {
		t.Errorf("Size shown again at %v, want 80", tb.widths[1])
	}
	tb.ShowColumn(9, false) // out of range: nothing
	tb.ShowColumn(-1, true)
	// A hidden first column's edge sits at the table's start, where a
	// press must reach the next column's header, not resize it.
	tb.ShowColumn(0, false)
	r.Frame()
	sorts = nil
	w0 := tb.Columns[0].Width
	if e := tb.edgeAt(tb.endX(0)); e == 0 {
		t.Error("a hidden first column has an edge to drag")
	}
	click(r, tb.endX(0)+1, h/2)
	if len(sorts) != 1 || sorts[0] != 1 || tb.Columns[0].Width != w0 {
		t.Errorf("press near x=1 with the first column hidden: sorted %v, first Width %v", sorts, tb.Columns[0].Width)
	}
}

func TestTableColumnMenu(t *testing.T) {
	tb := tableCellsTable(3)
	tb.Columns[0].NoHide = true
	tb.Columns = append(tb.Columns, TableColumn{Width: 30}) // untitled: not in the menu
	r, _ := newTestRoot(t, 400, 300, tb)
	r.Frame()
	h := tb.headerH()
	// Off by default: a right click on the header opens the table's own
	// context menu, if any.
	tb.ContextMenu = func() []*MenuItem { return []*MenuItem{{Label: "Open"}} }
	tableCellsRightClick(r, 50, h/2)
	r.Layout()
	if m, ok := r.Focus().(*menu); !ok || m.items[0].Label != "Open" {
		t.Fatalf("header right click without ColumnMenu: focus %T", r.Focus())
	}
	press(r, window.KeyEscape, 0)
	tb.ColumnMenu = true
	tableCellsRightClick(r, 50, h/2)
	r.Layout()
	m, ok := r.Focus().(*menu)
	if !ok {
		t.Fatalf("no column menu: focus %T", r.Focus())
	}
	var labels []string
	for _, it := range m.items {
		labels = append(labels, it.Label)
	}
	if strings.Join(labels, ",") != "Name,Size,Kind" {
		t.Errorf("menu items %v", labels)
	}
	press(r, window.KeyEscape, 0)
	items := tb.ColumnMenuItems()
	if !items[0].Disabled || items[1].Disabled || !*items[1].Checked {
		t.Errorf("Name disabled %v, Size disabled %v checked %v", items[0].Disabled, items[1].Disabled, *items[1].Checked)
	}
	items[1].Action()
	if !tb.Columns[1].Hidden {
		t.Fatal("unchecking Size did not hide it")
	}
	if items = tb.ColumnMenuItems(); *items[1].Checked {
		t.Error("hidden Size is checked")
	}
	items[2].Action() // Kind
	tb.Columns[0].NoHide = false
	tb.Columns[3].Hidden = true
	items = tb.ColumnMenuItems()
	if !items[0].Disabled {
		t.Error("the last shown column can be hidden")
	}
	items[1].Action() // Size back
	if tb.Columns[1].Hidden || tb.ColumnMenuItems()[0].Disabled {
		t.Error("showing Size again")
	}
}

func TestTableCellPaintAndClick(t *testing.T) {
	tb := tableCellsTable(3)
	var painted []TableCell
	var clicked []int
	tb.PaintCell = func(p *Painter, c TableCell) bool {
		if c.Col != 1 {
			return false // the usual text
		}
		painted = append(painted, c)
		return true
	}
	tb.OnCellClick = func(row, col int) {
		if col != 1 {
			t.Errorf("clicked column %d", col)
		}
		clicked = append(clicked, row)
	}
	tb.Columns[1].Clickable = true
	tb.Columns[1].Align = text.AlignEnd
	r, _ := newTestRoot(t, 400, 300, tb)
	r.Frame()
	if len(painted) != 3 {
		t.Fatalf("Paint called %d times, want 3", len(painted))
	}
	pad := r.theme.Padding
	if c := painted[1]; c.Row != 1 || c.Col != 1 || c.Text != "r1c1" || c.Align != text.AlignEnd ||
		math.Abs(c.Rect.X-(tb.colX(1)+pad)) > 0.01 || math.Abs(c.Rect.W-(80-2*pad)) > 0.01 {
		t.Errorf("painted %+v", c)
	}
	h := tb.headerH()
	click(r, tb.colX(1)+10, h+painted[2].Rect.Y+5) // row 2, Size
	click(r, 20, h+5)                              // row 0, Name: not Clickable
	if len(clicked) != 1 || clicked[0] != 2 {
		t.Errorf("clicked %v, want [2]", clicked)
	}
	if tb.List().SelectedIndex() != 0 {
		t.Errorf("selected %d", tb.List().SelectedIndex())
	}
	// Ctrl+click selects; it does not click the cell.
	x, y := tb.colX(1)+10, h+painted[1].Rect.Y+5
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y, Mods: window.ModCtrl})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y, Mods: window.ModCtrl})
	if len(clicked) != 1 {
		t.Errorf("a modified click clicked the cell: %v", clicked)
	}
	// Space clicks the cursor row's cell.
	press(r, window.KeySpace, 0)
	if len(clicked) != 2 || clicked[1] != tb.List().cursor {
		t.Errorf("Space: clicked %v, cursor %d", clicked, tb.List().cursor)
	}
	// Not while a type-ahead search is under way.
	tb.List().rename.ahead, tb.List().rename.aheadAt = "r", r.now()
	press(r, window.KeySpace, 0)
	if len(clicked) != 2 {
		t.Errorf("Space during type-ahead clicked: %v", clicked)
	}
	tb.List().rename.ahead = ""
	// A hidden column is neither painted nor clicked by Space.
	tb.ShowColumn(1, false)
	painted = nil
	r.Frame()
	press(r, window.KeySpace, 0)
	if len(painted) != 0 || len(clicked) != 2 {
		t.Errorf("hidden column: painted %d, clicked %v", len(painted), clicked)
	}
}

// TestTableCellPainters draws each of TableCell's Paint methods, left
// to right and right to left, selected and not, at sizes down to
// nothing.
func TestTableCellPainters(t *testing.T) {
	vals := []float64{0, 0.5, 1, 2, -1, math.NaN(), math.Inf(1)}
	for _, rtl := range []bool{false, true} {
		cols := []TableColumn{
			{Title: "Name"},
			{Title: "Done", Width: 50, Align: text.AlignCenter, Clickable: true},
			{Title: "Progress", Width: 90},
			{Title: "State", Width: 90, Align: text.AlignEnd},
			{Title: "Nil", Width: 40},
		}
		tb := NewTable(cols, 12, func(r, c int) string {
			if r == 3 {
				return ""
			}
			return "a rather long cell text"
		})
		tb.PaintCell = func(p *Painter, c TableCell) bool {
			switch c.Col {
			case 0:
				var ic Icon
				if c.Row%2 == 0 {
					ic = searchIcon
				}
				c.PaintIcon(p, ic)
			case 1:
				c.PaintCheck(p, CheckState(c.Row%3))
			case 2:
				c.PaintProgress(p, vals[c.Row%len(vals)])
			case 3:
				c.PaintBadge(p, BadgeKind(c.Row%5))
			default:
				return false
			}
			return true
		}
		if rtl {
			tb.SetDirection(DirRTL)
		}
		r, host := newTestRoot(t, 600, 400, tb)
		tb.List().Select(1)
		r.Frame()
		for _, w := range []int{60, 1} {
			host.w = w
			r.Handle(window.ResizeEvent{Width: w, Height: 400})
			r.Frame()
		}
		snapshot(t, r, "tablecells")
	}
}

// TestTableOnColumnsChange checks that the user's column changes (the
// column menu, dragging a header edge) call OnColumnsChange after
// Columns holds them, and the program's ShowColumn does not.
func TestTableOnColumnsChange(t *testing.T) {
	tb := tableCellsTable(3)
	var calls int
	var hidden []bool
	tb.OnColumnsChange = func() {
		calls++
		hidden = append(hidden, tb.Columns[1].Hidden)
	}
	r, _ := newTestRoot(t, 400, 300, tb)
	r.Frame()
	tb.ShowColumn(1, false)
	tb.ShowColumn(1, true)
	if calls != 0 {
		t.Fatalf("ShowColumn called OnColumnsChange %d times", calls)
	}
	items := tb.ColumnMenuItems()
	items[1].Action() // hide Size
	if calls != 1 || !hidden[0] {
		t.Fatalf("menu hide: %d calls, Hidden seen %v", calls, hidden)
	}
	items[1].Action() // the kept item reads the column: Size is shown again (#297)
	if calls != 2 || hidden[1] {
		t.Fatalf("menu show: %d calls, Hidden seen %v", calls, hidden)
	}
	tb.ShowColumn(0, false)
	tb.ShowColumn(2, false)
	items[1].Action() // the last shown column: refused, nothing changes
	if calls != 2 || tb.Columns[1].Hidden {
		t.Errorf("an item that changes nothing called OnColumnsChange (%d calls), Hidden %v", calls, tb.Columns[1].Hidden)
	}
	tb.ShowColumn(0, true)
	tb.ShowColumn(2, true)
	r.Frame()
	h := tb.headerH()
	edge := tb.endX(2)
	var widths []float64
	tb.OnColumnsChange = func() { widths = append(widths, tb.Columns[2].Width) }
	down(r, edge, h/2)
	if len(widths) != 0 {
		t.Errorf("pressing a header edge called OnColumnsChange")
	}
	move(r, edge-20, h/2)
	up(r, edge-20, h/2)
	if len(widths) != 1 || widths[0] != 80 {
		t.Errorf("drag: widths seen %v, want [80]", widths)
	}
}

// TestColumnMenuItemsKept: items kept in a menu (a View menu) follow
// the columns: check marks, showing a hidden column again, and never
// hiding the last shown column (#297).
func TestColumnMenuItemsKept(t *testing.T) {
	tb := NewTable([]TableColumn{{Title: "Name"}, {Title: "Size"}, {Title: "Date"}}, 0, func(r, c int) string { return "" })
	items := tb.ColumnMenuItems() // kept in a View menu, as the doc suggests
	items[1].Action()
	if *items[1].Checked {
		t.Errorf("item still checked after hiding its column")
	}
	items[1].Action() // picked again to show the column
	if tb.Columns[1].Hidden {
		t.Errorf("second click on the kept item did not show the column again")
	}
	tb.ShowColumn(1, true)
	items = tb.ColumnMenuItems()
	items[0].Action()
	items[1].Action()
	if !items[2].Disabled {
		t.Errorf("item of the last shown column not disabled")
	}
	items[2].Action()
	if tb.shownCount() == 0 {
		t.Errorf("kept items hid every column")
	}
}
