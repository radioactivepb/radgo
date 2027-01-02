package a11y

// AT-SPI's Table and TableCell interfaces: a node with a Grid is a
// table, and a node under it with a Cell is one of its cells. Orca takes
// a table without the interface as layout only and never says its name.
//
// The tree has the rows and cells in view, so a cell out of view has no
// object: GetAccessibleAt answers with the null reference, as the Windows
// adapter's GetItem does. Selection is reported for the rows the tree
// has, and changed through the rows, not through the table.
//
// All numbers in the model are the app's and all arguments a client's:
// nothing here indexes with one or lets one overflow.

import (
	"math"
	"slices"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/internal/a11ycells"
)

const (
	ifTable     = "org.a11y.atspi.Table"
	ifTableCell = "org.a11y.atspi.TableCell"
)

func init() {
	// Package widget makes nodes for the cells of the rows in view
	// (radgo #65).
	a11ycells.Want = func(ad any) (cells, more bool) {
		a, ok := ad.(*Adapter)
		return ok && a != nil, false
	}
}

// tableOf is the node with the Grid that t is in, or nil.
func (t target) tableOf() *Node {
	if t.root || t.w == nil || t.n == nil {
		return nil
	}
	id := t.n.ID
	for range maxDepth {
		p, ok := t.w.parent[id]
		if !ok {
			break
		}
		if n := t.w.tree.Nodes[p]; n != nil && n.Grid != nil {
			return n
		}
		id = p
	}
	return nil
}

// walkTable calls f for the nodes under the table t, a table within it
// left to itself, until f returns false.
func walkTable(t target, f func(n *Node) bool) {
	stack := slices.Clone(t.n.Children)
	slices.Reverse(stack)
	// As many steps as the tree has nodes: a loop in a broken tree ends.
	for seen := 0; len(stack) > 0 && seen < len(t.w.tree.Nodes); seen++ {
		n := t.w.tree.Nodes[stack[len(stack)-1]]
		stack = stack[:len(stack)-1]
		if n == nil {
			continue
		}
		if !f(n) {
			return
		}
		if n.Grid == nil {
			for _, c := range slices.Backward(n.Children) {
				stack = append(stack, c)
			}
		}
	}
}

// tableCellAt is the cell of the table t that covers row and col, or nil.
func tableCellAt(t target, row, col int) (found *Node) {
	walkTable(t, func(n *Node) bool {
		c := n.Cell
		// The differences cannot overflow: both sides are not negative.
		if n.Role == RoleTableCell && c != nil && c.Row >= 0 && c.Col >= 0 &&
			row >= c.Row && row-c.Row < cellSpan(c.RowSpan) && col >= c.Col && col-c.Col < cellSpan(c.ColSpan) {
			found = n
		}
		return found == nil
	})
	return found
}

// tableHeader is the header of column col of the table t, or nil.
func tableHeader(t target, col int) (found *Node) {
	walkTable(t, func(n *Node) bool {
		if c := n.Cell; n.Role == RoleColumnHeader && c != nil && c.Col >= 0 &&
			col >= c.Col && col-c.Col < cellSpan(c.ColSpan) {
			found = n
		}
		return found == nil
	})
	return found
}

// selectedRows are the numbers, from 0 and in order, of the selected
// rows the tree has.
func selectedRows(t target) []int32 {
	var rows []int32
	walkTable(t, func(n *Node) bool {
		if n.Role == RoleTableRow && n.States&Selected != 0 && n.Pos > 0 {
			rows = append(rows, count32(n.Pos-1))
		}
		return true
	})
	slices.Sort(rows)
	return slices.Compact(rows)
}

// nodeRef is the reference to n of t's window, or the null one.
func (a *Adapter) nodeRef(t target, n *Node) []any {
	if n == nil {
		return a.nullRef()
	}
	return a.ref(t.win, n.ID)
}

func (a *Adapter) tableProperty(t target, name string) (any, bool) {
	switch name {
	case "NRows":
		return count32(t.n.Grid.Rows), true
	case "NColumns":
		return count32(t.n.Grid.Cols), true
	case "Caption", "Summary":
		return dbus.Variant{Sig: "(so)", Value: a.nullRef()}, true
	case "NSelectedRows":
		return int32(len(selectedRows(t))), true
	case "NSelectedColumns":
		return int32(0), true
	}
	return nil, false
}

