package widget

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
)

// A screen reader whose cursor goes from row to row finds the next one
// beyond the last in view, and scrolls to it (#249).
func TestAccessRowsOutOfView(t *testing.T) {
	tb := testTable(1000)
	r, _ := newTestRoot(t, 300, 200, tb)
	tb.List().ScrollToRow(500)
	count := func() (in, out int, last *a11y.Node) {
		tr := r.AccessTree("w")
		for _, n := range tr.Nodes {
			if n.Role != a11y.RoleTableRow {
				continue
			}
			if n.Rows != 1000 || n.Row < 1 || n.Name[:len(fmt.Sprint("a", n.Row-1))] != fmt.Sprint("a", n.Row-1) {
				t.Errorf("row %q is %d of %d", n.Name, n.Row, n.Rows)
			}
			if n.States&a11y.Offscreen != 0 {
				out++
			} else {
				in++
			}
			if last == nil || n.Row > last.Row {
				last = n
			}
			for _, id := range n.Children {
				if c := tr.Nodes[id]; (c.States^n.States)&a11y.Offscreen != 0 {
					t.Errorf("cell %q of %q: %v", c.Name, n.Name, c.States)
				}
			}
		}
		return in, out, last
	}
	if in, out, _ := count(); in == 0 || out != 0 {
		t.Errorf("%d rows in view and %d not, want only those in view", in, out)
	}
	r.accMore, r.accCells, r.accTree = true, true, nil
	in, out, last := count()
	if out != 2*in+2 || last.Row != 1000 {
		t.Errorf("%d rows in view and %d not, the last %d; want a page more on each side, and the ends", in, out, last.Row)
	}
	r.HandleAccess(a11y.Request{Node: last.Children[0], Kind: a11y.ScrollIntoView})
	n := r.AccessTree("w").Nodes[last.ID]
	if n == nil || n.Name != last.Name || n.States&a11y.Offscreen != 0 {
		t.Errorf("after the scroll %+v, want %q in view", n, last.Name)
	}
}

// A row of a tree keeps its ID when rows above it open and close, so that
// a screen reader's cursor stays on it.
func TestAccessTreeRowsKeepIDs(t *testing.T) {
	kids := map[string][]string{"src": {"a", "b", "same"}, "docs": {"c", "same"}}
	children := func(s string) []string { return kids[s] }
	tree := NewTree([]string{"src", "docs", "go.mod"}, children, func(s string) string { return s })
	tree.Grow = 1
	table := NewTreeTable([]TableColumn{{Title: "Name"}, {Title: "Size"}}, []string{"src", "docs", "go.mod"}, children,
		func(s string, c int) string { return fmt.Sprint(s, c) })
	table.Grow = 1
	r, _ := newTestRoot(t, 300, 600, Column(tree, table))
	r.accCells, r.accMore = true, true
	for _, c := range []struct {
		role         a11y.Role
		src, docs, b string
		is           func(s string) bool
	}{
		{a11y.RoleTreeItem, "src", "docs", "b", tree.Expanded},
		{a11y.RoleTableRow, "src0, src1", "docs0, docs1", "b0, b1", table.tree.Expanded},
	} {
		rows := func() map[string]*a11y.Node {
			out := map[string]*a11y.Node{}
			ids := map[uint64]bool{}
			for _, n := range r.AccessTree("w").Nodes {
				if n.Role != c.role {
					continue
				}
				if ids[n.ID] {
					t.Errorf("two rows are %d", n.ID)
				}
				ids[n.ID] = true
				name := n.Name
				for out[name] != nil {
					name += "'"
				}
				out[name] = n
			}
			return out
		}
		first := rows()
		if first[c.docs] == nil || first[c.src] == nil {
			t.Fatalf("rows %v", first)
		}
		act := func(name string, a a11y.Action) map[string]*a11y.Node {
			r.HandleAccess(a11y.Request{Node: rows()[name].ID, Kind: a11y.DoAction, Action: a})
			return rows()
		}
		open := act(c.docs, a11y.Expand) // before src, which moves it
		if !c.is("docs") || c.is("src") || len(open) != 5 {
			t.Fatalf("%v: docs opened: %v", c.role, open)
		}
		open = act(c.src, a11y.Expand)
		if len(open) != 8 || open[c.docs].ID != first[c.docs].ID || open[c.docs].Row != 5 || open[c.src].ID != first[c.src].ID {
			t.Errorf("%v: with src open docs is %+v, was %+v", c.role, open[c.docs], first[c.docs])
		}
		if act(c.docs, a11y.Collapse); c.is("docs") || !c.is("src") {
			t.Errorf("%v: collapse of docs reached another row", c.role)
		}
		// A row that comes back is a new one, not another's.
		closed := act(c.src, a11y.Collapse)
		if len(closed) != 3 || closed[c.docs].ID != first[c.docs].ID {
			t.Errorf("%v: closed again: %v", c.role, closed)
		}
		if again := act(c.src, a11y.Expand); again[c.b].ID == open[c.b].ID {
			t.Errorf("%v: the number of a row that was gone was used again", c.role)
		}
	}
}

