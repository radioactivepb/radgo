package widget

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

type part struct {
	id    int
	name  string
	count int
}

func partKey(p part) int { return p.id }

func partCell(p part, col int) string {
	if col == 0 {
		return p.name
	}
	return fmt.Sprint(p.count)
}

var parts = []part{{1, "Bolt", 10}, {2, "Cap", 2}, {3, "axle", 2}, {4, "Disc", 9}}

func partTable(t testing.TB) (*TableOf[part, int], *Root) {
	tb := NewTableOf([]TableColumn{{Title: "Name"}, {Title: "Count"}}, partKey, partCell)
	tb.List().Multi = true
	tb.SetItems(parts)
	r, _ := newTestRoot(t, 300, 200, tb)
	r.Frame()
	return tb, r
}

func ids(items []part) string {
	var b strings.Builder
	for _, p := range items {
		fmt.Fprint(&b, p.id)
	}
	return b.String()
}

// A click on a header sorts by Compare, or by the cells without it, keeps
// equal items in their own order both ways, and shows the arrow.
func TestTableOfSort(t *testing.T) {
	for _, typed := range []bool{false, true} {
		tb, r := partTable(t)
		if typed {
			tb.Compare = func(col int, a, b part) int {
				if col == 0 {
					return cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
				}
				return cmp.Compare(a.count, b.count)
			}
		}
		header := func(col int) { c := tb.colRect(col, 10); click(r, c.X+c.W/2, 10) }
		for i, step := range []struct {
			col  int
			asc  bool
			want string
		}{
			{1, true, "2341"}, {1, false, "1423"}, {0, true, "3124"}, {1, true, "2341"}, {0, true, "3124"}, {0, false, "4213"},
		} {
			header(step.col)
			if col, asc := tb.SortColumn(); col != step.col || asc != step.asc || ids(tb.Items()) != step.want {
				t.Errorf("typed %v, step %d: column %d, ascending %v, items %s, want %s", typed, i, col, asc, ids(tb.Items()), step.want)
			}
			if got := tb.Cell(0, 0); got != tb.Item(0).name {
				t.Errorf("row 0 shows %q", got)
			}
		}
		tb.SetSortColumn(-1, false)
		if got := ids(tb.Items()); got != "1234" {
			t.Errorf("unsorted: %s", got)
		}
		if ids(parts) != "1234" {
			t.Error("the caller's slice was sorted")
		}
	}
}

// Without Compare, cells go numbers by value, then text, then empty ones,
// which stay last in both directions.
func TestTableOfCellOrder(t *testing.T) {
	tb := NewTableOf([]TableColumn{{}}, func(s string) string { return s }, func(s string, _ int) string { return s })
	tb.SetItems([]string{"b", "", "10", "nan", "B", "9", "-2.5", "inf", "a", "1e3"})
	tb.SetSortColumn(0, true)
	if got := strings.Join(tb.Items(), " "); got != "-2.5 9 10 1e3 a B b inf nan " {
		t.Errorf("ascending %q", got)
	}
	tb.SetSortColumn(0, false)
	if got := strings.Join(tb.Items(), " "); got != "nan inf b B a 1e3 10 9 -2.5 " {
		t.Errorf("descending %q", got)
	}
}

// The selection, the cursor and the anchor of a Shift range stay on their
// items through a sort, new items and a filter, without OnSelect; what the
// filter hides is not selected any more.
func TestTableOfSelection(t *testing.T) {
	tb, _ := partTable(t)
	l := tb.List()
	calls := 0
	l.OnSelect = func() { calls++ }
	l.SetSelected([]int{3, 1}) // Disc, with the cursor, and Cap
	check := func(what, want string, cursor int) {
		t.Helper()
		if got := ids(tb.SelectedItems()); got != want || tb.Item(l.cursor).id != cursor || l.anchor != l.cursor {
			t.Errorf("%s: selected %s, want %s; cursor on %d, want %d", what, got, want, tb.Item(l.cursor).id, cursor)
		}
	}
	tb.SetSortColumn(1, true)
	check("sorted", "24", 4)
	// The same records anew, with other values, one gone and one more.
	tb.SetItems([]part{{9, "New", 1}, {4, "Disc", 1}, {2, "Cap", 50}, {1, "Bolt", 7}})
	check("reloaded", "42", 4)
	tb.Filter = func(p part) bool { return p.id != 4 }
	tb.Refresh()
	check("filtered", "2", 2)
	tb.Filter = nil
	tb.Refresh()
	check("unfiltered", "2", 2)
	if v, ok := tb.SelectedItem(); !ok || v.count != 50 {
		t.Errorf("SelectedItem %v %v", v, ok)
	}
	if tb.RowOf(2) != l.SelectedIndex() || tb.RowOf(3) != -1 {
		t.Errorf("RowOf: %d and %d", tb.RowOf(2), tb.RowOf(3))
	}
	tb.SetItems(nil)
	if _, ok := tb.SelectedItem(); ok || l.Count() != 0 || tb.Item(0).id != 0 || tb.Cell(0, 0) != "" {
		t.Error("rows left without items")
	}
	if calls != 0 {
		t.Errorf("OnSelect called %d times", calls)
	}
}

