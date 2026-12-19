package widget

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

// treeTableDrag drags from x0 to x1 at height y (window coordinates).
func treeTableDrag(r *Root, x0, x1, y float64) {
	move(r, x0, y)
	down(r, x0, y)
	move(r, x0+(x1-x0)/2, y)
	move(r, x1, y)
	up(r, x1, y)
}

// treeTableColMid returns the middle of column i's header on screen.
func treeTableColMid(tb *Table, i int) float64 {
	c := tb.colRect(i, 1)
	return c.X + c.W/2
}

func TestTableReorderColumnsDrag(t *testing.T) {
	tb := tableCellsTable(3)
	tb.ReorderColumns = true
	var sorts []int
	var orders [][]int
	tb.OnSort = func(col int, _ bool) { sorts = append(sorts, col) }
	tb.OnColumnsChange = func() { orders = append(orders, tb.ColumnOrder()) }
	r, _ := newTestRoot(t, 400, 300, tb)
	r.Frame()
	h := tb.headerH()

	// Name dragged past the middle of Kind lands at the end.
	treeTableDrag(r, treeTableColMid(tb, 0), treeTableColMid(tb, 2)+20, h/2)
	r.Frame()
	if want := []int{1, 2, 0}; !slices.Equal(tb.ColumnOrder(), want) || len(orders) != 1 || !slices.Equal(orders[0], want) {
		t.Fatalf("order %v, OnColumnsChange orders %v; want %v once", tb.ColumnOrder(), orders, want)
	}
	if len(sorts) != 0 {
		t.Errorf("a move sorted %v", sorts)
	}
	if !(tb.colX(1) < tb.colX(2) && tb.colX(2) < tb.colX(0)) {
		t.Errorf("columns at %v %v %v", tb.colX(0), tb.colX(1), tb.colX(2))
	}
	// Widths stay with their columns; the flexible Name takes the rest.
	if tb.widths[1] != 80 || tb.widths[2] != 100 {
		t.Errorf("widths %v", tb.widths)
	}
	// Cells follow: the row reads in the shown order, Cell by index.
	tree := r.AccessTree("t")
	if findNode(tree, a11y.RoleTableRow, "r0c1, r0c2, r0c0") == nil {
		t.Errorf("row text not in shown order\n%s", dump(tree))
	}
	tn := find(tree, a11y.RoleTable, "")
	var titles []string
	for _, id := range tn.Children {
		if c := tree.Nodes[id]; c.Role == a11y.RoleColumnHeader {
			titles = append(titles, c.Name)
		}
	}
	if want := []string{"Size", "Kind", "Name"}; !slices.Equal(titles, want) {
		t.Errorf("header nodes %v, want %v", titles, want)
	}

	// A click without a move sorts, by the column's own index.
	click(r, treeTableColMid(tb, 2), h/2)
	if !slices.Equal(sorts, []int{2}) {
		t.Errorf("click sorted %v, want [2]", sorts)
	}
	// A small wobble is still a click.
	x := treeTableColMid(tb, 1)
	treeTableDrag(r, x, x+3, h/2)
	if !slices.Equal(sorts, []int{2, 1}) || len(orders) != 1 {
		t.Errorf("wobble: sorts %v, orders %v", sorts, orders)
	}
	// Dropping a column where it is changes nothing.
	treeTableDrag(r, treeTableColMid(tb, 1), treeTableColMid(tb, 1)+10, h/2)
	if len(orders) != 1 {
		t.Errorf("a drop in place reported %v", orders)
	}
	// Cancel drops the move.
	x = treeTableColMid(tb, 0)
	down(r, x, h/2)
	move(r, 5, h/2)
	snapshot(t, r, "table-column-move")
	tb.Event(&PointerEvent{Kind: PointerCancel, Pos: gfx.Point{X: 5, Y: h / 2}})
	if len(orders) != 1 || tb.moving || tb.press >= 0 {
		t.Errorf("cancel: orders %v, moving %v, press %d", orders, tb.moving, tb.press)
	}
	// Hidden columns are skipped as drop places and kept in the order.
	tb.ShowColumn(2, false)
	r.Frame()
	treeTableDrag(r, treeTableColMid(tb, 0), 2, h/2)
	if want := []int{0, 1, 2}; !slices.Equal(tb.ColumnOrder(), want) {
		t.Errorf("order with Kind hidden %v, want %v", tb.ColumnOrder(), want)
	}
	// The app may take columns away during a press.
	down(r, treeTableColMid(tb, 1), h/2)
	tb.Columns = tb.Columns[:1]
	tb.Relayout()
	move(r, 300, h/2)
	up(r, 300, h/2)
	r.Frame()
	if !slices.Equal(tb.ColumnOrder(), []int{0}) {
		t.Errorf("order after columns went %v", tb.ColumnOrder())
	}
}

