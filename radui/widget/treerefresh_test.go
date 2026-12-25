package widget

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// rowPoint returns a point of row i of l, in window coordinates, clear
// of a tree's arrows and boxes; f is how far down the row.
func rowPoint(l *List, i int, f float64) gfx.Point {
	y, h := l.rowSpan(i)
	wr := l.WindowRect()
	return gfx.Point{X: wr.X + 150, Y: wr.Y + y - l.s.off.Y + f*h}
}

// dragRow drags row from to the point f down row to.
func dragRow(r *Root, l *List, from, to int, f float64) {
	p, q := rowPoint(l, from, 0.5), rowPoint(l, to, f)
	move(r, p.X, p.Y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: p.X, Y: p.Y})
	move(r, q.X, q.Y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: q.X, Y: q.Y})
}

func leafTree(t *testing.T, roots ...string) (*Root, *Tree[string]) {
	tr := NewTree(roots, func(string) []string { return nil }, func(n string) string { return n })
	r := NewRoot(newTestHost(300, 300), testTheme(t, Light))
	r.SetContent(tr)
	r.Frame()
	return r, tr
}

func nodeAt(tr *Tree[string], i int) string {
	if i < 0 || i >= len(tr.flat) {
		return ""
	}
	return tr.flat[i].node
}

// Refresh keeps the cursor and the Shift-range anchor on their nodes,
// as it does the selection (#323).
func TestTreeRefreshKeepsCursor(t *testing.T) {
	r, tr := leafTree(t, "a", "b", "c", "d")
	tr.Multi = true
	var activated []string
	tr.OnActivate = func(i int) { activated = append(activated, nodeAt(tr, i)) }
	p := rowPoint(&tr.List, 1, 0.5)
	click(r, p.X, p.Y) // b
	tr.SetRoots([]string{"new", "a", "b", "c", "d"})
	press(r, window.KeyEnter, 0)
	if !slices.Equal(activated, []string{"b"}) {
		t.Errorf("Enter activated %q, want b", activated)
	}
	tr.SetRoots([]string{"c", "a", "b", "d"}) // the anchor is b
	press(r, window.KeyDown, window.ModShift)
	if got := tr.SelectedNodes(); !slices.Equal(got, []string{"b", "d"}) {
		t.Errorf("Shift+Down after a refresh selected %q, want b d", got)
	}
	// With the cursor's node gone (d), the first selected row has it.
	tr.SetRoots([]string{"x", "a", "b"})
	if nodeAt(tr, tr.cursor) != "b" || nodeAt(tr, tr.anchor) != "b" {
		t.Errorf("cursor on %q, anchor on %q, want b", nodeAt(tr, tr.cursor), nodeAt(tr, tr.anchor))
	}
	tr.SetRoots([]string{"x", "a"}) // and row 0 with nothing selected
	if tr.cursor != 0 || tr.anchor != 0 {
		t.Errorf("cursor %d, anchor %d, want 0", tr.cursor, tr.anchor)
	}
	tr.SetRoots(nil)
	tr.SetRoots([]string{"a"})
	if tr.cursor != 0 || len(tr.Selected()) != 0 {
		t.Errorf("after empty: cursor %d, selected %v", tr.cursor, tr.Selected())
	}
}

// Following its node does not scroll the view, and the row a screen
// reader has the focus on stays the same one (#323).
func TestTreeRefreshCursorNoScroll(t *testing.T) {
	var roots []string
	for i := range 100 {
		roots = append(roots, strconv.Itoa(i))
	}
	for _, variable := range []bool{false, true} {
		r, tr := leafTree(t, roots...)
		tr.SetVariableHeight(variable)
		p := rowPoint(&tr.List, 2, 0.5)
		click(r, p.X, p.Y)
		r.Frame()
		focus := r.AccessTree("w").Focus
		off := tr.s.off.Y
		tr.SetRoots(append([]string{"x", "y", "z"}, roots...)) // 2 stays in view
		r.Frame()
		if got := r.AccessTree("w").Focus; got != focus || tr.s.off.Y != off {
			t.Errorf("variable %v: screen reader focus went from %d to %d", variable, focus, got)
		}
		tr.SetRoots(append(slices.Clone(roots[50:]), roots[:50]...))
		r.Frame()
		if nodeAt(tr, tr.cursor) != "2" || tr.s.off.Y != off {
			t.Errorf("variable %v: cursor on %q, scrolled from %v to %v", variable, nodeAt(tr, tr.cursor), off, tr.s.off.Y)
		}
	}
}

