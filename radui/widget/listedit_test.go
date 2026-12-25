package widget

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"

	"git.radon.win/radon/radgo/radui/window"
)

// renameNames are the rows of the rename and type-ahead tests.
var renameNames = []string{"apple", "Banana", "berry", "cherry", "blueberry", "date"}

// renameList returns a focused list of renameNames whose OnRename
// records the renames in got.
func renameList(t *testing.T, got *[]string) (*List, *Root) {
	t.Helper()
	l := NewList(len(renameNames), func(i int) string { return renameNames[i] })
	l.OnRename = func(i int, s string) { *got = append(*got, fmt.Sprintf("%d=%s", i, s)) }
	r, _ := newTestRoot(t, 300, 300, l)
	r.Layout()
	l.Focus()
	return l, r
}

// renameRowY is the middle of row i of an unscrolled list.
func renameRowY(l *List, i int) float64 { return float64(i)*l.rowH() + l.rowH()/2 }

func TestTypeAheadList(t *testing.T) {
	l, r := renameList(t, new([]string))
	now := time.Now()
	r.clock = func() time.Time { return now }
	sel := 0
	l.OnSelect = func() { sel++ }
	step := func(s string, want int) {
		t.Helper()
		typeText(r, s)
		if got := l.SelectedIndex(); got != want {
			t.Fatalf("after %q: selected %d, want %d", s, got, want)
		}
	}
	step("b", 1)  // Banana: case is ignored
	step("b", 2)  // the same letter again steps on: berry
	step("b", 4)  // blueberry
	step("b", 1)  // wraps to Banana
	step("e", 2)  // "be": berry, the next from the cursor
	step("z", 2)  // "bez": nothing matches, the selection stays
	if sel != 5 { // z changed nothing
		t.Fatalf("OnSelect called %d times, want 5", sel)
	}
	now = now.Add(2 * time.Second) // a pause starts a new search
	step("c", 3)
	now = now.Add(2 * time.Second)
	if typeText(r, " "); l.SelectedIndex() != 3 {
		t.Fatal("a space moved the selection")
	}
	l.NoTypeAhead = true
	now = now.Add(2 * time.Second)
	step("a", 3)
}

func TestTypeAheadTreeUsesRowLabel(t *testing.T) {
	kids := map[string][]string{"fruit": {"fig", "grape"}, "veg": {"kale"}}
	tr := NewTree([]string{"fruit", "veg"}, func(n string) []string { return kids[n] }, func(n string) string { return "#" + n })
	r, _ := newTestRoot(t, 300, 300, tr)
	tr.SetExpanded("fruit", true)
	r.Layout()
	tr.Focus()
	typeText(r, "#")
	typeText(r, "g")
	if n := tr.SelectedNodes(); len(n) != 1 || n[0] != "grape" {
		t.Fatalf("selected %v, want grape", n)
	}
}

func TestRenameF2EnterCommits(t *testing.T) {
	var got []string
	l, r := renameList(t, &got)
	l.Select(2)
	press(r, window.KeyF2, 0)
	if l.EditingRow() != 2 {
		t.Fatalf("EditingRow = %d, want 2", l.EditingRow())
	}
	f := l.rename.field
	if r.Focus() != Widget(f) || f.Text() != "berry" {
		t.Fatalf("focus %T, text %q", r.Focus(), f.Text())
	}
	typeText(r, "plum") // replaces the selected label
	press(r, window.KeyDown, 0)
	if l.SelectedIndex() != 2 {
		t.Fatal("Down in the editor moved the list")
	}
	press(r, window.KeyEnter, 0)
	if len(got) != 1 || got[0] != "2=plum" {
		t.Fatalf("OnRename calls %v", got)
	}
	if l.EditingRow() != -1 || r.Focus() != Widget(l) || len(l.Children()) != 0 {
		t.Fatalf("after commit: editing %d, focus %T, %d children", l.EditingRow(), r.Focus(), len(l.Children()))
	}
}