func TestTableReorderColumnsOff(t *testing.T) {
	tb := tableCellsTable(3)
	var sorts []int
	tb.OnSort = func(col int, _ bool) { sorts = append(sorts, col) }
	r, _ := newTestRoot(t, 400, 300, tb)
	r.Frame()
	h := tb.headerH()
	treeTableDrag(r, treeTableColMid(tb, 0), treeTableColMid(tb, 2), h/2)
	if !slices.Equal(tb.ColumnOrder(), []int{0, 1, 2}) || !slices.Equal(sorts, []int{0}) {
		t.Errorf("without ReorderColumns: order %v, sorts %v (sorts on press)", tb.ColumnOrder(), sorts)
	}
}

func TestTableReorderColumnsRTL(t *testing.T) {
	r, _, tb := newRTLTable(t)
	tb.ReorderColumns = true
	r.SetDirection(DirRTL)
	r.Layout()
	r.Frame()
	h := tb.headerH()
	org := tb.WindowRect()
	// Name is the rightmost; dropping it at the far left puts it last.
	treeTableDrag(r, org.X+treeTableColMid(tb, 0), org.X+2, org.Y+h/2)
	if want := []int{1, 2, 0}; !slices.Equal(tb.ColumnOrder(), want) {
		t.Fatalf("rtl order %v, want %v", tb.ColumnOrder(), want)
	}
	if c0, c1 := tb.colRect(0, h), tb.colRect(1, h); !(c0.X < c1.X) {
		t.Errorf("rtl: moved Name at %v, Size at %v", c0.X, c1.X)
	}
	tt := treeTableNew()
	tt.Tree().Checkable = true
	tt.Tree().SetExpanded(0, true)
	tt.MoveColumn(0, 1)
	r2, _ := newTestRoot(t, 500, 300, tt)
	r2.SetDirection(DirRTL)
	r2.Layout()
	snapshot(t, r2, "treetable-rtl")
}

