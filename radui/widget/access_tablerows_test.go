package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
)

// A row is read as its shown columns in the order they are shown, also
// after the app moves, hides and shows columns, with cell nodes (Windows)
// and without.
func TestAccessTableRowFollowsColumns(t *testing.T) {
	texts := []string{"ann", "secret", "paris"}
	cols := func() []TableColumn { return []TableColumn{{Title: "Name"}, {Title: "Password"}, {Title: "City"}} }
	run := func(name string, cells bool, w Widget, tb *Table) {
		r, _ := newTestRoot(t, 300, 200, w)
		r.accCells = cells
		check := func(what, want string) {
			t.Helper()
			for _, n := range r.AccessTree("w").Nodes {
				if n.Role == a11y.RoleTableRow {
					if n.Name != want {
						t.Errorf("%s, cells %v, %s: the row is read as %q, want %q", name, cells, what, n.Name, want)
					}
					return
				}
			}
			t.Fatalf("%s, cells %v, %s: no row", name, cells, what)
		}
		check("at first", "ann, secret, paris")
		tb.MoveColumn(1, 0)
		check("moved", "secret, ann, paris")
		tb.ShowColumn(1, false)
		check("hidden", "ann, paris")
		tb.ShowColumn(1, true)
		check("shown", "secret, ann, paris")
		tb.Columns[2].Hidden = true
		tb.Invalidate()
		check("hidden by the app", "secret, ann")
	}
	for _, cells := range []bool{false, true} {
		tb := NewTable(cols(), 1, func(_, c int) string { return texts[c] })
		run("Table", cells, tb, tb)
		tt := NewTreeTable(cols(), []string{"x"}, func(string) []string { return nil }, func(_ string, c int) string { return texts[c] })
		run("TreeTable", cells, tt, &tt.Table)
	}
}
