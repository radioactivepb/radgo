package widget

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// tableEditFixture returns a focused 3x3 table whose cells hold data,
// with column 1 ReadOnly; OnEdit stores the text and records the calls
// in got, rejecting "bad".
func tableEditFixture(t *testing.T, got *[]string) (*Table, *Root, [][]string) {
	t.Helper()
	data := [][]string{{"a0", "b0", "c0"}, {"a1", "b1", "c1"}, {"a2", "b2", "c2"}}
	tb := NewTable([]TableColumn{{Title: "A"}, {Title: "B", ReadOnly: true}, {}}, 3, func(r, c int) string { return data[r][c] })
	tb.OnEdit = func(r, c int, s string) bool {
		*got = append(*got, fmt.Sprintf("%d,%d=%s", r, c, s))
		if s == "bad" {
			return false
		}
		data[r][c] = s
		return true
	}
	root, _ := newTestRoot(t, 400, 300, tb)
	root.Layout()
	tb.List().Focus()
	return tb, root, data
}

func TestTableEditKeyboard(t *testing.T) {
	var got []string
	tb, r, data := tableEditFixture(t, &got)
	activated := 0
	tb.List().OnActivate = func(int) { activated++ }
	tb.List().Select(1)
	press(r, window.KeyEnter, 0) // the first editable column
	if row, col := tb.EditingCell(); row != 1 || col != 0 {
		t.Fatalf("EditingCell = %d,%d, want 1,0", row, col)
	}
	if activated != 0 {
		t.Fatal("Enter activated the row of an editable table")
	}
	typeText(r, "x")
	press(r, window.KeyTab, 0) // commits and skips the ReadOnly column
	if row, col := tb.EditingCell(); row != 1 || col != 2 {
		t.Fatalf("after Tab: EditingCell = %d,%d, want 1,2", row, col)
	}
	if data[1][0] != "x" {
		t.Fatalf("cell 1,0 = %q", data[1][0])
	}
	press(r, window.KeyTab, 0) // on to the next row
	if row, col := tb.EditingCell(); row != 2 || col != 0 {
		t.Fatalf("after second Tab: EditingCell = %d,%d, want 2,0", row, col)
	}
	press(r, window.KeyTab, window.ModShift) // back
	if row, col := tb.EditingCell(); row != 1 || col != 2 {
		t.Fatalf("after Shift+Tab: EditingCell = %d,%d, want 1,2", row, col)
	}
	typeText(r, "bad")
	press(r, window.KeyEnter, 0) // rejected: stays open
	if row, col := tb.EditingCell(); row != 1 || col != 2 || tb.list.rename.field.Text() != "bad" {
		t.Fatalf("after a rejected Enter: EditingCell = %d,%d", row, col)
	}
	press(r, window.KeyTab, 0) // rejected again: stays
	if _, col := tb.EditingCell(); col != 2 {
		t.Fatal("Tab left a rejected cell")
	}
	press(r, window.KeyEscape, 0)
	if _, col := tb.EditingCell(); col != -1 || r.Focus() != Widget(tb.List()) {
		t.Fatalf("Escape: editing col %d, focus %T", col, r.Focus())
	}
	if data[1][2] != "c1" {
		t.Fatalf("cancelled cell = %q", data[1][2])
	}
	want := []string{"1,0=x", "1,2=bad", "1,2=bad"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("OnEdit calls %v, want %v", got, want)
	}
	// F2 edits the column last edited (2), Enter there commits nothing
	// when unchanged.
	press(r, window.KeyF2, 0)
	if _, col := tb.EditingCell(); col != 2 {
		t.Fatalf("F2 edits column %d, want 2", col)
	}
	press(r, window.KeyEnter, 0)
	if len(got) != 3 {
		t.Fatalf("an unchanged commit called OnEdit: %v", got)
	}
	// Tab past the last cell ends the edit.
	tb.EditCell(2, 2)
	press(r, window.KeyTab, 0)
	if _, col := tb.EditingCell(); col != -1 || r.Focus() != Widget(tb.List()) {
		t.Fatalf("Tab past the end: editing col %d, focus %T", col, r.Focus())
	}
}

