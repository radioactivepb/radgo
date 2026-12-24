package widget

// Scroll state, table cells and scroll requests for assistive
// technologies (radgo #65).

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/a11ycells"
	"git.radon.win/radon/radgo/radui/window"
)

func scrollNode(t *testing.T, tr *a11y.Tree, role a11y.Role) *a11y.Node {
	t.Helper()
	for _, n := range tr.Nodes {
		if n.Role == role {
			if n.Scroll == nil {
				t.Fatalf("role %d has no Scroll\n%s", role, dump(tr))
			}
			return n
		}
	}
	t.Fatalf("no node of role %d\n%s", role, dump(tr))
	return nil
}

// Every widget that scrolls says how far and how much, and ScrollTo
// moves it, clamped.
func TestAccessScrollWidgets(t *testing.T) {
	label := func(i int) string { return fmt.Sprint("row ", i) }
	long := strings.Repeat("a line of text that is long enough to need scrolling sideways\n", 100)
	wide := NewScrollView(WithSize(NewLabel("x"), 900, 900))
	wide.SetAxes(true, true)
	noWrap := NewTextArea()
	noWrap.SetWrap(false)
	noWrap.SetText(long)
	wrapped := NewTextArea()
	wrapped.SetText(long)
	code := NewCodeEditor()
	code.SetText(long)
	tree := NewTree(make([]int, 1), func(n int) []int { return nil }, func(int) string { return "n" })
	var roots []int
	for i := range 100 {
		roots = append(roots, i)
	}
	tree.SetRoots(roots)
	for _, tc := range []struct {
		name     string
		w        Widget
		role     a11y.Role
		sideways bool
	}{
		{"ScrollView", wide, a11y.RoleScrollView, true},
		{"List", NewList(100, label), a11y.RoleList, false},
		{"Tree", tree, a11y.RoleTree, false},
		{"GridView", NewGridView(500, label), a11y.RoleList, false},
		{"TextArea", wrapped, a11y.RoleTextArea, false},
		{"TextArea unwrapped", noWrap, a11y.RoleTextArea, true},
		{"CodeEditor", code, a11y.RoleTextArea, true},
		{"Table", NewTable([]TableColumn{{Title: "A"}}, 100, func(i, _ int) string { return label(i) }), a11y.RoleTable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := newTestRoot(t, 300, 200, tc.w)
			n := scrollNode(t, r.AccessTree("w"), tc.role)
			s := *n.Scroll
			if s.X != 0 || s.Y != 0 || s.ViewW <= 0 || s.ViewH <= 0 || s.ContentH <= s.ViewH || (s.ContentW > s.ViewW) != tc.sideways {
				t.Fatalf("Scroll %+v", s)
			}
			to := func(x, y float64) a11y.Scroll {
				r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.ScrollTo, X: x, Y: y})
				r.Layout()
				return *scrollNode(t, r.AccessTree("w"), tc.role).Scroll
			}
			got := to(20, 60)
			if got.Y != 60 || got.X != 0 && !tc.sideways || got.X != 20 && tc.sideways {
				t.Fatalf("after ScrollTo(20, 60): %+v", got)
			}
			got = to(1e300, 1e300)
			if got.Y != got.ContentH-got.ViewH || got.X != got.ContentW-got.ViewW {
				t.Fatalf("at the end: %+v", got)
			}
			if again := to(math.NaN(), math.NaN()); again != got {
				t.Fatalf("NaN moved it: %+v", again)
			}
			if again := to(0, math.NaN()); again.X != 0 || again.Y != got.Y {
				t.Fatalf("only X to 0: %+v", again)
			}
			to(math.NaN(), 0)
			// Two requests before the next tree count from each other.
			for range 2 {
				r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.ScrollBy, X: 10, Y: 30})
			}
			for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
				r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.ScrollBy, X: bad, Y: 5})
			}
			if s := *scrollNode(t, r.AccessTree("w"), tc.role).Scroll; s.Y != 60 || s.X != 20 && tc.sideways || s.X != 0 && !tc.sideways {
				t.Fatalf("after two ScrollBy(10, 30): %+v", s)
			}
			got = to(1e300, 1e300)
			if again := to(0, math.Inf(1)); again != got {
				t.Fatalf("Inf moved it: %+v", again)
			}
			if got = to(-5, -5); got.X != 0 || got.Y != 0 {
				t.Fatalf("back at the start: %+v", got)
			}
		})
	}
}