// Items that share a key are told apart by their order, whatever the rows'.
func TestTableOfSameKeys(t *testing.T) {
	tb := NewTableOf([]TableColumn{{}}, func(p part) int { return 0 }, partCell)
	tb.SetItems(parts)
	tb.List().Select(0)
	tb.SetSortColumn(0, false)
	tb.SetItems(parts)
	tb.Refresh()
	if v, _ := tb.SelectedItem(); v.id != 1 {
		t.Errorf("the selection went to %v", v)
	}
}

// The view stays where it is when items come and go or are sorted, also
// with the cursor in it.
func TestTableOfView(t *testing.T) {
	tb, r := partTable(t)
	var many []part
	for i := range 500 {
		many = append(many, part{i, fmt.Sprint("p", i), (i * 7) % 500})
	}
	tb.SetItems(many)
	tb.List().Select(300)
	r.Frame()
	off := tb.list.s.off.Y
	tb.SetItems(slices.Clone(many))
	tb.SetSortColumn(1, true)
	if r.Frame(); off == 0 || tb.list.s.off.Y != off {
		t.Errorf("the view moved from %v to %v", off, tb.list.s.off.Y)
	}
	if v, _ := tb.SelectedItem(); v.id != 300 {
		t.Errorf("selected %v", v)
	}
}

// A press whose OnSelect sorts, reloads or removes the items clicks the one
// pressed, or none (PR 810).
func TestTableOfClickFollowsItem(t *testing.T) {
	for _, tc := range []struct {
		change string
		do     func(tb *TableOf[part, int])
		want   int
	}{
		{"sort", func(tb *TableOf[part, int]) { tb.SetSortColumn(0, false) }, 1},
		{"reload", func(tb *TableOf[part, int]) {
			rev := slices.Clone(parts)
			slices.Reverse(rev)
			tb.SetItems(rev)
		}, 1},
		{"remove", func(tb *TableOf[part, int]) { tb.SetItems(append([]part{{8, "x", 0}}, parts[1:]...)) }, 0},
		{"filter", func(tb *TableOf[part, int]) {
			tb.Filter = func(p part) bool { return p.id != 1 }
			tb.Refresh()
		}, 0},
	} {
		tb, r := partTable(t)
		tb.Columns[0].Clickable = true
		tb.List().OnSelect = func() { tc.do(tb) }
		got := 0
		tb.OnCellClick = func(row, _ int) { got = tb.Item(row).id }
		click(r, 20, tb.headerH()+5)
		if got != tc.want {
			t.Errorf("%s: clicked %d, want %d", tc.change, got, tc.want)
		}
	}
}

// A drag of rows goes on with its items when they are sorted under it, and
// so does a drop that waits for its data.
func TestTableOfDragFollowsItem(t *testing.T) {
	tb, _ := partTable(t)
	l := tb.List()
	l.dnd.outRows = []int{0, 3}
	d := &Drag{}
	l.dnd.held.hold(d, DropAt{Index: 0, On: true}, window.DragCopy, 4)
	tb.sortBy(1)
	tb.sortBy(1) // 1423
	tb.sortBy(0) // 3124
	if !slices.Equal(l.dnd.outRows, []int{1, 3}) || l.dnd.held.gone || l.dnd.held.at.Index != 1 {
		t.Errorf("rows %v, drop at %+v", l.dnd.outRows, l.dnd.held)
	}
}

// An open editor goes with its item, and a commit that sorts the row away
// goes on from where the row is now.
func TestTableOfEdit(t *testing.T) {
	tb, r := partTable(t)
	data := slices.Clone(parts)
	tb.SetSortColumn(0, true) // 3124
	tb.OnEdit = func(row, col int, s string) bool {
		i := slices.IndexFunc(data, func(p part) bool { return p.id == tb.Item(row).id })
		data[i].name = s
		tb.SetItems(data)
		return true
	}
	tb.List().Focus()
	tb.EditCell(0, 0)
	typeText(r, "zz")
	tb.SetItems(data) // reloaded while typing
	tb.SetSortColumn(0, false)
	if row, _ := tb.EditingCell(); row != 3 || tb.list.rename.field.Text() != "zz" {
		t.Fatalf("the editor is on row %d", row)
	}
	press(r, window.KeyTab, 0)
	if row, col := tb.EditingCell(); tb.Item(row).id != 3 || col != 1 || ids(tb.Items()) != "3421" {
		t.Errorf("after Tab: editing row %d column %d of %s", row, col, ids(tb.Items()))
	}
	tb.SetItems(data[:2])
	if row, _ := tb.EditingCell(); row != -1 {
		t.Errorf("the editor outlived its item, on row %d", row)
	}
}

