package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// With EditOnF2, Enter and a double click open the row, and F2 and
// EditCell rename it (#681).
func TestTableEditOnF2(t *testing.T) {
	tb := NewTable([]TableColumn{{Title: "Name", Width: 150}, {Title: "Size", ReadOnly: true}}, 3,
		func(row, col int) string { return "a.txt" })
	tb.OnEdit = func(row, col int, text string) bool { return true }
	tb.EditOnF2 = true
	opened := 0
	tb.List().OnActivate = func(int) { opened++ }
	r, _ := newTestRoot(t, 300, 200, tb)
	r.SetFocus(tb.List())
	tb.List().Select(1)

	editing := func(want bool, after string) {
		t.Helper()
		row, col := tb.EditingCell()
		if want && (row != 1 || col != 0) || !want && col >= 0 {
			t.Errorf("after %s: editing %d, %d", after, row, col)
		}
	}
	press(r, window.KeyEnter, 0)
	press(r, window.KeyKPEnter, 0)
	editing(false, "Enter")
	if opened != 2 {
		t.Errorf("Enter opened the row %d times, want 2", opened)
	}

	rowH := tb.list.rowH()
	x, y := 40.0, tb.headerH()+rowH*1.5
	click(r, x, y)
	click(r, x, y)
	editing(false, "a double click")
	if opened != 3 {
		t.Errorf("a double click: opened %d times, want 3", opened)
	}

	press(r, window.KeyF2, 0)
	editing(true, "F2")
	tb.EndEdit(false)
	if !tb.EditCell(1, 0) {
		t.Error("EditCell did not open")
	}
	editing(true, "EditCell")
	// Enter in the field commits and does not open the row.
	press(r, window.KeyEnter, 0)
	editing(false, "Enter in the field")
	if opened != 3 {
		t.Errorf("Enter in the field opened the row")
	}
}