// A right-to-left view counts its offset from the right; the node and
// the request count from the left.
func TestAccessScrollRTL(t *testing.T) {
	sv := NewScrollView(WithSize(NewLabel("x"), 900, 100))
	sv.SetAxes(true, false)
	sv.SetDirection(DirRTL)
	r, _ := newTestRoot(t, 300, 200, sv)
	n := scrollNode(t, r.AccessTree("w"), a11y.RoleScrollView)
	if s := n.Scroll; s.X != s.ContentW-s.ViewW || !s.RightToLeft {
		t.Fatalf("at the start, X = %v: %+v", s.X, s)
	}
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.ScrollTo, X: 100})
	s := scrollNode(t, r.AccessTree("w"), a11y.RoleScrollView).Scroll
	if s.X != 100 || sv.Offset().X != s.ContentW-s.ViewW-100 {
		t.Fatalf("X = %v, offset %v: %+v", s.X, sv.Offset().X, s)
	}
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.ScrollBy, X: -30})
	if s := scrollNode(t, r.AccessTree("w"), a11y.RoleScrollView).Scroll; s.X != 70 {
		t.Fatalf("after ScrollBy(-30, 0): %+v", s)
	}
}

// Under a UI scale the node and the request are in the host's pixels.
func TestAccessScrollZoom(t *testing.T) {
	l := NewList(100, func(i int) string { return "x" })
	r, _ := newTestRoot(t, 300, 200, l)
	r.SetUIScale(2)
	r.Layout()
	n := scrollNode(t, r.AccessTree("w"), a11y.RoleList)
	if n.Scroll.ViewH != 200 || n.Scroll.Step != 2*l.rowH() {
		t.Fatalf("%+v", n.Scroll)
	}
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.ScrollTo, Y: 100})
	if l.s.off.Y != 50 {
		t.Fatalf("offset %v", l.s.off.Y)
	}
}

// ScrollIntoView shows rows, tiles and widgets, without moving the
// focus or the selection.
func TestAccessScrollIntoView(t *testing.T) {
	into := func(r *Root, id uint64) {
		r.HandleAccess(a11y.Request{Node: id, Kind: a11y.ScrollIntoView})
		r.Layout()
	}
	vkey := func(w Widget, key int) uint64 {
		return uint64(w.WidgetBase().aid)<<32 | uint64(uint32(key+1))
	}

	list := NewList(100, func(i int) string { return "x" })
	list.Select(1)
	r, _ := newTestRoot(t, 300, 200, list)
	r.AccessTree("w")
	into(r, vkey(list, 90))
	if first, last := list.visible(); first > 90 || last <= 90 {
		t.Errorf("rows %d to %d", first, last)
	}
	if r.focus != nil || !slices.Equal(list.Selected(), []int{1}) || list.cursor != 1 {
		t.Errorf("focus %v, selected %v, cursor %d", r.focus, list.Selected(), list.cursor)
	}

	grid := NewGridView(500, nil)
	r, _ = newTestRoot(t, 300, 200, grid)
	r.AccessTree("w")
	into(r, vkey(grid, 400))
	if first, last := grid.visible(); first > 400 || last <= 400 {
		t.Errorf("tiles %d to %d", first, last)
	}

	// A widget far down a ScrollView, and a read-only editor, whose own
	// requests must not swallow this one.
	ta := NewTextArea()
	ta.SetReadOnly(true)
	btn := NewButton("b", nil)
	sv := NewScrollView(Column(WithSize(NewLabel("x"), 0, 900), btn, WithSize(NewLabel("y"), 0, 900), ta))
	r, _ = newTestRoot(t, 300, 200, sv)
	r.AccessTree("w")
	for _, w := range []Widget{btn, ta} {
		into(r, vkey(w, -1))
		if wr := w.WidgetBase().WindowRect(); wr.Y < 0 || wr.Y > 200 {
			t.Errorf("%T at %v", w, wr)
		}
	}

	// A row of widgets in a list inside a ScrollView.
	var inner *List
	inner = NewList(100, nil)
	inner.Row = func(i int, _ Widget) Widget { return NewButton(fmt.Sprint(i), nil) }
	inner.MaxH = 100
	outer := NewScrollView(Column(WithSize(NewLabel("x"), 0, 900), inner))
	r, _ = newTestRoot(t, 300, 200, outer)
	r.AccessTree("w")
	row := inner.rows[1]
	r.AccessTree("w")
	into(r, vkey(row, -1))
	if wr := row.WidgetBase().WindowRect(); wr.Y < 0 || wr.Y+wr.H > 200 {
		t.Errorf("row at %v", wr)
	}

	// Another tab of an overflowing strip.
	tabs := NewTabBar()
	for i := range 30 {
		tabs.Add(fmt.Sprint("document ", i))
	}
	r, _ = newTestRoot(t, 300, 200, tabs)
	r.AccessTree("w")
	into(r, vkey(tabs, 25))
}

