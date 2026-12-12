package widget

import "testing"

// Issue #57: ScrollToRow right after SetCount, before layout, must reach
// the new rows.
func TestListScrollToRowAfterSetCount(t *testing.T) {
	l := NewList(5, func(int) string { return "row" })
	r, _ := newTestRoot(t, 300, 200, l)
	for n := 6; n <= 25; n++ {
		l.SetCount(n)
		l.ScrollToRow(n - 1)
	}
	r.Layout()
	if want := 25*28.0 - 200; l.s.off.Y != want {
		t.Fatalf("off.Y = %v, want %v", l.s.off.Y, want)
	}
}
