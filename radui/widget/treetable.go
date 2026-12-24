package widget

import (
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
)

// TreeTable is a Table whose rows are the nodes of a Tree: a file
// manager's details view with folders that open in place, a debugger's
// variables, an outline with columns. One column, TreeColumn, shows the
// hierarchy (the expander arrow, indent, check box and icon of Tree,
// then the cell's text); the others are cells as in Table.
//
// Columns, sorting, resizing, hiding, ReorderColumns and the column
// menu are the Table's, and so is the header. The rows, their
// expansion, checks, icons, keyboard handling (Right and Left open and
// close nodes) and the selection are the Tree's (TreeTable.Tree): use it
// for SetRoots, SetExpanded, Node, SelectedNodes, OnExpand, Icon,
// Checkable and HasChildren. Row indexes, in Table.OnCellClick and
// List, are the Tree's rows: Tree().Node(row) names the node.
//
// The rows come from the hierarchy: after it changes, call Refresh, not
// SetCount. Table.PaintCell is not called for TreeColumn. Sorting is the
// app's: OnSort sorts each node's children, then calls Refresh. Keep the
// layout with StateKeeper.Table(key, &tt.Table) and KeepTree(k, key,
// tt.Tree(), id).
//
// Make one with NewTreeTable; the zero TreeTable is not usable.
type TreeTable[N comparable] struct {
	Table
	// TreeColumn is the index of the column that shows the hierarchy;
	// 0 by default. Its text is the node's label for type-ahead and
	// rename. Give it NoHide: while it is hidden no arrows are drawn,
	// though the keyboard still opens and closes nodes.
	TreeColumn int

	tree *Tree[N]
	cell func(n N, col int) string
}

// NewTreeTable returns a tree table with the given columns and top-level
// nodes. children returns a node's children (Tree.Children) and cell
// the text of a node's cell in column col; both must be set.
func NewTreeTable[N comparable](cols []TableColumn, roots []N, children func(N) []N, cell func(n N, col int) string) *TreeTable[N] {
	tt := &TreeTable[N]{cell: cell}
	t := &tt.Table
	t.Columns = cols
	t.init()
	t.Cell = func(row, col int) string {
		if row < 0 || row >= len(tt.tree.flat) {
			return ""
		}
		return tt.cell(tt.tree.flat[row].node, col)
	}
	tt.tree = NewTree(roots, children, func(n N) string { return tt.cell(n, tt.TreeColumn) })
	tt.tree.PaintRow = t.paintRow
	tt.tree.table = t
	tt.tree.colSpan = func() (x, w float64) {
		if !t.shown(tt.TreeColumn) {
			return math.Inf(1), 0 // no arrows or boxes to click
		}
		return t.colX(tt.TreeColumn), t.widths[tt.TreeColumn]
	}
	base := tt.tree.dropIndentHook
	tt.tree.dropIndentHook = func(gap int) float64 {
		x := base(gap)
		if t.shown(tt.TreeColumn) {
			x += t.colX(tt.TreeColumn) // the gap line starts at the tree column
		}
		return x
	}
	tt.tree.rowsChanged = func() { t.cells = nil }
	tt.tree.editBoxHook = tt.editBox
	t.tree = tt
	t.list = &tt.tree.List
	t.Add(tt.tree)
	return tt
}

// Tree returns the rows: use it for the hierarchy, expansion, checks,
// icons and selection. Its RowLabel and PaintRow belong to the tree
// table; leave them as they are.
func (tt *TreeTable[N]) Tree() *Tree[N] { return tt.tree }

// Refresh rebuilds the rows after the hierarchy or its data changed,
// keeping what Tree.Refresh keeps: expansion and, where the nodes still
// exist, the selection and the keyboard cursor.
func (tt *TreeTable[N]) Refresh() {
	tt.tree.Refresh()
	tt.cells = nil
	tt.Invalidate()
}

// column returns the tree column (tableTree).
func (tt *TreeTable[N]) column() int { return tt.TreeColumn }

// paintNode draws row i's tree part in the tree column's box r, on
// screen (tableTree).
func (tt *TreeTable[N]) paintNode(p *Painter, i int, r gfx.Rect, st RowState) {
	tt.tree.paintRow(p, i, r, st)
}

// editBox returns where row i's rename field goes within the row r:
// over the label in the tree column.
func (tt *TreeTable[N]) editBox(i int, r gfx.Rect) gfx.Rect {
	c := tt.TreeColumn
	if !tt.shown(c) {
		return r
	}
	cr := tt.mirror(gfx.Rect{X: tt.colX(c), W: tt.widths[c]})
	r.X, r.W = r.X+cr.X, cr.W
	return tt.tree.editBox(i, r)
}

// tableTree is a TreeTable as its Table sees it.
type tableTree interface {
	column() int
	paintNode(p *Painter, row int, r gfx.Rect, st RowState)
}