// SetExpanded keeps a Shift range's anchor on its node, and a collapse
// that hides the cursor's node leaves the cursor on its row.
func TestTreeExpandCursorAndAnchor(t *testing.T) {
	kids := map[string][]string{"a": {"a1", "a2"}}
	tr := NewTree([]string{"a", "b", "c", "d"}, func(n string) []string { return kids[n] }, func(n string) string { return n })
	tr.Multi = true
	tr.SetExpanded("a", true)
	r := NewRoot(newTestHost(300, 300), testTheme(t, Light))
	r.SetContent(tr)
	r.Frame()
	p := rowPoint(&tr.List, 3, 0.5)
	click(r, p.X, p.Y) // b
	press(r, window.KeyDown, window.ModShift)
	tr.SetExpanded("a", false)
	if nodeAt(tr, tr.anchor) != "b" || nodeAt(tr, tr.cursor) != "c" {
		t.Errorf("anchor %q, cursor %q, want b c", nodeAt(tr, tr.anchor), nodeAt(tr, tr.cursor))
	}
	tr.SetExpanded("a", true)
	tr.Select(2) // a2
	tr.SetExpanded("a", false)
	if tr.cursor != 2 || tr.anchor != 2 {
		t.Errorf("cursor %d, anchor %d, want row 2", tr.cursor, tr.anchor)
	}
}

// A Tree's selection stands after a move: row arithmetic selected a
// child of the dragged folder (#323).
func TestTreeReorderKeepsNode(t *testing.T) {
	roots := []string{"A", "B", "C"}
	kids := map[string][]string{"A": {"a1", "a2"}}
	tr := NewTree(roots, func(n string) []string { return kids[n] }, func(n string) string { return n })
	tr.Reorderable, tr.Multi = true, true
	order := []string{"B", "C", "A"}
	tr.OnMove = func([]int, int) { tr.SetRoots(order) }
	r := NewRoot(newTestHost(300, 300), testTheme(t, Light))
	r.SetContent(tr)
	tr.SetExpanded("A", true)
	r.Frame()
	dragRow(r, &tr.List, 0, 4, 0.9)
	if got := tr.SelectedNodes(); !slices.Equal(got, []string{"A"}) || nodeAt(tr, tr.cursor) != "A" || nodeAt(tr, tr.anchor) != "A" {
		t.Errorf("rows %v: selected %q, cursor %q, want A", tr.rowNodes(), got, nodeAt(tr, tr.cursor))
	}
	// Alt+Up on a cursor row outside the selection selects what moved.
	press(r, window.KeyHome, 0)                 // B
	press(r, window.KeyDown, window.ModPrimary) // the cursor alone to C
	order = []string{"C", "B", "A"}
	press(r, window.KeyUp, window.ModAlt)
	if got := tr.SelectedNodes(); !slices.Equal(got, []string{"C"}) || nodeAt(tr, tr.cursor) != "C" {
		t.Errorf("rows %v: selected %q, cursor %q, want C", tr.rowNodes(), got, nodeAt(tr, tr.cursor))
	}
	// A move the app turns down leaves the selection alone.
	tr.OnMove = nil
	press(r, window.KeyDown, window.ModAlt)
	if got := tr.SelectedNodes(); !slices.Equal(got, []string{"C"}) {
		t.Errorf("selected %q, want C", got)
	}
}

// OnMove that leaves fewer rows leaves no rows selected that don't
// exist (#323).
func TestListMoveFewerRows(t *testing.T) {
	l := NewList(5, func(i int) string { return strconv.Itoa(i) })
	l.Reorderable, l.Multi = true, true
	l.OnMove = func([]int, int) { l.SetCount(2) }
	r := NewRoot(newTestHost(300, 300), testTheme(t, Light))
	r.SetContent(l)
	r.Frame()
	l.Focus()
	l.Select(1)
	press(r, window.KeyDown, window.ModShift) // rows 1 and 2
	press(r, window.KeyDown, window.ModAlt)
	if got := l.Selected(); l.Count() != 2 || slices.ContainsFunc(got, func(i int) bool { return i >= 2 }) || l.cursor >= 2 {
		t.Errorf("selected %v, cursor %d of 2 rows", got, l.cursor)
	}
}