// TextFilter finds every word in any shown column.
func TestTableOfTextFilter(t *testing.T) {
	tb, _ := partTable(t)
	for _, tc := range []struct{ q, want string }{
		{"", "1234"}, {"  ", "1234"}, {"A", "23"}, {"2 ca", "2"}, {"cap 9", ""}, {"2", "23"},
	} {
		tb.Filter = tb.TextFilter(tc.q)
		tb.Refresh()
		if got := ids(tb.Items()); got != tc.want {
			t.Errorf("%q keeps %s, want %s", tc.q, got, tc.want)
		}
	}
	tb.Columns[1].Hidden = true
	tb.Filter = tb.TextFilter("2")
	if tb.Refresh(); len(tb.Items()) != 0 {
		t.Error("found text in a hidden column")
	}
}

// Saved sorting is restored through Table, as for any table, and the header
// a screen reader clicks sorts.
func TestTableOfStateAndAccess(t *testing.T) {
	tb, r := partTable(t)
	k := NewStateKeeper(SavedState{Tables: map[string]SavedTable{"t": {Sorted: true, SortColumn: 1}}})
	k.Table("t", tb.Table)
	if got := ids(tb.Items()); got != "1423" {
		t.Errorf("restored as %s", got)
	}
	for _, n := range r.AccessTree("w").Nodes {
		if n.Role == a11y.RoleColumnHeader && n.Name == "Name" {
			r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.DoAction, Action: a11y.Click})
		}
	}
	if got := ids(tb.Items()); got != "3124" {
		t.Errorf("sorted by a screen reader as %s", got)
	}
}

func BenchmarkTableOfSort(b *testing.B) {
	items := make([]part, 100000)
	for i := range items {
		items[i] = part{i, fmt.Sprint("p", i*7919%100000), i * 31 % 1000}
	}
	tb := NewTableOf([]TableColumn{{}, {}}, partKey, partCell)
	tb.SetItems(items)
	for i := range b.N {
		tb.SetSortColumn(i%2, true)
	}
}

// A filter that takes the row with the cursor away leaves a table with
// nothing selected at its first row: Down selects that one, not the next.
func TestTableOfDownAfterFilter(t *testing.T) {
	tb, r := partTable(t)
	tb.List().Multi = false
	click(r, 20, tb.headerH()+5)
	tb.Filter = func(p part) bool { return p.id > 2 }
	tb.Refresh()
	press(r, window.KeyDown, 0)
	if got := ids(tb.SelectedItems()); got != "3" {
		t.Errorf("Down selected %q, want 3", got)
	}
}

// Rows the user moves stay selected wherever the sorting puts them, also
// if the app moves nothing.
func TestTableOfMoveKeepsItems(t *testing.T) {
	tb, r := partTable(t)
	data := slices.Clone(parts)
	l := tb.List()
	l.Reorderable = true
	moves := true
	l.OnMove = func(rows []int, to int) {
		if moves {
			MoveRows(data, rows, to)
			tb.SetItems(data)
		}
	}
	alt := func(k window.Key, want, sel string) {
		t.Helper()
		press(r, k, window.ModAlt)
		if got, s := ids(tb.Items()), ids(tb.SelectedItems()); got != want || s != sel || !l.IsSelected(l.cursor) {
			t.Errorf("rows %s with %s selected, cursor %d; want %s with %s", got, s, l.cursor, want, sel)
		}
	}
	l.Focus()
	l.SetSelected([]int{0, 1})
	alt(window.KeyDown, "3124", "12")
	moves = false
	alt(window.KeyDown, "3124", "12")
	moves = true
	tb.SetSortColumn(0, true) // 3124 by name
	l.Select(1)
	alt(window.KeyDown, "3124", "1")
	tb.SetSortColumn(-1, true)
	l.OnMove = func([]int, int) { tb.SetItems(parts[1:]) }
	l.Select(tb.RowOf(1))
	press(r, window.KeyUp, window.ModAlt)
	press(r, window.KeyDown, window.ModAlt)
	if got := ids(tb.SelectedItems()); strings.Contains(got, "1") {
		t.Errorf("a removed item is selected: %s", got)
	}
}