func TestRenameEscapeAndUnchanged(t *testing.T) {
	var got []string
	l, r := renameList(t, &got)
	l.BeginEdit(1)
	typeText(r, "x")
	press(r, window.KeyEscape, 0)
	l.BeginEdit(1)
	press(r, window.KeyEnter, 0) // unchanged
	if len(got) != 0 || l.EditingRow() != -1 {
		t.Fatalf("OnRename calls %v, editing %d", got, l.EditingRow())
	}
	if l.BeginEdit(99) || l.BeginEdit(-1) {
		t.Fatal("BeginEdit took a row that is not there")
	}
}

func TestRenameClickAwayCommits(t *testing.T) {
	var got []string
	l, r := renameList(t, &got)
	other := NewButton("x", nil)
	r.SetContent(Column(l, other))
	r.Layout()
	l.BeginEdit(0)
	typeText(r, "pear")
	p := other.WidgetBase().rect
	click(r, p.X+p.W/2, p.Y+p.H/2)
	if len(got) != 1 || got[0] != "0=pear" || l.EditingRow() != -1 {
		t.Fatalf("OnRename calls %v, editing %d", got, l.EditingRow())
	}
}

func TestRenameShrinkCancels(t *testing.T) {
	var got []string
	l, _ := renameList(t, &got)
	l.BeginEdit(5)
	l.SetCount(3)
	if l.EditingRow() != -1 || len(got) != 0 {
		t.Fatalf("editing %d, OnRename %v", l.EditingRow(), got)
	}
}

func TestRenameSlowClick(t *testing.T) {
	var got []string
	l, r := renameList(t, &got)
	now := time.Now()
	r.clock = func() time.Time { return now }
	y := renameRowY(l, 3)
	click(r, 50, y) // selects row 3
	r.lastClick.at = time.Time{}
	click(r, 60, y) // a second, separate click on the selected row
	if l.EditingRow() != -1 {
		t.Fatal("rename started before the delay")
	}
	now = now.Add(slowClickDelay + time.Millisecond)
	r.runTimers(now)
	if l.EditingRow() != 3 {
		t.Fatalf("EditingRow = %d after a slow click, want 3", l.EditingRow())
	}
	press(r, window.KeyEscape, 0)

	// A double click on the selected row activates and renames nothing.
	r.lastClick.at = time.Time{}
	click(r, 50, y)
	click(r, 50, y)
	now = now.Add(time.Second)
	r.runTimers(now)
	if l.EditingRow() != -1 {
		t.Fatal("a double click started a rename")
	}

	// Without OnRename a slow click does nothing.
	l.OnRename = nil
	r.lastClick.at = time.Time{}
	click(r, 60, y)
	now = now.Add(time.Second)
	r.runTimers(now)
	if l.EditingRow() != -1 {
		t.Fatal("slow click renamed without OnRename")
	}
}

func TestRenameTree(t *testing.T) {
	kids := map[string][]string{"docs": {"a.txt", "b.txt"}}
	tr := NewTree([]string{"docs", "zz"}, func(n string) []string { return kids[n] }, func(n string) string { return n })
	var got []string
	tr.OnRename = func(i int, s string) { got = append(got, tr.Node(i)+"="+s) }
	r, _ := newTestRoot(t, 300, 300, tr)
	tr.SetExpanded("docs", true)
	r.Layout()
	tr.Focus()
	tr.SelectNode("docs")
	press(r, window.KeyF2, 0)
	if tr.EditingRow() != 0 {
		t.Fatalf("EditingRow = %d", tr.EditingRow())
	}
	f := tr.rename.field
	if f.Bounds().W >= tr.Bounds().W || f.WidgetBase().rect.X <= 0 {
		t.Fatalf("editor at %v, want it over the label", f.WidgetBase().rect)
	}
	press(r, window.KeyLeft, 0) // moves the caret, never collapses
	if !tr.Expanded("docs") {
		t.Fatal("Left in the editor collapsed the node")
	}
	tr.EndEdit(false)

	// The edit follows its node when rows above it go away.
	tr.SelectNode("zz")
	tr.BeginEdit(3)
	tr.SetExpanded("docs", false)
	if tr.EditingRow() != 1 {
		t.Fatalf("EditingRow = %d after collapse, want 1", tr.EditingRow())
	}
	typeText(r, "new")
	press(r, window.KeyEnter, 0)
	if len(got) != 1 || got[0] != "zz=new" {
		t.Fatalf("OnRename calls %v", got)
	}
}