func TestTableColumnOrderAPI(t *testing.T) {
	tb := tableCellsTable(2)
	r, _ := newTestRoot(t, 400, 300, tb)
	r.Frame()
	for _, bad := range [][]int{nil, {0, 1}, {0, 0, 1}, {0, 1, 3}, {-1, 0, 1}} {
		tb.SetColumnOrder(bad)
		if !slices.Equal(tb.ColumnOrder(), []int{0, 1, 2}) {
			t.Fatalf("SetColumnOrder(%v) took it: %v", bad, tb.ColumnOrder())
		}
	}
	o := []int{2, 0, 1}
	tb.SetColumnOrder(o)
	o[0] = 9 // the table keeps its own copy
	got := tb.ColumnOrder()
	got[1] = 9 // and hands out copies
	if !slices.Equal(tb.ColumnOrder(), []int{2, 0, 1}) {
		t.Fatalf("order %v", tb.ColumnOrder())
	}
	tb.MoveColumn(2, 99)
	if !slices.Equal(tb.ColumnOrder(), []int{0, 1, 2}) {
		t.Errorf("MoveColumn(2, 99) = %v", tb.ColumnOrder())
	}
	tb.MoveColumn(1, -5)
	if !slices.Equal(tb.ColumnOrder(), []int{1, 0, 2}) {
		t.Errorf("MoveColumn(1, -5) = %v", tb.ColumnOrder())
	}
	tb.MoveColumn(7, 0)
	tb.MoveColumn(-1, 0)
	if !slices.Equal(tb.ColumnOrder(), []int{1, 0, 2}) {
		t.Errorf("out of range MoveColumn changed %v", tb.ColumnOrder())
	}
	// The column menu lists columns as shown.
	var labels []string
	for _, it := range tb.ColumnMenuItems() {
		labels = append(labels, it.Label)
	}
	if want := []string{"Size", "Name", "Kind"}; !slices.Equal(labels, want) {
		t.Errorf("menu %v, want %v", labels, want)
	}
	// Space clicks the first shown Clickable column in shown order.
	tb.Columns[0].Clickable, tb.Columns[2].Clickable = true, true
	tb.MoveColumn(2, 0)
	var clicked []int
	tb.OnCellClick = func(_, c int) { clicked = append(clicked, c) }
	tb.Focus()
	press(r, window.KeySpace, 0)
	if !slices.Equal(clicked, []int{2}) {
		t.Errorf("Space clicked %v, want [2]", clicked)
	}
	// More columns go at the end; fewer drop out.
	tb.Columns = append(tb.Columns, TableColumn{Title: "New"})
	if want := []int{2, 1, 0, 3}; !slices.Equal(tb.ColumnOrder(), want) {
		t.Errorf("grown order %v, want %v", tb.ColumnOrder(), want)
	}
	tb.Columns = tb.Columns[:2]
	if want := []int{1, 0}; !slices.Equal(tb.ColumnOrder(), want) {
		t.Errorf("shrunk order %v, want %v", tb.ColumnOrder(), want)
	}
	r.Layout()
	r.Frame()
}

func TestStateKeeperTableOrder(t *testing.T) {
	tb := tableCellsTable(2)
	k := NewStateKeeper(SavedState{})
	k.Table("files", tb)
	if st := k.State().Tables["files"]; st.Order != nil {
		t.Errorf("unmoved columns saved order %v", st.Order)
	}
	tb.MoveColumn(0, 2)
	st := k.State().Tables["files"]
	if want := []int{1, 2, 0}; !slices.Equal(st.Order, want) {
		t.Fatalf("saved order %v, want %v", st.Order, want)
	}
	tb2 := tableCellsTable(2)
	NewStateKeeper(SavedState{Tables: map[string]SavedTable{"files": st}}).Table("files", tb2)
	if !slices.Equal(tb2.ColumnOrder(), st.Order) {
		t.Errorf("restored order %v, want %v", tb2.ColumnOrder(), st.Order)
	}
	// A file is user input: an order that does not fit is ignored.
	for _, bad := range [][]int{{0, 1}, {0, 0, 1}, {2, 1, 9}, {0, 1, 2, 3}} {
		tb3 := tableCellsTable(2)
		NewStateKeeper(SavedState{Tables: map[string]SavedTable{"files": {Order: bad}}}).Table("files", tb3)
		if !slices.Equal(tb3.ColumnOrder(), []int{0, 1, 2}) {
			t.Errorf("restored bad order %v as %v", bad, tb3.ColumnOrder())
		}
	}
}

// treeTableKids is the hierarchy of the tree table tests: 0 holds 1 and
// 2, 1 holds 3.
var treeTableKids = map[int][]int{0: {1, 2}, 1: {3}}

