package widget

import "testing"

func TestDragLabelTableShownOrder(t *testing.T) {
	tb := NewTable([]TableColumn{{Title: "A", Width: 80}, {Title: "B", Width: 80}, {Title: "C", Width: 80}}, 2,
		func(r, c int) string { return string(rune('a'+c)) + string(rune('0'+r)) })
	r, _ := newTestRoot(t, 400, 300, tb)
	r.Frame()
	if got := tb.list.dragLabel(1); got != "a1" {
		t.Fatalf("default order: %q", got)
	}
	tb.SetColumnOrder([]int{2, 0, 1})
	if got := tb.list.dragLabel(1); got != "c1" {
		t.Errorf("reordered: %q, want c1", got)
	}
	tb.Columns[2].Hidden = true
	if got := tb.list.dragLabel(0); got != "a0" {
		t.Errorf("first column hidden: %q, want a0", got)
	}
}

func TestTreeTableDropIndentTreeColumn(t *testing.T) {
	cols := []TableColumn{{Title: "A", Width: 80}, {Title: "Tree", Width: 120}}
	tt := NewTreeTable(cols, []int{1, 2}, func(n int) []int { return nil }, func(n, c int) string { return "x" })
	tt.TreeColumn = 1
	r, _ := newTestRoot(t, 400, 300, tt)
	r.Frame()
	got := tt.tree.dropIndentHook(0)
	if want := tt.colX(1); got != want {
		t.Errorf("indent %v, want colX %v", got, want)
	}
}