// A request reaches the row it was made for when rows have moved or are
// gone since: a node in two places is two rows, and a scroll to a row out
// of view goes by its place, not its number.
func TestAccessTreeRequestRow(t *testing.T) {
	kids := map[string][]string{"top": {"x", "y"}, "a": {"same"}, "b": {"same"}}
	roots := []string{"top", "a", "b"}
	for i := range 60 {
		roots = append(roots, fmt.Sprint("n", i))
	}
	tree := NewTree(roots, func(s string) []string { return kids[s] }, func(s string) string { return s })
	tree.Grow = 1
	r, _ := newTestRoot(t, 300, 200, Column(tree))
	r.accMore = true
	row := func(i int) *a11y.Node {
		for _, n := range r.AccessTree("w").Nodes {
			if n.Row == i+1 {
				return n
			}
		}
		t.Fatalf("no row %d", i)
		return nil
	}
	do := func(n *a11y.Node, a a11y.Action) {
		r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.DoAction, Action: a})
	}
	for _, s := range []string{"b", "a", "top"} {
		tree.SetExpanded(s, true)
	}
	second := row(6) // top x y a same b same
	if second.Name != "same" || second.ID == row(4).ID {
		t.Fatalf("row 6 is %+v", second)
	}
	tree.SetExpanded("top", false)
	do(second, a11y.Click)
	if got := tree.SelectedIndex(); got != 4 { // top a same b same
		t.Errorf("a click on same under b picked row %d, want 4", got)
	}
	if again := row(4); again.ID != second.ID {
		t.Errorf("same under b was %d, now %d", second.ID, again.ID)
	}

	// Gone: nothing happens, also not to the same node elsewhere.
	tree.SetExpanded("b", false)
	tree.Select(0)
	do(second, a11y.Click)
	do(second, a11y.Focus)
	if got := tree.SelectedIndex(); got != 0 || r.focus == Widget(tree) {
		t.Errorf("a request for a row that is gone picked row %d, focus %v", got, r.focus)
	}

	// Numbers and places differ by now.
	first, last := tree.visible()
	n := row(last + 2)
	if n.States&a11y.Offscreen == 0 {
		t.Fatalf("row %d is in view", last+2)
	}
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.ScrollIntoView})
	if f, l := tree.visible(); f <= first || last+2 >= l || l > last+4 {
		t.Errorf("rows %d to %d in view after a scroll to row %d", f, l, last+2)
	}
	if now := row(last + 2); now.ID != n.ID || now.States&a11y.Offscreen != 0 {
		t.Errorf("the row scrolled to is %+v, was %+v", now, n)
	}
}

// A section header pinned at the top is in view, wherever its row is.
func TestAccessStickyHeaderInView(t *testing.T) {
	l := NewList(100, func(i int) string { return fmt.Sprint("line", i) })
	l.Grow = 1
	l.SetSectionHeaders([]int{0, 50})
	r, _ := newTestRoot(t, 300, 200, Column(l))
	r.accMore = true
	l.ScrollToRow(12)
	for _, n := range r.AccessTree("w").Nodes {
		if n.Name == "line0" {
			if n.States&a11y.Offscreen != 0 {
				t.Error("the pinned header is out of view")
			}
			return
		}
	}
	t.Error("no pinned header")
}