// treeTableNew returns a tree table over treeTableKids with columns
// Name (the tree, 160), Size (80) and Kind, whose cells read
// "n<node>c<col>".
func treeTableNew() *TreeTable[int] {
	cols := []TableColumn{{Title: "Name", Width: 160, NoHide: true}, {Title: "Size", Width: 80}, {Title: "Kind"}}
	return NewTreeTable(cols, []int{0}, func(n int) []int { return treeTableKids[n] },
		func(n, col int) string { return fmt.Sprintf("n%dc%d", n, col) })
}

func TestTreeTable(t *testing.T) {
	tt := treeTableNew()
	var expands []int
	tt.Tree().OnExpand = func(n int, _ bool) { expands = append(expands, n) }
	r, _ := newTestRoot(t, 500, 300, tt)
	r.Frame()
	if n := tt.List().Count(); n != 1 {
		t.Fatalf("rows %d, want 1", n)
	}
	h := tt.headerH()
	rh := tt.list.rowH()
	org := tt.WindowRect()
	// The arrow of row 0 sits at the start of the tree column.
	arrow := func(row int, depth float64) (float64, float64) {
		x := tt.colX(tt.TreeColumn) + r.theme.Padding*0.5 + depth*18 + 7
		return org.X + x, org.Y + h + float64(row)*rh + rh/2
	}
	x, y := arrow(0, 0)
	click(r, x, y)
	r.Frame()
	if tt.List().Count() != 3 || !slices.Equal(expands, []int{0}) {
		t.Fatalf("after arrow click: %d rows, expands %v", tt.List().Count(), expands)
	}
	tree := r.AccessTree("tt")
	row := findNode(tree, a11y.RoleTableRow, "n1c0, n1c1, n1c2")
	if row == nil || row.Level != 2 || row.States&a11y.Expandable == 0 || row.States&a11y.Expanded != 0 {
		t.Fatalf("row of node 1: %+v\n%s", row, dump(tree))
	}
	if find(tree, a11y.RoleTree, "") != nil {
		t.Error("a tree table has a tree node")
	}
	if tn := find(tree, a11y.RoleTable, ""); tn == nil {
		t.Error("no table node")
	}
	// The keyboard opens nodes, by the Tree.
	tt.Tree().Select(1)
	tt.Tree().Focus()
	press(r, window.KeyRight, 0)
	r.Frame()
	snapshot(t, r, "treetable")
	if tt.List().Count() != 4 || tt.Tree().Node(2) != 3 {
		t.Fatalf("Right: %d rows", tt.List().Count())
	}
	// Cells are laid out again for the new rows: row 2 is node 3 now.
	if got := tt.rowText(2); got != "n3c0, n3c1, n3c2" {
		t.Errorf("row 2 reads %q", got)
	}
	if l := tt.cellLayout(r.theme.Body(), 3, 1, 60); l == nil || tt.Cell(3, 1) != "n2c1" {
		t.Errorf("row 3 cell %q", tt.Cell(3, 1))
	}
	// Moving the tree column moves its arrows with it.
	tt.ReorderColumns = true
	tt.MoveColumn(0, 2)
	r.Frame()
	x, y = arrow(1, 1) // node 1, open
	click(r, x, y)
	r.Frame()
	if tt.Tree().Expanded(1) || tt.List().Count() != 3 {
		t.Errorf("arrow in moved column: expanded %v, %d rows", tt.Tree().Expanded(1), tt.List().Count())
	}
	// Where the arrow used to be, a click only selects.
	click(r, org.X+r.theme.Padding*0.5+7, org.Y+h+rh/2)
	if !tt.Tree().Expanded(0) {
		t.Error("a click in another column closed node 0")
	}
	// Type-ahead uses the tree column's text.
	tt.Tree().Focus()
	typeText(r, "n2")
	if sel := tt.Tree().SelectedNodes(); !slices.Equal(sel, []int{2}) {
		t.Errorf("type-ahead selected %v", sel)
	}
	// Refresh after the data changed.
	treeTableKids[2] = []int{4}
	defer delete(treeTableKids, 2)
	tt.Tree().SetExpanded(2, true)
	tt.Refresh()
	r.Frame()
	if tt.List().Count() != 4 {
		t.Errorf("after Refresh %d rows", tt.List().Count())
	}
}

