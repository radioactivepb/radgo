package widget

import (
	"fmt"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// In a list with nothing selected, the first Down or Up selects the first row
// instead of passing over it.
func TestListFirstArrow(t *testing.T) {
	for _, k := range []window.Key{window.KeyDown, window.KeyUp} {
		l := NewList(5, func(i int) string { return "row" })
		r, _ := newTestRoot(t, 200, 200, l)
		l.Focus()
		press(r, k, 0)
		if got := l.SelectedIndex(); got != 0 {
			t.Errorf("first %v selected row %d, want 0", k, got)
		}
		press(r, window.KeyDown, 0)
		if got := l.SelectedIndex(); got != 1 {
			t.Errorf("Down after %v selected row %d, want 1", k, got)
		}
	}
	// The first row may be a header: the first row that can be selected.
	l := NewList(5, func(i int) string { return "row" })
	l.SetSectionHeaders([]int{0})
	r, _ := newTestRoot(t, 200, 200, l)
	l.Focus()
	press(r, window.KeyDown, 0)
	if got := l.SelectedIndex(); got != 1 {
		t.Errorf("under a header: selected row %d, want 1", got)
	}
}

// A focused list with nothing selected shows where the cursor is.
func TestListFocusShowsWithoutSelection(t *testing.T) {
	l := NewList(5, func(i int) string { return "row" })
	r, h := newTestRoot(t, 200, 200, Column(l, NewButton("OK", nil)))
	paint := func() string { r.Layout(); fb := h.Framebuffer(); r.Paint(fb); return fmt.Sprint(fb.Pix) }
	before := paint()
	l.Focus()
	if before == paint() {
		t.Error("the list looks the same with and without the focus")
	}
}

// A list whose OnSelect clears the selection, as one of actions does, still
// goes on down: only the first Down stays on the first row.
func TestListFirstArrowClearing(t *testing.T) {
	var seen []int
	l := NewList(5, func(i int) string { return "row" })
	l.OnSelect = func() {
		if i := l.SelectedIndex(); i >= 0 {
			seen = append(seen, i)
			l.Select(-1)
		}
	}
	r, _ := newTestRoot(t, 200, 200, l)
	l.Focus()
	for range 3 {
		press(r, window.KeyDown, 0)
	}
	if !slices.Equal(seen, []int{0, 1, 2}) {
		t.Errorf("three times Down picked %v, want 0, 1, 2", seen)
	}
}