// A ListOf whose OnMove sets the items in another order selects the
// moved item, and one whose items OnMove replaced selects the row (#323).
func TestListOfMoveSetItems(t *testing.T) {
	l := NewListOf([]string{"a", "b", "c", "d"}, nil)
	l.Reorderable = true
	r := NewRoot(newTestHost(300, 300), testTheme(t, Light))
	r.SetContent(l)
	r.Frame()
	l.Focus()
	var set []string
	l.List.OnMove = func([]int, int) { l.SetItems(set) }
	for _, c := range []struct {
		set  []string
		want string
	}{
		{[]string{"b", "a", "c", "d"}, "a"}, // as moved
		{[]string{"d", "c", "b", "a"}, "a"}, // the app re-sorts
		{[]string{"A", "B", "C", "D"}, "B"}, // new values: row 1
	} {
		l.SetItems([]string{"a", "b", "c", "d"})
		l.SelectItem("a")
		set = c.set
		press(r, window.KeyDown, window.ModAlt)
		if got := l.SelectedItems(); !slices.Equal(got, []string{c.want}) || l.Item(l.cursor) != c.want {
			t.Errorf("set %v: selected %v, cursor %q, want %s", c.set, got, l.Item(l.cursor), c.want)
		}
	}
}

// Tab goes on from the edited node when OnEdit sorts the tree.
func TestTreeTableTabAfterResort(t *testing.T) {
	type node struct{ name, note string }
	for _, key := range []window.Mods{0, window.ModShift} {
		a, b, c := &node{"b", "nb"}, &node{"c", "nc"}, &node{"d", "nd"}
		roots := []*node{a, b, c}
		tt := NewTreeTable([]TableColumn{{Title: "Name"}, {Title: "Note"}}, roots,
			func(*node) []*node { return nil },
			func(n *node, col int) string {
				if col == 0 {
					return n.name
				}
				return n.note
			})
		edited := b
		tt.OnEdit = func(row, col int, s string) bool {
			*[]*string{&edited.name, &edited.note}[col] = s
			slices.SortFunc(roots, func(x, y *node) int { return strings.Compare(x.name, y.name) })
			tt.Tree().SetRoots(roots)
			return true
		}
		r, _ := newTestRoot(t, 400, 300, tt)
		tt.List().Focus()
		col := 0
		if key != 0 {
			col = 1 // Shift+Tab from the note goes back to the name
			tt.OnEdit = func(row, col int, s string) bool {
				edited.name = "z" // the note's edit moves the row too
				slices.SortFunc(roots, func(x, y *node) int { return strings.Compare(x.name, y.name) })
				tt.Tree().SetRoots(roots)
				return true
			}
		}
		tt.EditCell(1, col)
		typeText(r, "z")
		press(r, window.KeyTab, key)
		row, at := tt.EditingCell()
		if at != 1-col || tt.Tree().Node(row) != edited {
			t.Fatalf("mods %v: editing row %d column %d, want the edited node's column %d", key, row, at, 1-col)
		}
	}
}

// folderTree is a Reorderable tree of an open folder A, holding a1 and
// the open folder a2, and a leaf B.
func folderTree(t *testing.T) (*Tree[string], *Root) {
	t.Helper()
	kids := map[string][]string{"A": {"a1", "a2"}, "a2": {"x"}}
	tr := NewTree([]string{"A", "B"}, func(s string) []string { return kids[s] }, func(s string) string { return s })
	tr.Reorderable = true
	r, _ := newTestRoot(t, 300, 300, tr)
	tr.SetExpandedNodes([]string{"A", "a2"}, true) // A a1 a2 x B
	r.Layout()
	return tr, r
}