func TestTreeTableRTLAndHidden(t *testing.T) {
	tt := treeTableNew()
	tt.Tree().Checkable = true
	r, _ := newTestRoot(t, 500, 300, tt)
	r.SetDirection(DirRTL)
	r.Layout()
	r.Frame()
	h := tt.headerH()
	rh := tt.list.rowH()
	org := tt.WindowRect()
	// Right to left the tree column is at the right, its arrow at its
	// right edge.
	c := tt.colRect(0, 1)
	click(r, org.X+c.X+c.W-r.theme.Padding*0.5-7, org.Y+h+rh/2)
	r.Frame()
	if !tt.Tree().Expanded(0) {
		t.Fatal("rtl arrow click did not open node 0")
	}
	// The check box follows the arrow.
	box, _ := tt.Tree().checkBox(0, gfx.Rect{H: rh}, r.theme.Padding*0.5+18)
	click(r, org.X+c.X+c.W-box.X-box.W/2, org.Y+h+rh/2)
	if st, _ := tt.Tree().CheckState(0); st != CheckOn {
		t.Errorf("rtl box click: state %v", st)
	}
	// Rename goes over the label in the tree column.
	ry, rhh := tt.list.rowSpan(0)
	b := tt.tree.editBoxHook(0, gfx.Rect{Y: ry, W: tt.list.rect.W, H: rhh})
	if b.X < c.X-1 || b.X+b.W > c.X+c.W+1 {
		t.Errorf("rename box %+v outside the tree column %+v", b, c)
	}
	// A hidden tree column has no arrows to click.
	tt.TreeColumn = 1
	tt.ShowColumn(1, false)
	r.Frame()
	if x, _ := tt.tree.colSpan(); !math.IsInf(x, 1) {
		t.Errorf("hidden tree column starts at %v", x)
	}
}

func TestTableResizeAfterReorder(t *testing.T) {
	tb := tableCellsTable(2)
	tb.ReorderColumns = true
	changes := 0
	tb.OnColumnsChange = func() { changes++ }
	r, _ := newTestRoot(t, 400, 300, tb)
	r.Frame()
	tb.MoveColumn(1, 0) // Size, Name, Kind
	r.Frame()
	if changes != 0 {
		t.Errorf("MoveColumn called OnColumnsChange %d times", changes)
	}
	h := tb.headerH()
	// Size's end edge is where Size ends on screen, not where the
	// column after it by index starts.
	x := tb.colX(1) + tb.widths[1]
	if got := tb.edgeAt(x); got != 1 {
		t.Fatalf("edge at %v is column %d, want 1", x, got)
	}
	treeTableDrag(r, x, x+30, h/2)
	r.Frame()
	if tb.widths[1] != 110 || tb.Columns[1].Width != 110 {
		t.Errorf("Size width %v (Columns %v), want 110", tb.widths[1], tb.Columns[1].Width)
	}
	if tb.widths[2] != 100 {
		t.Errorf("Kind width %v, want 100", tb.widths[2])
	}
	// An edge drag reports each width it passes through.
	if !slices.Equal(tb.ColumnOrder(), []int{1, 0, 2}) || changes == 0 {
		t.Errorf("order %v, %d changes; want [1 0 2] and some", tb.ColumnOrder(), changes)
	}
}