// The editor stays a child while Row widgets are recycled by scrolling.
func TestRenameRowWidgetsKeepEditor(t *testing.T) {
	l := NewList(200, func(i int) string { return fmt.Sprint("row ", i) })
	l.Row = func(i int, reuse Widget) Widget { return NewLabel(fmt.Sprint(i)) }
	l.OnRename = func(int, string) {}
	r, _ := newTestRoot(t, 300, 200, l)
	r.Layout()
	l.Focus()
	l.BeginEdit(1)
	f := l.rename.field
	l.s.setOffset(gfx.Point{Y: 100})
	l.syncRows()
	r.Layout()
	if l.EditingRow() != 1 || !containsWidget(l.Children(), f) || r.Focus() != Widget(f) {
		t.Fatalf("editing %d, editor child %v, focus %T", l.EditingRow(), containsWidget(l.Children(), f), r.Focus())
	}
}

// Keys the rename field leaves alone do not reach the list under it.
func TestRenameSwallowsPageKeys(t *testing.T) {
	l := NewList(200, func(i int) string { return fmt.Sprint("row ", i) })
	l.OnRename = func(int, string) {}
	r, _ := newTestRoot(t, 300, 300, l)
	l.Focus()
	l.Select(5)
	press(r, window.KeyF2, 0)
	if l.EditingRow() != 5 {
		t.Fatalf("EditingRow = %d", l.EditingRow())
	}
	f := l.rename.field
	if f.Label != "Rename" {
		t.Errorf("rename field named %q", f.Label)
	}
	off := l.s.off
	for _, k := range []window.Key{window.KeyPageDown, window.KeyPageUp, window.KeyPageDown} {
		press(r, k, 0)
		if l.SelectedIndex() != 5 || l.cursor != 5 || l.s.off != off || l.EditingRow() != 5 || r.Focus() != Widget(f) {
			t.Fatalf("after %v: selected %d, cursor %d, offset %v, editing %d, focus %T",
				k, l.SelectedIndex(), l.cursor, l.s.off, l.EditingRow(), r.Focus())
		}
	}
	press(r, window.KeyEscape, 0)
	press(r, window.KeyPageDown, 0) // the list's own again
	if l.cursor == 5 {
		t.Error("PageDown did nothing after the edit ended")
	}
}

// A double click on a selected Tree node with children expands or
// collapses it: its first click's slow-click timer must not rename it.
func TestRenameTreeDoubleClickNoRename(t *testing.T) {
	kids := map[string][]string{"docs": {"a.txt", "b.txt"}}
	tr := NewTree([]string{"docs", "zz"}, func(n string) []string { return kids[n] }, func(n string) string { return n })
	tr.OnRename = func(int, string) {}
	r, _ := newTestRoot(t, 300, 300, tr)
	now := time.Now()
	r.clock = func() time.Time { return now }
	tr.SetExpanded("docs", true)
	r.Layout()
	tr.Focus()
	tr.SelectNode("docs")
	y := tr.rowH() / 2
	click(r, 120, y) // the focus is no longer fresh
	now = now.Add(slowClickDelay / 2)
	r.lastClick.at = time.Time{}
	click(r, 120, y) // on the label of the selected node: a slow-click candidate
	if tr.rename.slowCancel == nil {
		t.Fatal("first click of the double click started no slow-click timer")
	}
	click(r, 120, y) // the second click of a double click collapses it
	if tr.Expanded("docs") {
		t.Fatal("double click did not collapse the node")
	}
	now = now.Add(slowClickDelay + time.Second)
	r.runTimers(now)
	if tr.EditingRow() != -1 {
		t.Fatalf("double click on a node with children renamed row %d", tr.EditingRow())
	}
}