func cellsOf(tr *a11y.Tree) map[[2]int]*a11y.Node {
	out := map[[2]int]*a11y.Node{}
	for _, n := range tr.Nodes {
		if n.Role == a11y.RoleTableCell {
			out[[2]int{n.Cell.Row, n.Cell.Col}] = n
		}
	}
	return out
}

func testTable(rows int) *Table {
	return NewTable([]TableColumn{{Title: "A"}, {Title: "B"}, {Title: "C"}}, rows,
		func(i, c int) string { return fmt.Sprintf("%c%d", 'a'+c, i) })
}

// A table has a Grid and placed headers always, and cells only when the
// adapter wants them.
func TestAccessTableCells(t *testing.T) {
	tb := testTable(100)
	tb.MoveColumn(2, 0) // C A B
	tb.ShowColumn(0, false)
	var sorted []int
	tb.OnSort = func(c int, _ bool) { sorted = append(sorted, c) }
	r, _ := newTestRoot(t, 300, 200, tb)
	tr := r.AccessTree("w")
	table := scrollNode(t, tr, a11y.RoleTable)
	if table.Grid == nil || *table.Grid != (a11y.Grid{Rows: 100, Cols: 2}) {
		t.Fatalf("Grid %+v", table.Grid)
	}
	for name, pos := range map[string]int{"C": 0, "B": 1} {
		h := find(tr, a11y.RoleColumnHeader, name)
		if h == nil || h.Cell == nil || *h.Cell != (a11y.Cell{Row: -1, Col: pos}) {
			t.Fatalf("header %s: %+v", name, h)
		}
	}
	if len(cellsOf(tr)) != 0 {
		t.Fatalf("cells without being asked\n%s", dump(tr))
	}

	r.accCells, r.accTree = true, nil
	tr = r.AccessTree("w")
	cells := cellsOf(tr)
	row := find(tr, a11y.RoleTableRow, "c0, b0")
	if row == nil || len(row.Children) != 2 || tr.Nodes[row.Children[0]] != cells[[2]int{0, 0}] {
		t.Fatalf("row %+v\n%s", row, dump(tr))
	}
	c := cells[[2]int{1, 1}]
	hdr := find(tr, a11y.RoleColumnHeader, "B")
	if c.Name != "b1" || c.Bounds.X != hdr.Bounds.X || c.Bounds.W != hdr.Bounds.W || c.Bounds.Y <= row.Bounds.Y || c.States&a11y.Offscreen != 0 {
		t.Fatalf("cell %+v, header %+v", c, hdr)
	}

	// A click on a cell is a click on its row.
	r.HandleAccess(a11y.Request{Node: c.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if !slices.Equal(tb.List().Selected(), []int{1}) {
		t.Fatalf("selected %v", tb.List().Selected())
	}
	r.HandleAccess(a11y.Request{Node: cells[[2]int{3, 0}].ID, Kind: a11y.DoAction, Action: a11y.Focus})
	if !slices.Equal(tb.List().Selected(), []int{3}) {
		t.Fatalf("selected %v", tb.List().Selected())
	}

	// Scrolling keeps the ID of a cell that stays, and gives new cells
	// IDs of their own.
	tr = r.AccessTree("w")
	before := cellsOf(tr)
	r.HandleAccess(a11y.Request{Node: table.ID, Kind: a11y.ScrollTo, Y: tb.list.rowH() * 2})
	after := cellsOf(r.AccessTree("w"))
	stayed := 0
	seen := map[uint64][2]int{}
	for at, n := range before {
		seen[n.ID] = at
	}
	for at, n := range after {
		if o := before[at]; o != nil {
			stayed++
			if o.ID != n.ID {
				t.Fatalf("cell %v changed ID", at)
			}
		} else if was, ok := seen[n.ID]; ok {
			t.Fatalf("cell %v reuses the ID of %v", at, was)
		}
	}
	if stayed == 0 || after[[2]int{0, 0}] != nil {
		t.Fatalf("%d cells stayed", stayed)
	}
	// A cell that left is gone: a late request does nothing.
	r.HandleAccess(a11y.Request{Node: before[[2]int{0, 0}].ID, Kind: a11y.DoAction, Action: a11y.Click})
	if !slices.Equal(tb.List().Selected(), []int{3}) {
		t.Fatalf("selected %v", tb.List().Selected())
	}
	// ScrollIntoView on a cell shows its row.
	id := after[[2]int{2, 0}].ID
	tb.List().ScrollToRow(0)
	r.AccessTree("w") // the cell is still in view, so it keeps its ID
	tb.list.s.setOffset(gfx.Point{Y: tb.list.rowH() * 2.5})
	if at, ok := tb.cellIDs.at[uint32(id)]; !ok || at != [2]int{2, 2} { // row, column index
		t.Fatalf("cell %v %v", at, ok)
	}
	r.HandleAccess(a11y.Request{Node: id, Kind: a11y.ScrollIntoView})
	if tb.list.s.off.Y != tb.list.rowH()*2 {
		t.Fatalf("offset %v", tb.list.s.off.Y)
	}

	// The sort header still sorts, and the cells follow the columns.
	r.HandleAccess(a11y.Request{Node: find(r.AccessTree("w"), a11y.RoleColumnHeader, "B").ID, Kind: a11y.DoAction, Action: a11y.Click})
	tb.ShowColumn(0, true)
	tb.SetColumnOrder([]int{0, 1, 2})
	r.Layout()
	tr = r.AccessTree("w")
	if n := cellsOf(tr)[[2]int{2, 0}]; n == nil || n.Name != "a2" {
		t.Fatalf("first cell %+v", n)
	}
	if !slices.Equal(sorted, []int{1}) {
		t.Fatalf("sorted %v", sorted)
	}
}

// Rows made of widgets already have their content in the tree, so they
// get no cells.
func TestAccessTableRowWidgetsNoCells(t *testing.T) {
	tb := testTable(5)
	tb.List().Row = func(i int, _ Widget) Widget { return NewLabel("w") }
	r, _ := newTestRoot(t, 300, 200, tb)
	r.accCells = true
	if n := len(cellsOf(r.AccessTree("w"))); n != 0 {
		t.Fatalf("%d cells", n)
	}
}

// Incremental builds with cells equal full builds through scrolling,
// column changes, row changes and a tree table opening and closing.
func TestAccessCellsIncremental(t *testing.T) {
	rng := rand.New(rand.NewPCG(65, 65))
	tb := testTable(60)
	tb.Grow = 1
	tt := NewTreeTable([]TableColumn{{Title: "Name"}, {Title: "Size"}}, []int{1, 2, 3},
		func(n int) []int {
			if n < 100 {
				return []int{n*10 + 1, n*10 + 2}
			}
			return nil
		},
		func(n, c int) string { return fmt.Sprint(n, "/", c) })
	tt.Grow = 1
	both := Column(tb, tt)
	r, _ := newTestRoot(t, 400, 400, both)
	r.winFocus, r.accCells = true, true
	prev := r.AccessTree("w")
	// A cell's name says its row and column: an ID never names another.
	named := map[uint64]string{}
	oneName := func(step int, tr *a11y.Tree) {
		for id, n := range tr.Nodes {
			if n.Role != a11y.RoleTableCell || strings.Contains(n.Name, "/") { // the tree table's rows change places
				continue
			}
			if was, ok := named[id]; ok && was != n.Name {
				t.Fatalf("step %d: the ID of %s now names %s", step, was, n.Name)
			}
			named[id] = n.Name
		}
	}
	steps := []func(){
		func() { tb.List().ScrollToRow(rng.IntN(60)) },
		func() { tb.SetCount(rng.IntN(70)) },
		func() { tb.List().InsertRows(0, 2) },
		func() { tb.ShowColumn(rng.IntN(3), rng.IntN(2) == 0) },
		func() { tb.MoveColumn(rng.IntN(3), rng.IntN(3)) },
		func() { tt.Tree().SetExpanded(1+rng.IntN(3), rng.IntN(2) == 0) },
		func() { tt.Tree().ScrollToRow(rng.IntN(10)) },
		func() { tb.SetHidden(rng.IntN(3) == 0) },
		func() { tb.SetDisabled(rng.IntN(3) == 0) },
		func() { both.Remove(tt); both.Add(tt) },
	}
	cells := 0
	for step := range 1000 {
		k := rng.IntN(len(steps))
		steps[k]()
		r.Layout()
		inc := r.AccessTree("w")
		oneName(step, inc)
		for id, n := range inc.Nodes {
			if inc.Prev != nil && prev.Nodes[id] != n && !slices.Contains(inc.Changed, id) {
				t.Fatalf("step %d (%d): node %x changed but is not listed", step, k, id)
			}
		}
		for id := range prev.Nodes {
			if inc.Prev != nil && inc.Nodes[id] == nil && !slices.Contains(inc.Removed, id) {
				t.Fatalf("step %d (%d): node %x went without being listed", step, k, id)
			}
		}
		r.accTree = nil
		full := r.AccessTree("w")
		if len(full.Nodes) != len(inc.Nodes) {
			t.Fatalf("step %d (%d): %d nodes, full build %d", step, k, len(inc.Nodes), len(full.Nodes))
		}
		for id, n := range full.Nodes {
			if !sameNode(n, inc.Nodes[id]) {
				t.Fatalf("step %d (%d): node %x\nincremental %+v\nfull        %+v", step, k, id, inc.Nodes[id], n)
			}
		}
		cells += len(cellsOf(full))
		prev = full
	}
	if cells == 0 {
		t.Fatal("no cells")
	}
}

// Access makes cells while its adapter wants them.
func TestAccessCellsFromAdapter(t *testing.T) {
	want := false
	old := a11ycells.Want
	a11ycells.Want = func(any) (bool, bool) { return want, false }
	t.Cleanup(func() { a11ycells.Want = old })
	ad := &lastTreeAdapter{fakeAdapter: fakeAdapter{active: true}}
	useAdapter(t, func(context.Context, *a11y.Options) (accessAdapter, error) { return ad, nil })
	a, err := openAccess(t.Context(), func(window.Event) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tb := testTable(3)
	r, _ := newTestRoot(t, 300, 200, tb)
	a.Add(r)
	r.Step(nil)
	if n := len(cellsOf(ad.last)); n != 0 {
		t.Fatalf("%d cells", n)
	}
	want = true
	tb.Refresh()
	r.Step(nil)
	if n := len(cellsOf(ad.last)); n != 9 {
		t.Fatalf("%d cells", n)
	}
	a.Close()
	if r.accCells {
		t.Fatal("cells stay after Close")
	}
}

// lastTreeAdapter keeps the tree it was last sent.
type lastTreeAdapter struct {
	fakeAdapter
	last *a11y.Tree
}

func (a *lastTreeAdapter) Update(_ uint32, t *a11y.Tree) { a.last = t }

// A table moved to another window keeps nothing that clashes with that
// window's own nodes, and leaves nothing behind in the old one.
func TestAccessTableMovesToOtherRoot(t *testing.T) {
	tb := testTable(20)
	colA, colB := Column(tb), Column(testTable(20), testTable(20), NewButton("b", nil))
	a, _ := newTestRoot(t, 300, 200, colA)
	b, _ := newTestRoot(t, 300, 600, colB)
	a.accCells, b.accCells = true, true
	a.AccessTree("a")
	b.AccessTree("b")
	check := func(name string, r *Root) {
		t.Helper()
		inc := r.AccessTree(name)
		reach := map[uint64]bool{}
		var walk func(id uint64)
		walk = func(id uint64) {
			if reach[id] {
				t.Fatalf("%s: node %x is in the tree twice", name, id)
			}
			reach[id] = true
			if inc.Nodes[id] == nil {
				t.Fatalf("%s: child %x has no node", name, id)
			}
			for _, c := range inc.Nodes[id].Children {
				walk(c)
			}
		}
		walk(inc.Root)
		if len(reach) != len(inc.Nodes) {
			t.Fatalf("%s: %d nodes, %d reachable", name, len(inc.Nodes), len(reach))
		}
		r.accTree = nil
		if full := r.AccessTree(name); len(full.Nodes) != len(inc.Nodes) {
			t.Fatalf("%s: %d nodes, full build %d", name, len(inc.Nodes), len(full.Nodes))
		}
	}
	for range 3 { // there and back, with the new window built first
		colA.Remove(tb)
		colB.Add(tb)
		b.Layout()
		check("b", b)
		check("a", a)
		colB.Remove(tb)
		colA.Add(tb)
		a.Layout()
		check("a", a)
		check("b", b)
	}
}
