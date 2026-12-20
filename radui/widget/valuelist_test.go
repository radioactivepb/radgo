package widget

import (
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// A DropdownOf is chosen and read by value; the keyboard and the
// accessible name work as for a Dropdown.
func TestDropdownOf(t *testing.T) {
	opts := []Choice[time.Duration]{
		{"Every 15 minutes", 15 * time.Minute},
		{"Every hour", time.Hour},
		{"Every day", 24 * time.Hour},
	}
	var got []time.Duration
	d := NewDropdownOf(opts, time.Hour, func(v time.Duration) { got = append(got, v) })
	opts[0].Label = "changed" // copied
	r, _ := newTestRoot(t, 300, 300, Column(d).WithAlign(AlignStart))
	if v, ok := d.SelectedItem(); v != time.Hour || !ok || d.Selected() != 1 {
		t.Fatalf("SelectedItem = %v %v (index %d), want 1h", v, ok, d.Selected())
	}
	if n := find(r.AccessTree("w"), a11y.RoleComboBox, "Every hour"); n == nil {
		t.Fatalf("no combo box named by the chosen label\n%s", dump(r.AccessTree("w")))
	}
	if d.Options()[0].Label != "Every 15 minutes" {
		t.Errorf("options not copied: %q", d.Options()[0].Label)
	}

	d.Focus()
	if r.Focus() != d {
		t.Fatalf("focus %T, want the DropdownOf", r.Focus())
	}
	press(r, window.KeySpace, 0)
	for range 3 { // the menu opens with no row highlighted
		press(r, window.KeyDown, 0)
	}
	press(r, window.KeyEnter, 0)
	if v, _ := d.SelectedItem(); !slices.Equal(got, []time.Duration{24 * time.Hour}) || v != 24*time.Hour {
		t.Fatalf("OnChange got %v, SelectedItem %v; want [24h]", got, v)
	}
	r.Frame()
	if n := find(r.AccessTree("w"), a11y.RoleComboBox, "Every day"); n == nil {
		t.Fatalf("accessible name not updated\n%s", dump(r.AccessTree("w")))
	}

	if !d.SelectItem(15*time.Minute) || d.Text() != "Every 15 minutes" {
		t.Errorf("SelectItem(15m): text %q", d.Text())
	}
	if v, ok := d.SelectedItem(); v != 15*time.Minute || !ok {
		t.Errorf("after SelectItem(15m): SelectedItem %v %v", v, ok)
	}
	if d.SelectItem(time.Second) || d.Text() != "" || d.Selected() != -1 {
		t.Errorf("SelectItem(unknown): text %q, index %d", d.Text(), d.Selected())
	}
	if v, ok := d.SelectedItem(); v != 0 || ok {
		t.Errorf("after SelectItem(unknown): SelectedItem %v %v", v, ok)
	}
	if len(got) != 1 {
		t.Errorf("SelectItem called OnChange: %v", got)
	}
	// The index API still works on the same widget, unshadowed.
	d.Select(2)
	if v, _ := d.SelectedItem(); v != 24*time.Hour || d.Selected() != 2 {
		t.Errorf("Select(2): SelectedItem %v, Selected %d", v, d.Selected())
	}
}

// A sel no option has leaves the dropdown without a selection.
func TestDropdownOfUnknownSel(t *testing.T) {
	d := NewDropdownOf([]Choice[string]{{"A", "a"}}, "z", nil)
	if v, ok := d.SelectedItem(); ok || v != "" || d.Text() != "" {
		t.Errorf("SelectedItem %q %v, text %q", v, ok, d.Text())
	}
}

type fruit struct {
	ID   int
	Name string
}

// A ListOf is read and set by item; rows are labeled and announced by
// label, and Enter activates with the item.
func TestListOf(t *testing.T) {
	items := []fruit{{1, "Apple"}, {2, "Banana"}, {3, "Cherry"}}
	l := NewListOf(items, func(f fruit) string { return f.Name })
	items[0].Name = "changed" // copied
	var activated []fruit
	selects := 0
	l.OnActivate = func(f fruit) { activated = append(activated, f) }
	l.OnSelect = func() { selects++ }
	r, _ := newTestRoot(t, 300, 300, l)
	if _, ok := l.SelectedItem(); ok {
		t.Fatal("new list has a selection")
	}
	if !l.SelectItem(fruit{2, "Banana"}) {
		t.Fatal("SelectItem(Banana) = false")
	}
	if f, ok := l.SelectedItem(); !ok || f.Name != "Banana" || selects != 0 {
		t.Fatalf("SelectedItem = %v %v, OnSelect calls %d", f, ok, selects)
	}
	l.Focus()
	press(r, window.KeyDown, 0)
	if f, _ := l.SelectedItem(); f.Name != "Cherry" || selects != 1 {
		t.Fatalf("after Down: %v, OnSelect calls %d", f, selects)
	}
	r.Frame()
	tr := r.AccessTree("w")
	if n := find(tr, a11y.RoleListItem, "Cherry"); n == nil || n.States&a11y.Selected == 0 {
		t.Fatalf("Cherry row not announced selected\n%s", dump(tr))
	}
	if find(tr, a11y.RoleListItem, "Apple") == nil {
		t.Fatalf("Apple row not labeled from the copy\n%s", dump(tr))
	}
	press(r, window.KeyEnter, 0)
	if !slices.Equal(activated, []fruit{{3, "Cherry"}}) {
		t.Fatalf("OnActivate got %v", activated)
	}
	if l.SelectItem(fruit{9, "Kiwi"}) || len(l.SelectedItems()) != 0 {
		t.Errorf("SelectItem(unknown) kept a selection: %v", l.SelectedItems())
	}
}

// SetItems keeps the selection by value, wherever the items move, and
// drops items that are gone.
func TestListOfSetItemsKeepsSelection(t *testing.T) {
	l := NewListOf([]string{"a", "b", "c", "d"}, nil)
	l.Multi = true
	r, _ := newTestRoot(t, 300, 300, l)
	l.SelectItem("b")
	l.Focus()
	press(r, window.KeyDown, window.ModShift) // b and c
	if got := l.SelectedItems(); !slices.Equal(got, []string{"b", "c"}) {
		t.Fatalf("selected %v, want [b c]", got)
	}
	selects := 0
	l.OnSelect = func() { selects++ }
	l.SetItems([]string{"c", "x", "a", "b"})
	if got := l.SelectedItems(); !slices.Equal(got, []string{"c", "b"}) || selects != 0 {
		t.Fatalf("after SetItems selected %v (OnSelect %d), want [c b]", got, selects)
	}
	if l.Count() != 4 || l.List.cursor != 0 {
		t.Errorf("count %d cursor %d, want 4 and 0 (on c)", l.Count(), l.List.cursor)
	}
	l.SetItems([]string{"x"})
	if got := l.SelectedItems(); len(got) != 0 || l.Count() != 1 {
		t.Fatalf("after SetItems([x]) selected %v count %d", got, l.Count())
	}
	r.Frame()
	if find(r.AccessTree("w"), a11y.RoleListItem, "x") == nil {
		t.Errorf("row not relabeled\n%s", dump(r.AccessTree("w")))
	}
}

// A reorderable ListOf moves its own items and reports the new order.
func TestListOfReorder(t *testing.T) {
	l := NewListOf([]string{"a", "b", "c"}, nil)
	l.Reorderable = true
	var order []string
	l.OnMove = func(items []string) { order = slices.Clone(items) }
	r, _ := newTestRoot(t, 300, 300, l)
	l.SelectItem("a")
	l.Focus()
	press(r, window.KeyDown, window.ModAlt)
	if !slices.Equal(l.Items(), []string{"b", "a", "c"}) || !slices.Equal(order, l.Items()) {
		t.Fatalf("items %v, OnMove %v; want [b a c]", l.Items(), order)
	}
	if f, _ := l.SelectedItem(); f != "a" {
		t.Errorf("selected %q after the move, want a", f)
	}
}

// Review B1: SetItems on a list without Multi keeps one selected row
// even when the selected value now appears twice.
func TestListOfSetItemsSingleSelectDuplicates(t *testing.T) {
	l := NewListOf([]string{"a", "b"}, nil)
	l.SelectItem("a")
	l.SetItems([]string{"a", "x", "a"})
	if got := l.Selected(); !slices.Equal(got, []int{0}) || l.List.cursor != 0 {
		t.Fatalf("selected %v cursor %d, want [0] and 0", got, l.List.cursor)
	}
	// The second "a" was selected: it maps to the second "a".
	l.Select(2)
	l.SetItems([]string{"x", "a", "y", "a"})
	if got := l.Selected(); !slices.Equal(got, []int{3}) || l.List.cursor != 3 {
		t.Fatalf("selected %v cursor %d, want [3] and 3", got, l.List.cursor)
	}
	// No second "a" any more: the selection is dropped, the cursor goes
	// to the first "a".
	l.SetItems([]string{"a", "x"})
	if got := l.Selected(); len(got) != 0 || l.List.cursor != 0 {
		t.Fatalf("selected %v cursor %d, want [] and 0", got, l.List.cursor)
	}
}

// Review B2: SetItems(l.Items()) changes nothing, with repeated values,
// with and without Multi.
func TestListOfSetItemsSameItemsNoOp(t *testing.T) {
	l := NewListOf([]string{"a", "a", "b"}, nil)
	l.Select(1)
	l.SetItems(l.Items())
	if got := l.Selected(); !slices.Equal(got, []int{1}) || l.List.cursor != 1 || l.List.anchor != 1 {
		t.Fatalf("selected %v cursor %d anchor %d, want [1] 1 1", got, l.List.cursor, l.List.anchor)
	}

	type item struct{ Name string }
	m := NewListOf([]item{{"x"}, {"y"}, {"x"}, {"y"}, {"x"}}, nil)
	m.Multi = true
	m.List.selected[2] = true
	m.List.selected[3] = true
	m.List.cursor, m.List.anchor = 4, 2
	m.SetItems(m.Items())
	if got := m.Selected(); !slices.Equal(got, []int{2, 3}) || m.List.cursor != 4 || m.List.anchor != 2 {
		t.Fatalf("multi: selected %v cursor %d anchor %d, want [2 3] 4 2", got, m.List.cursor, m.List.anchor)
	}
}

// Review S1: the embedded List's and Dropdown's exported callbacks stay
// free for the application and are called too, with indices.
func TestValueListsInnerCallbacks(t *testing.T) {
	l := NewListOf([]string{"a", "b", "c"}, nil)
	l.Reorderable = true
	var moves [][]string
	var inner []int
	var activated []string
	var innerAct []int
	l.OnMove = func(items []string) { moves = append(moves, items) }
	l.List.OnMove = func(rows []int, to int) { inner = append(inner, rows[0], to) }
	l.OnActivate = func(s string) { activated = append(activated, s) }
	l.List.OnActivate = func(i int) { innerAct = append(innerAct, i) }
	r, _ := newTestRoot(t, 300, 300, l)
	l.SelectItem("a")
	l.Focus()
	press(r, window.KeyDown, window.ModAlt)
	if !slices.Equal(l.Items(), []string{"b", "a", "c"}) || len(moves) != 1 || !slices.Equal(inner, []int{0, 2}) {
		t.Fatalf("items %v, OnMove %v, List.OnMove %v", l.Items(), moves, inner)
	}
	if f, _ := l.SelectedItem(); f != "a" {
		t.Errorf("selected %q after the move, want a", f)
	}
	press(r, window.KeyEnter, 0)
	if !slices.Equal(activated, []string{"a"}) || !slices.Equal(innerAct, []int{1}) {
		t.Errorf("OnActivate %v, List.OnActivate %v", activated, innerAct)
	}

	var vals []string
	var idx []int
	d := NewDropdownOf([]Choice[string]{{"A", "a"}, {"B", "b"}}, "a", func(v string) { vals = append(vals, v) })
	d.Dropdown.OnChange = func(i int) { idx = append(idx, i) }
	r2, _ := newTestRoot(t, 300, 300, Column(d).WithAlign(AlignStart))
	d.Focus()
	press(r2, window.KeySpace, 0)
	press(r2, window.KeyDown, 0)
	press(r2, window.KeyDown, 0)
	press(r2, window.KeyEnter, 0)
	if !slices.Equal(vals, []string{"b"}) || !slices.Equal(idx, []int{1}) {
		t.Errorf("OnChange %v, Dropdown.OnChange %v", vals, idx)
	}
}

// Items and OnMove hand out copies; Item does not panic when the rows
// were changed behind ListOf's back.
func TestListOfCopiesAndItemRange(t *testing.T) {
	l := NewListOf([]string{"a", "b", "c"}, nil)
	l.Reorderable = true
	got := l.Items()
	got[0] = "z"
	if l.Item(0) != "a" {
		t.Fatalf("Items aliased the list: Item(0) = %q", l.Item(0))
	}
	var moved []string
	l.OnMove = func(items []string) { moved = items }
	l.Select(0)
	l.moveSelection(true)
	moved[0] = "z"
	if l.Item(0) != "b" {
		t.Errorf("OnMove aliased the list: Item(0) = %q", l.Item(0))
	}
	l.SetCount(5)
	if l.Item(4) != "" || l.Item(-1) != "" {
		t.Errorf("Item out of range = %q %q", l.Item(4), l.Item(-1))
	}
}

// Review N7: the selection already follows the moved rows when
// ListOf.OnMove runs.
func TestListOfOnMoveSeesSelection(t *testing.T) {
	l := NewListOf([]string{"a", "b", "c"}, nil)
	l.Reorderable = true
	var sel string
	l.OnMove = func([]string) { sel, _ = l.SelectedItem() }
	r, _ := newTestRoot(t, 300, 300, l)
	l.SelectItem("a")
	l.Focus()
	press(r, window.KeyDown, window.ModAlt)
	if sel != "a" {
		t.Errorf("SelectedItem inside OnMove = %q, want a", sel)
	}
}
