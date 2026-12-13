package widget

import (
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/a11y"
	"git.radon.win/radon/radui-go/window"
)

// A DropdownOf is chosen and read by value; the keyboard and the
// accessible name work as for a Dropdown.
func TestDropdownOf(t *testing.T) {
	opts := []Option[time.Duration]{
		{"Every 15 minutes", 15 * time.Minute},
		{"Every hour", time.Hour},
		{"Every day", 24 * time.Hour},
	}
	var got []time.Duration
	d := NewDropdownOf(opts, time.Hour, func(v time.Duration) { got = append(got, v) })
	opts[0].Label = "changed" // copied
	r, _ := newTestRoot(t, 300, 300, Column(d).WithAlign(AlignStart))
	if d.Selected() != time.Hour || !d.HasSelection() || d.Dropdown.Selected() != 1 {
		t.Fatalf("Selected = %v (index %d), want 1h", d.Selected(), d.Dropdown.Selected())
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
	if !slices.Equal(got, []time.Duration{24 * time.Hour}) || d.Selected() != 24*time.Hour {
		t.Fatalf("OnChange got %v, Selected %v; want [24h]", got, d.Selected())
	}
	r.Frame()
	if n := find(r.AccessTree("w"), a11y.RoleComboBox, "Every day"); n == nil {
		t.Fatalf("accessible name not updated\n%s", dump(r.AccessTree("w")))
	}

	if !d.SetSelected(15*time.Minute) || d.Selected() != 15*time.Minute || d.Text() != "Every 15 minutes" {
		t.Errorf("SetSelected(15m): Selected %v, text %q", d.Selected(), d.Text())
	}
	if d.SetSelected(time.Second) || d.HasSelection() || d.Selected() != 0 || d.Text() != "" {
		t.Errorf("SetSelected(unknown): has %v, Selected %v, text %q", d.HasSelection(), d.Selected(), d.Text())
	}
	if len(got) != 1 {
		t.Errorf("SetSelected called OnChange: %v", got)
	}
	// The index API still works on the same widget.
	d.Select(2)
	if d.Selected() != 24*time.Hour {
		t.Errorf("Select(2): Selected %v", d.Selected())
	}
}

// A sel no option has leaves the dropdown without a selection.
func TestDropdownOfUnknownSel(t *testing.T) {
	d := NewDropdownOf([]Option[string]{{"A", "a"}}, "z", nil)
	if d.HasSelection() || d.Selected() != "" || d.Text() != "" {
		t.Errorf("has %v, Selected %q, text %q", d.HasSelection(), d.Selected(), d.Text())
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