// The click that gives the list the focus does not count as the first
// of a slow click, even on the selected row.
func TestRenameFocusClickNoRename(t *testing.T) {
	l := NewList(len(renameNames), func(i int) string { return renameNames[i] })
	l.OnRename = func(int, string) {}
	other := NewButton("x", nil)
	r, _ := newTestRoot(t, 300, 300, Column(other, l))
	now := time.Now()
	r.clock = func() time.Time { return now }
	other.Focus()
	l.Select(1)
	y := l.WindowRect().Y + renameRowY(l, 1)
	r.lastClick.at = time.Time{}
	click(r, 50, y)
	if r.Focus() != Widget(l) || l.SelectedIndex() != 1 {
		t.Fatalf("focus %T, selected %d", r.Focus(), l.SelectedIndex())
	}
	now = now.Add(slowClickDelay + time.Second)
	r.runTimers(now)
	if l.EditingRow() != -1 {
		t.Fatal("the click that focused the list started a rename")
	}
	// A later click, with the focus already in, does.
	r.lastClick.at = time.Time{}
	click(r, 50, y)
	now = now.Add(slowClickDelay + time.Second)
	r.runTimers(now)
	if l.EditingRow() != 1 {
		t.Fatalf("second click: EditingRow = %d, want 1", l.EditingRow())
	}
}

// Letters no row starts with go on to the list's parents.
func TestTypeAheadNoMatchPassesOn(t *testing.T) {
	l, r := renameList(t, new([]string))
	now := time.Now()
	r.clock = func() time.Time { return now }
	if l.typeAhead("z") {
		t.Error("typeAhead used a letter no row starts with")
	}
	if !l.typeAhead("c") || l.SelectedIndex() != 3 {
		t.Errorf("c after a stray z: selected %d, want 3 (cherry)", l.SelectedIndex())
	}
}

// BeginEdit fails, and leaves no editor, when the field cannot take
// the focus.
func TestRenameBeginEditNeedsFocus(t *testing.T) {
	l := NewList(len(renameNames), func(i int) string { return renameNames[i] })
	if l.BeginEdit(1) || l.EditingRow() != -1 || len(l.Children()) != 0 {
		t.Fatalf("detached list: editing %d, %d children", l.EditingRow(), len(l.Children()))
	}
	r, _ := newTestRoot(t, 300, 300, l)
	l.SetDisabled(true)
	if l.BeginEdit(1) || l.EditingRow() != -1 || len(l.Children()) != 0 {
		t.Fatalf("disabled list: editing %d, %d children", l.EditingRow(), len(l.Children()))
	}
	l.SetDisabled(false)
	if !l.BeginEdit(1) || r.Focus() != Widget(l.rename.field) {
		t.Fatal("BeginEdit failed on an enabled list")
	}
}

// In a variable-height list (#224) the rename field covers its row at
// the row's own top and height.
func TestRenameVariableHeight(t *testing.T) {
	hs := []float64{20, 50, 30, 40}
	l := NewList(len(hs), func(i int) string { return fmt.Sprint("row ", i) })
	l.SetVariableHeight(true)
	l.MeasureRow = func(i int, _ float64) float64 { return hs[i] }
	l.OnRename = func(int, string) {}
	r, _ := newTestRoot(t, 300, 300, l)
	r.Layout()
	l.Focus()
	if !l.BeginEdit(2) {
		t.Fatal("BeginEdit")
	}
	r.Layout()
	if got := l.rename.field.rect; got.Y != 70 || got.H != 30 {
		t.Errorf("rename field at y %v h %v, want 70 and 30", got.Y, got.H)
	}
	if !containsWidget(l.Children(), l.rename.field) {
		t.Error("rename field is not a child after layout")
	}
}