func TestTreeMoveNotIntoItself(t *testing.T) {
	drag := func(tr *Tree[string], r *Root, from, to int, f float64) {
		y0, h := tr.rowSpan(from)
		y, _ := tr.rowSpan(to)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 100, Y: y0 + h/2})
		move(r, 100, y+f*h-1)
		move(r, 100, y+f*h)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: 100, Y: y + f*h})
	}
	moves := func(tr *Tree[string], into *[]string) {
		tr.OnMove = func(rows []int, to int) {
			p, top, i := tr.DropPlace(DropAt{Index: to})
			*into = append(*into, fmt.Sprintf("%s %q %v %d", tr.Node(rows[0]), p, top, i))
		}
	}

	// Alt+Down goes past all of an open folder.
	tr, r := folderTree(t)
	var got []string
	moves(tr, &got)
	tr.Focus()
	tr.Select(0)
	press(r, window.KeyDown, window.ModAlt)
	tr.Select(2) // a2, over x: on to after B
	press(r, window.KeyDown, window.ModAlt)
	if want := []string{`A "" true 2`, `a2 "" true 2`}; !slices.Equal(got, want) {
		t.Fatalf("Alt+Down moved %q, want %q", got, want)
	}

	// A drag offers no gap among what is in the folder, to the list's own
	// reorder or to drag and drop.
	for _, dnd := range []bool{false, true} {
		for _, f := range []float64{0.02, 0.5, 0.98} {
			for to := 1; to <= 3; to++ {
				if to == 3 && f > 0.25 {
					continue // past x: after all of A
				}
				tr, r = folderTree(t)
				got = nil
				moves(tr, &got)
				if dnd {
					tr.OnDragStart = func([]int) *Drag { return &Drag{} }
					tr.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragMove }
					tr.OnDrop = func(_ *Drag, at DropAt, _ window.DragAction) {
						t.Errorf("row %d at %v: dropped %+v into the moved folder", to, f, at)
					}
				}
				drag(tr, r, 0, to, f)
				if got != nil {
					t.Errorf("drag and drop %v, row %d at %v: moved %q", dnd, to, f, got)
				}
			}
		}
	}

	// A copy of a folder into itself is the app's to take or not.
	tr, r = folderTree(t)
	var copied []DropAt
	tr.OnDragStart = func([]int) *Drag { return &Drag{} }
	tr.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
	tr.OnDrop = func(_ *Drag, at DropAt, _ window.DragAction) { copied = append(copied, at) }
	drag(tr, r, 0, 1, 0.5)
	if len(copied) != 1 || copied[0] != (DropAt{Index: 1, On: true}) {
		t.Errorf("copy drop: %v", copied)
	}
}

// Right on an open folder with nothing in it stays there.
func TestTreeRightOnEmptyOpenFolder(t *testing.T) {
	tr := NewTree([]string{"empty", "next"}, func(string) []string { return nil }, func(s string) string { return s })
	tr.HasChildren = func(s string) bool { return s == "empty" }
	r, _ := newTestRoot(t, 300, 300, tr)
	tr.Focus()
	tr.Select(0)
	press(r, window.KeyRight, 0) // opens
	press(r, window.KeyRight, 0)
	if n := tr.SelectedNodes(); !slices.Equal(n, []string{"empty"}) {
		t.Fatalf("selected %v", n)
	}
}

func TestTreeSetExpandedNodes(t *testing.T) {
	var folders []int
	for i := range 200 {
		folders = append(folders, i*10)
	}
	asked := 0
	tr := NewTree(folders, func(n int) []int {
		asked++
		if n%10 != 0 {
			return nil
		}
		return []int{n + 1, n + 2}
	}, func(n int) string { return fmt.Sprint(n) })
	r, _ := newTestRoot(t, 300, 300, tr)
	var opened []int
	tr.OnExpand = func(n int, open bool) {
		if want := 600; open && tr.Count() != want {
			t.Fatalf("OnExpand with %d rows, want %d", tr.Count(), want)
		}
		opened = append(opened, n)
	}
	tr.Focus()
	tr.Select(5)
	r.Layout()
	asked = 0
	tr.SetExpandedNodes(folders, true)
	// One build of the rows asks for the children of 600 nodes; one
	// build a folder asked 100 times as often.
	if asked > 3*600 {
		t.Errorf("Children was called %d times", asked)
	}
	if tr.Count() != 600 || !slices.Equal(opened, folders) || !slices.Equal(tr.SelectedNodes(), []int{50}) {
		t.Fatalf("%d rows, %d calls of OnExpand, selected %v", tr.Count(), len(opened), tr.SelectedNodes())
	}
	opened = nil
	tr.SetExpandedNodes(folders, true)
	tr.SetExpandedNodes(folders[:2], false)
	if tr.Count() != 596 || !slices.Equal(opened, folders[:2]) {
		t.Fatalf("%d rows after closing two, OnExpand for %v", tr.Count(), opened)
	}
}