// table answers a call of the Table interface.
func (a *Adapter) table(t target, member string, vs []any) (string, []any, bool) {
	rows, cols := int(count32(t.n.Grid.Rows)), int(count32(t.n.Grid.Cols))
	row, col := int(arg[int32](vs, 0)), int(arg[int32](vs, 1))
	in := func(r, c int) bool { return r >= 0 && r < rows && c >= 0 && c < cols }
	// A cell's index counts along the rows.
	index := row
	at := func() (int, int, bool) {
		if index < 0 || cols == 0 || index/cols >= rows {
			return -1, -1, false
		}
		return index / cols, index % cols, true
	}
	switch member {
	case "GetAccessibleAt":
		var n *Node
		if in(row, col) {
			n = tableCellAt(t, row, col)
		}
		return "(so)", []any{a.nodeRef(t, n)}, true
	case "GetIndexAt":
		i := int64(-1)
		if in(row, col) {
			i = int64(row)*int64(cols) + int64(col)
		}
		if i > math.MaxInt32 {
			i = -1
		}
		return "i", []any{int32(i)}, true
	case "GetRowAtIndex":
		r, _, _ := at()
		return "i", []any{int32(r)}, true
	case "GetColumnAtIndex":
		_, c, _ := at()
		return "i", []any{int32(c)}, true
	case "GetRowColumnExtentsAtIndex":
		r, c, ok := at()
		span := int32(0)
		if ok {
			span = 1
		}
		return "biiiib", []any{ok, int32(r), int32(c), span, span, slices.Contains(selectedRows(t), int32(r))}, true
	case "GetRowExtentAt", "GetColumnExtentAt":
		span := 0
		if in(row, col) {
			span = 1
			if n := tableCellAt(t, row, col); n != nil {
				span = cellSpan(n.Cell.RowSpan)
				if member == "GetColumnExtentAt" {
					span = cellSpan(n.Cell.ColSpan)
				}
			}
		}
		return "i", []any{count32(span)}, true
	case "GetRowDescription": // the rows have no headers
		return "s", []any{""}, true
	case "GetColumnDescription", "GetColumnHeader":
		var h *Node
		if col := row; col >= 0 && col < cols { // its one argument
			h = tableHeader(t, col)
		}
		if member == "GetColumnHeader" {
			return "(so)", []any{a.nodeRef(t, h)}, true
		}
		name := ""
		if h != nil {
			name = h.Name
		}
		return "s", []any{name}, true
	case "GetRowHeader":
		return "(so)", []any{a.nullRef()}, true
	case "GetSelectedRows":
		return "ai", []any{selectedRows(t)}, true
	case "GetSelectedColumns":
		return "ai", []any{[]int32{}}, true
	case "IsRowSelected", "IsSelected":
		return "b", []any{slices.Contains(selectedRows(t), int32(row))}, true
	case "IsColumnSelected", "AddRowSelection", "AddColumnSelection", "RemoveRowSelection", "RemoveColumnSelection":
		return "b", []any{false}, true
	}
	return "", nil, false
}

func (a *Adapter) tableCellProperty(t target, name string) (any, bool) {
	c := t.n.Cell
	switch name {
	case "RowSpan":
		return count32(cellSpan(c.RowSpan)), true
	case "ColumnSpan":
		return count32(cellSpan(c.ColSpan)), true
	case "Position":
		return dbus.Variant{Sig: "(ii)", Value: []any{count32(c.Row), count32(c.Col)}}, true
	case "Table":
		return dbus.Variant{Sig: "(so)", Value: a.nodeRef(t, t.tableOf())}, true
	}
	return nil, false
}

// tableCell answers a call of the TableCell interface.
func (a *Adapter) tableCell(t target, member string) (string, []any, bool) {
	c := t.n.Cell
	switch member {
	case "GetRowColumnSpan":
		return "iiii", []any{count32(c.Row), count32(c.Col), count32(cellSpan(c.RowSpan)), count32(cellSpan(c.ColSpan))}, true
	case "GetColumnHeaderCells":
		refs := []any{}
		if n := t.tableOf(); n != nil {
			if h := tableHeader(target{win: t.win, w: t.w, n: n}, c.Col); h != nil {
				refs = append(refs, a.ref(t.win, h.ID))
			}
		}
		return "a(so)", []any{refs}, true
	case "GetRowHeaderCells":
		return "a(so)", []any{[]any{}}, true
	}
	return "", nil, false
}

// gridEvents tells clients that a table's counts changed. Orca keeps
// them for a minute, and drops them only when told of a reorder.
func (a *Adapter) gridEvents(path string, o, n *Grid) {
	if o == nil || n == nil || *o == *n {
		return
	}
	a.emit(path, evObject, "ModelChanged", "", 0, 0, dbus.Variant{Sig: "i", Value: int32(0)})
	if o.Rows != n.Rows {
		a.emit(path, evObject, "RowReordered", "", 0, 0, dbus.Variant{Sig: "i", Value: int32(0)})
	}
	if o.Cols != n.Cols {
		a.emit(path, evObject, "ColumnReordered", "", 0, 0, dbus.Variant{Sig: "i", Value: int32(0)})
	}
}
