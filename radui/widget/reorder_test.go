package widget

import (
	"fmt"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

func TestMoveRows(t *testing.T) {
	for _, c := range []struct {
		rows []int
		to   int
		want string
	}{
		{[]int{1}, 0, "bacde"},
		{[]int{1}, 4, "acdbe"},
		{[]int{1}, 5, "acdeb"},
		{[]int{0, 2}, 5, "bdeac"},
		{[]int{3, 4}, 1, "adebc"},
		{[]int{1, 3}, 3, "acbde"}, // gap before d: b and d go there
		{nil, 2, "abcde"},
	} {
		s := []byte("abcde")
		MoveRows(s, c.rows, c.to)
		if string(s) != c.want {
			t.Errorf("MoveRows(%v, %d) = %s, want %s", c.rows, c.to, s, c.want)
		}
	}
}

func TestListReorder(t *testing.T) {
	items := make([]string, 20)
	for i := range items {
		items[i] = fmt.Sprint("item ", i)
	}
	l := NewList(len(items), func(i int) string { return items[i] })
	l.Reorderable = true
	l.Multi = true
	var moves [][]int
	l.OnMove = func(rows []int, to int) {
		moves = append(moves, append(slices.Clone(rows), to))
		MoveRows(items, rows, to)
	}
	r, _ := newTestRoot(t, 300, 400, Column(l).WithPadding(Pad(10)))
	wr := l.WindowRect()
	h := l.rowH()
	rowY := func(i int) float64 { return wr.Y + float64(i)*h + h/2 }
	x := wr.X + 40
	drag := func(from float64, to float64) {
		move(r, x, from)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: from})
		for y := from; ; {
			step := 4.0
			if to < from {
				step = -4
			}
			y += step
			if (step > 0 && y > to) || (step < 0 && y < to) {
				y = to
			}
			move(r, x, y)
			if y == to {
				break
			}
		}
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: to})
	}
	// Drag row 2 down to the gap before row 5 (the top edge of row 5).
	drag(rowY(2), wr.Y+5*h+2)
	if items[4] != "item 2" || items[2] != "item 3" {
		t.Fatalf("after drag: %v (moves %v)", items[:6], moves)
	}
	if got := l.Selected(); len(got) != 1 || got[0] != 4 {
		t.Errorf("selected %v, want [4]", got)
	}
	// Select rows 1 and 3, drag row 3 to the top: both move.
	click(r, x, rowY(1))
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: rowY(3), Mods: window.ModPrimary})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: rowY(3), Mods: window.ModPrimary})
	if got := l.Selected(); !slices.Equal(got, []int{1, 3}) {
		t.Fatalf("selection before the block drag: %v", got)
	}
	a, b := items[1], items[3]
	drag(rowY(3), wr.Y+2)
	if items[0] != a || items[1] != b {
		t.Fatalf("block drag: %v", items[:5])
	}
	if got := l.Selected(); !slices.Equal(got, []int{0, 1}) {
		t.Errorf("selected after block drag %v", got)
	}
	// Alt+Down moves the selection down one.
	press(r, window.KeyDown, window.ModAlt)
	if items[2] != b || items[1] != a {
		t.Errorf("Alt+Down: %v", items[:4])
	}
	// A press and release without moving only selects.
	n := len(moves)
	click(r, x, rowY(7))
	if len(moves) != n || l.SelectedIndex() != 7 {
		t.Errorf("click moved rows or did not select: %v %v", moves[n:], l.Selected())
	}
	// Escape cancels a drag.
	move(r, x, rowY(7))
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: rowY(7)})
	move(r, x, rowY(7)+20)
	move(r, x, rowY(10))
	press(r, window.KeyEscape, 0)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: rowY(10)})
	if len(moves) != n {
		t.Errorf("escape did not cancel: %v", moves[n:])
	}
	snapshot(t, r, "list-reorder")
}
