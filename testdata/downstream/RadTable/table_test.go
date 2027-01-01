package main

import (
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"strconv"
	"testing"
)

func TestVirtualRows(t *testing.T) {
	seen := map[int]bool{}
	table := widget.NewTable(make([]widget.TableColumn, 6), 100000, func(row, col int) string { seen[row] = true; return strconv.Itoa(row) })
	table.MinW = 960
	scroll := widget.NewScrollView(table)
	scroll.SetAxes(true, false)
	h := widgettest.New(t, scroll, &widgettest.Options{Width: 1080, Height: 700})
	h.Frame()
	h.Image()
	t.Logf("first frame requested %d distinct rows", len(seen))
	if !seen[0] || len(seen) > 100 {
		t.Fatal("unexpected initial viewport")
	}
	table.List().ScrollToRow(99999)
	h.Frame()
	h.Image()
	if !seen[99999] || len(seen) > 200 {
		t.Fatalf("last row visible: %v, total rows accessed: %d", seen[99999], len(seen))
	}
}