// An inline rename stays on its item when SetItems moves it, and ends
// without a change when the item is gone (#318).
func TestRenameFollowsItem(t *testing.T) {
	for _, c := range []struct {
		items []string
		row   int
		want  string
	}{
		{[]string{"e", "d", "c", "b", "a"}, 3, "b"},
		{[]string{"x", "a", "b", "c", "d", "e"}, 2, "b"},
		{[]string{"a", "b", "c", "d", "e"}, 1, "b"},
		{[]string{"a", "x", "c", "d", "e"}, -1, ""},
	} {
		l := NewListOf([]string{"a", "b", "c", "d", "e"}, nil)
		renamed := ""
		l.OnRename = func(i int, name string) { renamed = l.Item(i) }
		r, _ := dnd235Root(t, 300, 400, l)
		r.SetFocus(l)
		if !l.BeginEdit(1) {
			t.Fatal("no rename")
		}
		l.rename.field.SetText("new name")
		l.SetItems(c.items)
		r.Layout()
		if got := l.EditingRow(); got != c.row {
			t.Errorf("%q: the rename is on row %d, want %d", c.items, got, c.row)
		}
		l.EndEdit(true)
		if renamed != c.want {
			t.Errorf("%q: renamed %q, want %q", c.items, renamed, c.want)
		}
	}
}

// rightClickOn presses and releases the right button on w.
func rightClickOn(r *Root, w Widget) {
	wr := w.WidgetBase().WindowRect()
	x, y := wr.X+5, wr.Y+wr.H/2
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, X: x, Y: y})
	r.Layout()
}

// menuItem chooses the item labeled label of the open menu.
func menuItem(t *testing.T, r *Root, label string) {
	t.Helper()
	if len(r.layers) == 0 {
		t.Fatal("no menu")
	}
	m := r.layers[len(r.layers)-1].Widget.(*menu)
	for i, it := range m.items {
		if it.Label == label && !it.Disabled {
			m.activate(i)
			r.Layout()
			return
		}
	}
	t.Fatalf("no enabled %q item", label)
}

// The editor's context menu takes the keyboard for a while: that does
// not end the edit, whichever way the menu was opened.
func TestInPlaceEditorContextMenu(t *testing.T) {
	for how, open := range map[string]func(*Root, *TextField){
		"right click": func(r *Root, f *TextField) { rightClickOn(r, f) },
		"Shift+F10":   func(r *Root, _ *TextField) { press(r, window.KeyF10, window.ModShift); r.Layout() },
		"Menu key":    func(r *Root, _ *TextField) { press(r, window.KeyMenu, 0); r.Layout() },
	} {
		var got []string
		tb, r, data := tableEditFixture(t, &got)
		r.SetClipboard("PASTED")
		tb.EditCell(1, 0) // all of "a1" is selected
		r.Layout()
		f := tb.list.rename.field
		open(r, f)
		if _, c := tb.EditingCell(); c < 0 || len(r.layers) != 1 || got != nil {
			t.Fatalf("%s: editing column %d, %d menus, OnEdit %q; want the menu over an open editor", how, c, len(r.layers), got)
		}
		menuItem(t, r, "Paste")
		if r.Focus() != Widget(f) || f.Text() != "PASTED" {
			t.Fatalf("%s: after Paste the focus is %T and the field says %q", how, r.Focus(), f.Text())
		}
		press(r, window.KeyEnter, 0)
		if data[1][0] != "PASTED" {
			t.Fatalf("%s: cell = %q, want PASTED", how, data[1][0])
		}

		var names []string
		l := NewList(3, func(int) string { return "report.txt" })
		l.OnRename = func(_ int, s string) { names = append(names, s) }
		r, _ = newTestRoot(t, 300, 200, l)
		l.Focus()
		l.BeginEdit(0)
		r.Layout()
		typeText(r, "draf")
		f = l.rename.field
		open(r, f)
		if l.EditingRow() != 0 || len(r.layers) != 1 || names != nil {
			t.Fatalf("%s: renaming row %d, %d menus, OnRename %q", how, l.EditingRow(), len(r.layers), names)
		}
		press(r, window.KeyEscape, 0) // closes the menu only
		if l.EditingRow() != 0 || len(r.layers) != 0 || r.Focus() != Widget(f) || names != nil {
			t.Fatalf("%s: after Escape: renaming row %d, focus %T, OnRename %q", how, l.EditingRow(), r.Focus(), names)
		}
		click(r, 100, 100) // another row
		if l.EditingRow() != -1 || !slices.Equal(names, []string{"draf"}) {
			t.Fatalf("%s: a click elsewhere: renaming row %d, OnRename %q", how, l.EditingRow(), names)
		}

		g := NewGridView(3, func(int) string { return "photo" })
		g.OnRename = func(int, string) {}
		r, _ = newTestRoot(t, 400, 300, g)
		g.Focus()
		g.BeginEdit(0)
		r.Layout()
		open(r, g.rename.field)
		if g.EditingTile() != 0 || len(r.layers) != 1 {
			t.Fatalf("%s: renaming tile %d with %d menus", how, g.EditingTile(), len(r.layers))
		}
	}
}

