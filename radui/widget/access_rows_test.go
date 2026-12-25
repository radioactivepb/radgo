package widget

import (
	"fmt"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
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
			if n.SetSize != 1000 || n.Pos < 1 || n.Name[:len(fmt.Sprint("a", n.Pos-1))] != fmt.Sprint("a", n.Pos-1) {
				t.Errorf("row %q is %d of %d", n.Name, n.Pos, n.SetSize)
			}
			if n.States&a11y.Offscreen != 0 {
				out++
			} else {
				in++
			}
			if last == nil || n.Pos > last.Pos {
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
	if out != 2*in+2 || last.Pos != 1000 {
		t.Errorf("%d rows in view and %d not, the last %d; want a page more on each side, and the ends", in, out, last.Pos)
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
		if len(open) != 8 || open[c.docs].ID != first[c.docs].ID || open[c.docs].Pos != 5 || open[c.src].ID != first[c.src].ID {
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
			if n.Pos == i+1 {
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

// widgetList is a list of n rows of widgets, a check box and a button each.
func widgetList(n int, name func(i int) string) *List {
	l := NewList(n, name)
	l.RowHeight = 24
	l.Row = func(i int, _ Widget) Widget {
		return Row(NewCheckbox(fmt.Sprint("task ", i), nil), NewButton("Edit", nil))
	}
	l.Grow = 1
	return l
}

// The rows of a list that are widgets are in list items, which on macOS
// also has those out of view around them and the ends, with a text to stop
// on (#272). Without the macOS adapter it has those in view, named by what
// is in them.
func TestAccessWidgetRows(t *testing.T) {
	l := widgetList(500, nil)
	r, _ := newTestRoot(t, 300, 240, Column(l))
	l.ScrollToRow(200)
	tr := r.AccessTree("w")
	first, last := l.visible()
	kids := find(tr, a11y.RoleList, "").Children
	if len(kids) != last-first {
		t.Errorf("without the macOS adapter the list has %d nodes for %d rows in view", len(kids), last-first)
	}
	for k, id := range kids {
		i := first + k
		if n, want := tr.Nodes[id], fmt.Sprintf("task %d, Edit", i); n.Role != a11y.RoleListItem || n.Name != want || n.Pos != i+1 || n.SetSize != 500 || len(n.Children) != 2 {
			t.Errorf("without the macOS adapter row %d is %+v", i, n)
		}
	}

	r.accMore, r.accCells, r.accTree = true, true, nil
	rows := func() map[int]*a11y.Node {
		tr = r.AccessTree("w")
		out := map[int]*a11y.Node{}
		last := 0
		for _, id := range find(tr, a11y.RoleList, "").Children {
			n := tr.Nodes[id]
			if n.Role != a11y.RoleListItem || n.SetSize != 500 || n.Pos <= last {
				t.Fatalf("after row %d: %+v", last, n)
			}
			last = n.Pos
			out[n.Pos-1] = n
		}
		return out
	}
	check := func(what string, l *List, name func(i int) string) map[int]*a11y.Node {
		t.Helper()
		all := rows()
		first, last := l.visible()
		for i, n := range all {
			var kids []string
			for _, id := range n.Children {
				kids = append(kids, tr.Nodes[id].Name)
			}
			in, want := i >= first && i < last, "[]"
			if in {
				want = fmt.Sprintf("[task %d Edit]", i)
			}
			if got := fmt.Sprint(kids); got != want || in != (n.States&a11y.Offscreen == 0) {
				t.Errorf("%s: row %d has %s, states %v; want %s", what, i, got, n.States, want)
			}
			if want := name(i); !in && n.Name != want {
				t.Errorf("%s: row %d is called %q, want %q", what, i, n.Name, want)
			}
		}
		page := last - first
		for i := max(first-page, 0); i < min(last+page, 500); i++ {
			if all[i] == nil {
				t.Errorf("%s: no row %d", what, i)
			}
		}
		if all[0] == nil || all[499] == nil {
			t.Errorf("%s: the ends are missing", what)
		}
		if len(all) > 3*page+3 {
			t.Errorf("%s: %d rows for %d in view", what, len(all), page)
		}
		return all
	}
	number := func(i int) string { return fmt.Sprint(i + 1) }
	all := check("numbers", l, number)
	if n := all[200]; n.Name != "" {
		t.Errorf("a row in view is called %q; its widgets say it", n.Name)
	}

	// VoiceOver's cursor goes to the first row out of view, and to the end.
	_, next := l.visible()
	id := all[next].ID
	for _, i := range []int{next, 499, 0} {
		r.HandleAccess(a11y.Request{Node: rows()[i].ID, Kind: a11y.ScrollIntoView})
		if n := check("scrolled", l, number)[i]; n.States&a11y.Offscreen != 0 || len(n.Children) != 2 {
			t.Errorf("row %d after the scroll: %+v", i, n)
		}
	}
	l.ScrollToRow(next)
	if n := rows()[next]; n.ID != id {
		t.Errorf("row %d was %d, now %d", next, id, n.ID)
	}
	r.HandleAccess(a11y.Request{Node: id, Kind: a11y.DoAction, Action: a11y.Click})
	if got := l.SelectedIndex(); got != next || rows()[next].States&a11y.Selected == 0 {
		t.Errorf("a click selects row %d, want %d", got, next)
	}

	// The keyboard's row keeps the focus when the view has left it.
	l.Focus()
	r.winFocus = true
	l.ScrollToRow(400)
	if all := rows(); all[next] == nil || tr.Focus != id {
		t.Errorf("the focus is on %d, want row %d, %d", tr.Focus, next, id)
	}

	l.Text = func(i int) string { return fmt.Sprint("Task ", i) }
	l.Refresh()
	all = check("text", l, l.Text)
	if n := all[400]; n.Name != "Task 400" {
		t.Errorf("a row in view with a text is called %q", n.Name)
	}
}

// Rows of widgets with nothing to say, headers and recycled rows, and a
// build after a change is the same as one from nothing, with the macOS
// adapter and without.
func TestAccessWidgetRowsChange(t *testing.T) {
	t.Run("macOS", func(t *testing.T) { testAccessWidgetRowsChange(t, true) })
	t.Run("other", func(t *testing.T) { testAccessWidgetRowsChange(t, false) })
}

func testAccessWidgetRowsChange(t *testing.T, mac bool) {
	l := NewList(300, nil)
	l.RowHeight = 24
	l.Grow = 1
	l.Row = func(i int, reuse Widget) Widget {
		if i == 3 {
			return Column()
		}
		lb, ok := reuse.(*Label)
		if !ok {
			lb = NewLabel("")
		}
		lb.SetText(fmt.Sprint("w", i))
		return lb
	}
	l.SetSectionHeaders([]int{0, 40, 200})
	r, _ := newTestRoot(t, 300, 240, Column(l))
	r.accMore = mac
	for step, do := range []func(){
		func() {},
		func() { l.ScrollToRow(30) }, // row 0 is pinned
		func() { l.ScrollToRow(150) },
		func() { l.RemoveRows(100, 20) },
		func() { l.Refresh() },
		func() { l.SetVariableHeight(true) },
		func() { l.ScrollToRow(5) },
		func() { l.SetCount(4) },
		func() { l.SetCount(0) },
		func() { l.SetCount(300) },
	} {
		do()
		inc := r.AccessTree("w")
		r.accTree = nil
		full := r.AccessTree("w")
		if !reflect.DeepEqual(inc.Nodes, full.Nodes) || inc.Focus != full.Focus {
			t.Fatalf("step %d: the tree after the change is not the one from nothing", step)
		}
		list := find(full, a11y.RoleList, "")
		seen := map[int]bool{}
		for _, id := range list.Children {
			n := full.Nodes[id]
			if n.Pos == 0 || seen[n.Pos] {
				t.Fatalf("step %d: %+v in the list", step, n)
			}
			seen[n.Pos] = true
			if head := l.IsSectionHeader(n.Pos - 1); head != (n.Role == a11y.RoleHeading) {
				t.Errorf("step %d: row %d is a %v", step, n.Pos, n.Role)
			}
			for _, k := range n.Children {
				if want := fmt.Sprint("w", n.Pos-1); full.Nodes[k].Name != want {
					t.Errorf("step %d: row %d has %q in it", step, n.Pos, full.Nodes[k].Name)
				}
			}
			if n.Name == "" && len(n.Children) == 0 {
				t.Errorf("step %d: row %d says nothing", step, n.Pos)
			}
		}
		if len(seen) == 0 != (l.count == 0) {
			t.Errorf("step %d: %d rows of %d", step, len(seen), l.count)
		}
	}
}

// Rows that run something when picked don't say how many they are, by which
// macOS shows a list as a table: a menu stays a list.
func TestAccessPickListStaysList(t *testing.T) {
	var cmds []Command
	for i := range 40 {
		cmds = append(cmds, Command{Title: fmt.Sprint("command ", i)})
	}
	p := NewCommandPalette(cmds)
	r, _ := newTestRoot(t, 400, 400, p)
	r.accMore = true
	n := 0
	for _, it := range r.AccessTree("w").Nodes {
		if it.Role == a11y.RoleListItem {
			n++
			if it.Pos == 0 || it.SetSize != 0 {
				t.Errorf("%q is row %d of %d, want one of unknown", it.Name, it.Pos, it.SetSize)
			}
		}
	}
	if n == 0 {
		t.Error("no commands")
	}
}

// Arrowing through rows or tiles of widgets moves a screen reader's focus
// and selection, on Linux and Windows too.
func TestAccessWidgetRowsSelection(t *testing.T) {
	mail := func(i int) string { return fmt.Sprint("mail ", i) }
	label := func(i int, reuse Widget) Widget {
		lb, ok := reuse.(*Label)
		if !ok {
			lb = NewLabel("")
		}
		lb.SetText(mail(i))
		return lb
	}
	l := NewList(20, mail)
	l.Row = label
	g := NewGridView(20, nil) // no Text: named by what is in them
	g.Tile = label
	for _, c := range []struct {
		w     Widget
		sel   func(int)
		key   window.Key
		items int
	}{{l, l.Select, window.KeyDown, 20}, {g, g.Select, window.KeyRight, 20}} {
		r, _ := newTestRoot(t, 400, 300, c.w)
		r.winFocus = true
		c.w.WidgetBase().Focus()
		c.sel(2)
		for i := 2; i < 4; i++ {
			tr := r.AccessTree("x")
			n := tr.Nodes[tr.Focus]
			if n.Role != a11y.RoleListItem || n.Name != mail(i) || n.Pos != i+1 || n.SetSize != c.items ||
				n.States&(a11y.Selected|a11y.Focused) != a11y.Selected|a11y.Focused {
				t.Fatalf("%T: the focus is %+v, want the selected item %d", c.w, n, i)
			}
			if len(n.Children) != 1 || tr.Nodes[n.Children[0]].Role != a11y.RoleLabel {
				t.Fatalf("%T: item %d has not its widget under it", c.w, i)
			}
			press(r, c.key, 0)
		}
		// A row whose widget changes its text changes its name with it.
		if c.w == Widget(g) { // named by what is in it
			g.tiles[4].(*Label).SetText("renamed")
			tr := r.AccessTree("x")
			if n := tr.Nodes[tr.Focus]; n.Name != "renamed" {
				t.Fatalf("after its label changed, the item is called %q", n.Name)
			}
		}
	}
}