func TestTableEditRefusals(t *testing.T) {
	var got []string
	tb, _, _ := tableEditFixture(t, &got)
	if tb.EditCell(0, 1) || tb.EditCell(9, 0) || tb.EditCell(0, 7) || tb.EditCell(-1, 0) {
		t.Fatal("EditCell opened a ReadOnly or missing cell")
	}
	tb.Columns[2].Hidden = true
	if tb.EditCell(0, 2) {
		t.Fatal("EditCell opened a hidden column")
	}
	tb.Columns[2].Hidden = false
	if !tb.EditCell(0, 2) {
		t.Fatal("EditCell refused an editable cell")
	}
	tb.ShowColumn(2, false) // hiding it drops the edit
	if _, col := tb.EditingCell(); col != -1 {
		t.Fatal("hiding the column left its editor open")
	}
	tb.ShowColumn(2, true)
	tb.OnEdit = nil
	if tb.EditCell(0, 0) {
		t.Fatal("EditCell without OnEdit")
	}
	if tb.list.EditingRow() != -1 {
		t.Fatal("EditingRow reports a cell edit")
	}
}

func TestTableEditMouse(t *testing.T) {
	var got []string
	tb, r, data := tableEditFixture(t, &got)
	other := NewButton("x", nil)
	r.SetContent(Column(tb, other))
	r.Layout()
	activated := 0
	tb.List().OnActivate = func(int) { activated++ }
	h := tb.headerH()
	rowY := h + tb.list.rowH()*1.5 // row 1
	x2 := tb.colRect(2, 1)
	cx := x2.X + x2.W/2
	wr := tb.WindowRect()
	click(r, wr.X+cx, wr.Y+rowY)
	click(r, wr.X+cx, wr.Y+rowY) // double click
	if row, col := tb.EditingCell(); row != 1 || col != 2 {
		t.Fatalf("double click: EditingCell = %d,%d", row, col)
	}
	if activated != 0 {
		t.Fatal("a double click on an editable cell activated the row")
	}
	f := tb.list.rename.field
	fr := f.WindowRect()
	if fr.X < wr.X+x2.X-1 || fr.X+fr.W > wr.X+x2.X+x2.W+1 {
		t.Fatalf("editor %v outside its column %v", fr, x2)
	}
	if f.Label != englishStrings.EditCell {
		t.Fatalf("untitled column's editor is named %q", f.Label)
	}
	typeText(r, "new")
	p := other.WidgetBase().WindowRect()
	click(r, p.X+p.W/2, p.Y+p.H/2) // click away commits
	if data[1][2] != "new" {
		t.Fatalf("click away: cell = %q", data[1][2])
	}
	// A double click on the ReadOnly column activates as before.
	x1 := tb.colRect(1, 1)
	click(r, wr.X+x1.X+x1.W/2, wr.Y+rowY)
	click(r, wr.X+x1.X+x1.W/2, wr.Y+rowY)
	if activated != 1 {
		t.Fatalf("double click on a ReadOnly cell: activated %d", activated)
	}
	if _, col := tb.EditingCell(); col != -1 {
		t.Fatal("double click on a ReadOnly cell edited it")
	}
	// Clicking away with a rejected text drops it.
	tb.EditCell(0, 0)
	typeText(r, "bad")
	click(r, p.X+p.W/2, p.Y+p.H/2)
	if _, col := tb.EditingCell(); col != -1 || data[0][0] != "a0" {
		t.Fatalf("rejected click away: editing %d, cell %q", col, data[0][0])
	}
}

func TestTableEditAccess(t *testing.T) {
	var got []string
	tb, r, _ := tableEditFixture(t, &got)
	tb.EditCell(2, 0)
	tree := r.AccessTree("t")
	n := tree.Nodes[tree.Focus]
	if n == nil || n.Role != a11y.RoleTextField || n.Name != "A" || n.Text == nil || n.Text.Value != "a2" {
		t.Fatalf("focused node %+v", n)
	}
	if p := a11y.Check(tree); len(p) != 0 {
		t.Fatalf("a11y.Check: %v", p)
	}
}

func TestTableEditRTL(t *testing.T) {
	var got []string
	tb, r, _ := tableEditFixture(t, &got)
	tb.SetDirection(DirRTL)
	r.Layout()
	tb.EditCell(0, 0)
	r.Layout()
	f := tb.list.rename.field.WidgetBase().rect
	c := tb.colRect(0, 1)
	if f.X != c.X || f.W != c.W || c.X < tb.rect.W/2 {
		t.Fatalf("RTL editor at %v, column 0 at %v", f, c)
	}
}