// The edit ends when the focus is not back after the field's menu closed,
// and the menu closes when the edit ends first.
func TestInPlaceEditorMenuAndTheEditsEnd(t *testing.T) {
	var names []string
	l := NewList(3, func(int) string { return "old" })
	l.OnRename = func(_ int, s string) { names = append(names, s) }
	other := NewTextField("")
	r, _ := newTestRoot(t, 300, 300, Column(Grow(l, 1), other))
	begin := func() *TextField {
		l.Focus()
		l.BeginEdit(0)
		r.Layout()
		typeText(r, "new")
		rightClickOn(r, l.rename.field)
		if l.EditingRow() != 0 || len(r.layers) != 1 {
			t.Fatalf("renaming row %d with %d menus", l.EditingRow(), len(r.layers))
		}
		return l.rename.field
	}

	begin()
	other.Focus() // the program moves the focus
	r.layers[0].Dismiss()
	if l.EditingRow() != -1 || !slices.Equal(names, []string{"new"}) || r.Focus() != Widget(other) {
		t.Fatalf("focus moved away: renaming row %d, OnRename %q, focus %T", l.EditingRow(), names, r.Focus())
	}

	names = nil
	begin()
	l.EndEdit(false)
	if len(r.layers) != 0 || names != nil || r.Focus() != Widget(l) {
		t.Fatalf("EndEdit: %d menus, OnRename %q, focus %T", len(r.layers), names, r.Focus())
	}
}

// A click elsewhere commits an edit while an input method composes: the
// composed text is part of it, once.
func TestInPlaceEditCommitsComposition(t *testing.T) {
	compose := func(r *Root) {
		r.Layout()
		typeText(r, "abc")
		r.Handle(window.IMEEvent{Preedit: "にほん", CursorBegin: -1, CursorEnd: -1})
		r.Layout()
	}
	const want = "abcにほん"

	var got []string
	tb, r, data := tableEditFixture(t, &got)
	tb.EditCell(1, 0)
	compose(r)
	click(r, 350, 250) // empty space below the rows
	if data[1][0] != want || len(got) != 1 {
		t.Errorf("click elsewhere: cell = %q, OnEdit %q", data[1][0], got)
	}
	tb.EditCell(2, 0)
	compose(r)
	tb.EndEdit(true) // the program commits
	if data[2][0] != want {
		t.Errorf("EndEdit: cell = %q", data[2][0])
	}

	var names []string
	l := NewList(3, func(int) string { return "old" })
	l.OnRename = func(_ int, s string) { names = append(names, s) }
	r, _ = newTestRoot(t, 300, 200, l)
	l.Focus()
	l.BeginEdit(0)
	compose(r)
	click(r, 100, 100) // another row
	if !slices.Equal(names, []string{want}) {
		t.Errorf("rename: OnRename %q", names)
	}

	var values []float64
	s := NewSpinBox(0, 1000, 1, 1, func(v float64) { values = append(values, v) })
	other := NewTextField("")
	r, _ = newTestRoot(t, 300, 200, Column(s, other))
	s.field.Focus()
	s.field.Select(0, 1)
	r.Handle(window.IMEEvent{Preedit: "42", CursorBegin: -1, CursorEnd: -1})
	other.Focus()
	r.Layout()
	if s.Value() != 42 || s.field.Text() != "42" || !slices.Equal(values, []float64{42}) {
		t.Errorf("spin box: value %v, text %q, OnChange %v", s.Value(), s.field.Text(), values)
	}
}
