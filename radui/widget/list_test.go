package widget

import (
	"fmt"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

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

// After a shrink, ScrollToRow before layout still lands right, and
// Arrange re-clamps the offset.
func TestListScrollToRowAfterShrink(t *testing.T) {
	l := NewList(100, func(int) string { return "row" })
	r, _ := newTestRoot(t, 300, 200, l)
	l.ScrollToRow(99)
	r.Layout()
	l.SetCount(30)
	l.ScrollToRow(29)
	r.Layout()
	if want := 30*28.0 - 200; l.s.off.Y != want {
		t.Fatalf("off.Y = %v, want %v", l.s.off.Y, want)
	}
}

// Revealing a row, going up, does not leave it under the pinned header.
func TestListRevealClearsPinnedHeader(t *testing.T) {
	for _, variable := range []bool{false, true} {
		l := NewList(200, func(i int) string { return fmt.Sprint("row ", i) })
		l.SetSectionHeaders([]int{0, 50, 100})
		if variable {
			l.SetVariableHeight(true)
		}
		r, _ := newTestRoot(t, 300, 300, l)
		l.Focus()
		l.Select(90)
		r.Layout()
		check := func(what string) {
			t.Helper()
			r.Layout()
			y, h := l.rowSpan(l.cursor)
			y -= l.s.off.Y
			head, hr := l.stickyRow()
			if y < -0.5 || y+h > l.rect.H+0.5 || head >= 0 && head != l.cursor && y < hr.Y+hr.H-0.5 {
				t.Fatalf("variable %v, %s: row %d is at %.0f..%.0f of %.0f, under header %d (0..%.0f)",
					variable, what, l.cursor, y, y+h, l.rect.H, head, hr.Y+hr.H)
			}
		}
		for range 45 { // past header 50
			press(r, window.KeyUp, 0)
			check("Up")
		}
		press(r, window.KeyPageUp, 0)
		check("Page Up")
		press(r, window.KeyHome, 0)
		check("Home")
		l.ScrollToRow(199)
		l.Select(51) // right after a header
		check("Select")
	}
}

func TestListSetSelected(t *testing.T) {
	l := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
	l.Multi = true
	l.SetSectionHeaders([]int{0})
	calls := 0
	l.OnSelect = func() { calls++ }
	r, _ := newTestRoot(t, 300, 300, l)
	l.SetSelected([]int{90, -1, 0, 3, 100, 90})
	if got := l.Selected(); !slices.Equal(got, []int{3, 90}) || l.cursor != 90 || l.anchor != 90 || l.s.off.Y == 0 {
		t.Fatalf("selected %v, cursor %d, anchor %d, scrolled %v", got, l.cursor, l.anchor, l.s.off.Y)
	}
	l.Focus()
	r.Layout()
	l.Multi = false
	l.SetSelected([]int{5, 6})
	if got := l.Selected(); !slices.Equal(got, []int{5}) {
		t.Fatalf("without Multi: selected %v", got)
	}
	l.SetSelected(nil)
	if got := l.Selected(); len(got) != 0 || calls != 0 {
		t.Fatalf("selected %v after nil, OnSelect called %d times", got, calls)
	}
}

// A sorting table keeps its selection by having OnSort set it again.
func TestTableSelectionOverSort(t *testing.T) {
	data := []string{"c", "a", "d", "b"}
	tb := NewTable([]TableColumn{{Title: "Name"}}, len(data), func(r, c int) string { return data[r] })
	tb.List().Multi = true
	picked := func() (out []string) {
		for _, i := range tb.List().Selected() {
			out = append(out, data[i])
		}
		slices.Sort(out)
		return out
	}
	tb.OnSort = func(int, bool) {
		was := picked()
		slices.Sort(data)
		tb.Refresh()
		var rows []int
		for i, v := range data {
			if slices.Contains(was, v) {
				rows = append(rows, i)
			}
		}
		tb.List().SetSelected(rows)
	}
	r, _ := newTestRoot(t, 400, 300, tb)
	tb.List().Focus()
	tb.List().Select(0)
	press(r, window.KeyDown, window.ModShift)
	click(r, 100, 10) // the header
	if got := picked(); !slices.Equal(got, []string{"a", "c"}) || data[0] != "a" {
		t.Fatalf("selected %v after sorting %v", got, data)
	}
}

// SelectedIndex finds the first selected row without listing them all,
// which took 100 ms of a million.
func TestListSelectedIndexDoesNotSort(t *testing.T) {
	l := NewList(10000, nil)
	l.Multi = true
	l.SetSelected([]int{7000, 12, 9999})
	if n := testing.AllocsPerRun(10, func() {
		if l.SelectedIndex() != 12 {
			t.Fatal("first selected row is not 12")
		}
	}); n != 0 {
		t.Errorf("SelectedIndex allocates %v times", n)
	}
}

// A column edge cannot be dragged out of the table, where it could not be
// dragged back from.
func TestTableColumnResizeStaysInside(t *testing.T) {
	for _, rtl := range []bool{false, true} {
		tb := NewTable([]TableColumn{{Title: "Name"}, {Title: "Size", Width: 80}, {Title: "Kind"}}, 3, func(int, int) string { return "x" })
		r, _ := newTestRoot(t, 400, 300, tb)
		if rtl {
			r.SetDirection(DirRTL)
			r.Layout()
		}
		drag := func(col int, d float64) {
			x := tb.endX(col)
			if rtl {
				d = -d
			}
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: 10})
			move(r, x+d, 10)
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: x + d, Y: 10})
			r.Layout()
		}
		drag(0, 1000)
		if tb.widths[0] != 398 || tb.edgeAt(tb.endX(0)) != 0 {
			t.Fatalf("rtl %v: widths %v after dragging the first edge far out", rtl, tb.widths)
		}
		drag(0, -200)
		if tb.widths[0] != 198 {
			t.Fatalf("rtl %v: the edge did not come back: %v", rtl, tb.widths)
		}
		// An edge at the table's side goes in only.
		tb.Columns[0].Width = 300
		tb.Columns[1].Width = 98 // the edge at the table's side
		tb.Relayout()
		r.Layout()
		drag(1, 50)
		if tb.widths[1] != 98 {
			t.Fatalf("rtl %v: the edge at the side went out: %v", rtl, tb.widths)
		}
		drag(1, -30)
		if tb.widths[1] != 68 {
			t.Fatalf("rtl %v: the edge at the side did not come in: %v", rtl, tb.widths)
		}
	}
}