// OnEdit that ends the edit itself, opens another cell or moves the
// focus is called once, and its answer stands.
func TestTableEditReentrant(t *testing.T) {
	var got []string
	tb, r, data := tableEditFixture(t, &got)
	other := NewButton("x", nil)
	r.Content().WidgetBase().Add(other)
	r.Layout()
	calls := 0
	store := tb.OnEdit
	tb.OnEdit = func(row, col int, s string) bool {
		calls++
		if calls > 5 {
			t.Fatal("OnEdit re-entered")
		}
		tb.EndEdit(true)
		return store(row, col, s)
	}
	tb.EditCell(0, 0)
	typeText(r, "x")
	press(r, window.KeyEnter, 0)
	if calls != 1 || data[0][0] != "x" {
		t.Fatalf("EndEdit in OnEdit: %d calls, cell %q", calls, data[0][0])
	}
	if _, col := tb.EditingCell(); col != -1 {
		t.Fatal("editor still open")
	}

	calls = 0
	tb.OnEdit = func(row, col int, s string) bool {
		calls++
		if calls > 5 {
			t.Fatal("OnEdit re-entered")
		}
		ok := store(row, col, s)
		tb.EditCell(row+1, col)
		return ok
	}
	tb.EditCell(0, 0)
	typeText(r, "y")
	press(r, window.KeyTab, 0) // OnEdit's EditCell wins over Tab's step
	if row, col := tb.EditingCell(); calls != 1 || data[0][0] != "y" || row != 1 || col != 0 {
		t.Fatalf("EditCell in OnEdit: %d calls, cell %q, editing %d,%d", calls, data[0][0], row, col)
	}
	tb.EndEdit(false)

	calls = 0
	tb.OnEdit = func(row, col int, s string) bool {
		calls++
		other.Focus()
		return store(row, col, s)
	}
	tb.EditCell(0, 2)
	typeText(r, "z")
	press(r, window.KeyEnter, 0)
	if _, col := tb.EditingCell(); calls != 1 || data[0][2] != "z" || col != -1 || r.Focus() != Widget(other) {
		t.Fatalf("focus move in OnEdit: %d calls, cell %q, editing col %d, focus %T", calls, data[0][2], col, r.Focus())
	}
}

// Tab walks the columns in the order they are shown.
func TestTableEditReordered(t *testing.T) {
	var got []string
	tb, r, _ := tableEditFixture(t, &got)
	tb.Columns[1].ReadOnly = false
	tb.SetColumnOrder([]int{2, 0, 1})
	r.Layout()
	tb.List().Select(0)
	press(r, window.KeyEnter, 0) // first editable in shown order
	if row, col := tb.EditingCell(); row != 0 || col != 2 {
		t.Fatalf("Enter edits %d,%d, want 0,2", row, col)
	}
	steps := [][2]int{{0, 0}, {0, 1}, {1, 2}}
	for _, w := range steps {
		press(r, window.KeyTab, 0)
		if row, col := tb.EditingCell(); row != w[0] || col != w[1] {
			t.Fatalf("Tab to %d,%d, want %v", row, col, w)
		}
	}
	press(r, window.KeyTab, window.ModShift)
	if row, col := tb.EditingCell(); row != 0 || col != 1 {
		t.Fatalf("Shift+Tab to %d,%d, want 0,1", row, col)
	}
}

// A TreeTable's tree column editor leaves the indent and arrow uncovered.
func TestTreeTableEditTreeColumn(t *testing.T) {
	tt := treeTableNew()
	var got []string
	tt.OnEdit = func(row, col int, s string) bool { got = append(got, s); return true }
	r, _ := newTestRoot(t, 400, 300, tt)
	r.Layout()
	tt.Tree().SetExpanded(0, true)
	r.Layout()
	tt.List().Focus()
	if !tt.EditCell(1, 0) {
		t.Fatal("EditCell refused the tree column")
	}
	r.Layout()
	f := tt.list.rename.field.WidgetBase().rect
	c := tt.colRect(0, 1)
	if f.X <= c.X || f.X+f.W > c.X+c.W+0.5 {
		t.Fatalf("tree column editor at %v, column at %v", f, c)
	}
	tt.EndEdit(false)
	tt.EditCell(1, 1)
	r.Layout()
	f = tt.list.rename.field.WidgetBase().rect
	c = tt.colRect(1, 1)
	if f.X != c.X || f.W != c.W {
		t.Fatalf("plain column editor at %v, column at %v", f, c)
	}
}