func TestTreeTableSetExpandedCells(t *testing.T) {
	tt := treeTableNew()
	r, _ := newTestRoot(t, 500, 300, tt)
	tt.Tree().SetExpanded(0, true)
	r.Frame()
	face := r.theme.Body()
	old := tt.cellLayout(face, 2, 1, 60) // node 2
	if tt.Cell(2, 1) != "n2c1" {
		t.Fatalf("row 2 cell %q", tt.Cell(2, 1))
	}
	// Expanding by code shifts node 2 down; row 2 is node 3 now and its
	// cached layout must go.
	tt.Tree().SetExpanded(1, true)
	r.Frame()
	if tt.Cell(2, 1) != "n3c1" || tt.Cell(3, 1) != "n2c1" {
		t.Fatalf("rows 2, 3 read %q, %q", tt.Cell(2, 1), tt.Cell(3, 1))
	}
	if l := tt.cellLayout(face, 2, 1, 60); l == old {
		t.Error("row 2 kept node 2's cell layout after SetExpanded")
	}
	if got := tt.rowText(2); got != "n3c0, n3c1, n3c2" {
		t.Errorf("row 2 reads %q", got)
	}
}

func TestTreeTableMultiSelectAccess(t *testing.T) {
	tt := treeTableNew()
	tt.Tree().Multi = true
	r, _ := newTestRoot(t, 500, 300, tt)
	r.Frame()
	tree := r.AccessTree("tt")
	tn := find(tree, a11y.RoleTable, "")
	if tn == nil || tn.States&a11y.MultiSelect == 0 {
		t.Fatalf("table node %+v lacks MultiSelect\n%s", tn, dump(tree))
	}
	for _, n := range tree.Nodes {
		if n.Role == a11y.RoleNone && n.States&a11y.MultiSelect != 0 {
			t.Errorf("rows node %+v has MultiSelect", n)
		}
	}
}

// A node indented past a narrow tree column has its arrow and check box
// clipped away: a click at their x, now in the next column, toggles
// neither (#315).
func TestTreeTableArrowOutsideColumn(t *testing.T) {
	for _, checkable := range []bool{false, true} {
		kids := func(n int) []int {
			if n < 8 {
				return []int{n + 1}
			}
			return nil
		}
		tt := NewTreeTable([]TableColumn{{Title: "Name", Width: 60}, {Title: "Size", Width: 200, Clickable: true}}, []int{0}, kids,
			func(n, col int) string { return "x" })
		tt.Tree().Checkable = checkable
		var clicks [][2]int
		tt.OnCellClick = func(row, col int) { clicks = append(clicks, [2]int{row, col}) }
		r, _ := newTestRoot(t, 400, 300, tt)
		for n := 0; n < 5; n++ {
			tt.Tree().SetExpanded(n, true)
		}
		r.Frame()
		tr := tt.Tree()
		const row = 5 // depth 5, has kids, closed
		x0 := tr.Theme().Padding*0.5 + float64(tr.flat[row].depth)*tr.indent
		if x0 < tt.widths[0] {
			t.Fatalf("arrow at %v inside the %v wide tree column", x0, tt.widths[0])
		}
		org := tt.WindowRect()
		py := org.Y + tt.headerH() + float64(row)*tt.list.rowH() + tt.list.rowH()/2
		px := org.X + tt.colX(0) + x0 + 9
		if checkable {
			box, _ := tr.checkBox(row, gfx.Rect{H: tt.list.rowH()}, x0+18)
			px = org.X + tt.colX(0) + box.X + box.W/2
		}
		if c := tt.colAt(px - org.X); c != 1 {
			t.Fatalf("click in column %d, want 1", c)
		}
		click(r, px, py)
		if tr.Expanded(5) {
			t.Errorf("checkable %v: a click in column 1 opened the node", checkable)
		}
		if st, _ := tr.CheckState(5); st != CheckOff {
			t.Errorf("checkable %v: a click in column 1 checked the node (%v)", checkable, st)
		}
		if len(clicks) != 1 || clicks[0] != [2]int{row, 1} {
			t.Errorf("checkable %v: cell clicks %v, want [[5 1]]", checkable, clicks)
		}
	}
}
