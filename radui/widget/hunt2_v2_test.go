package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// A right or middle click on a palette result does not run it (bug hunt
// 2, B4); a left click still does. A plain List still picks a row on a
// right click, for its context menu.
func TestPaletteOnlyLeftClickRuns(t *testing.T) {
	for _, b := range []window.Button{window.ButtonRight, window.ButtonMiddle} {
		var ran []string
		r, p := showPalette(t, paletteCmds(&ran))
		lr := p.list.WindowRect()
		h := p.list.rowH()
		x, y := lr.X+20, lr.Y+h*2+h/2
		move(r, x, y)
		r.Handle(window.ButtonEvent{Button: b, Pressed: true, X: x, Y: y})
		r.Handle(window.ButtonEvent{Button: b, Pressed: false, X: x, Y: y})
		if len(ran) != 0 || p.layer == nil {
			t.Errorf("button %v: ran %v, open %v", b, ran, p.layer != nil)
		}
		click(r, x, y)
		if len(ran) != 1 || ran[0] != "saveall" {
			t.Errorf("left click after button %v: ran %v", b, ran)
		}
	}

	l := NewList(5, func(i int) string { return "row" })
	r, _ := newTestRoot(t, 300, 300, l)
	lr := l.WindowRect()
	h := l.rowH()
	x, y := lr.X+20, lr.Y+h*2+h/2
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: false, X: x, Y: y})
	if l.SelectedIndex() != 2 {
		t.Errorf("List right click selected %d, want 2", l.SelectedIndex())
	}
}

// An OnSelect that removes a tab (a preview tab) does not leave a stale
// press index that drags another tab (bug hunt 2, B5).
func TestTabBarOnSelectRemoveDrag(t *testing.T) {
	tb := NewTabBar()
	tb.Reorderable = true
	for _, s := range []string{"a", "p", "b", "c", "d"} {
		tb.Add(s)
	}
	tb.OnSelect = func(i int) {
		if tb.Title(1) == "p" { // the preview tab closes when another is picked
			tb.Remove(1)
		}
	}
	var got [][2]int
	tb.OnReorder = func(from, to int) { got = append(got, [2]int{from, to}) }
	r, _ := newTestRoot(t, 600, 80, Column(tb, NewSpacer()))
	wr := tb.WindowRect()
	at := func(i int, f float64) (float64, float64) {
		tr := tb.tabRect(i)
		return wr.X + tr.X + tr.W*f, wr.Y + tr.H/2
	}
	x0, y := at(2, 0.5) // "b"
	x1, _ := at(0, 0.1) // to the front
	move(r, x0, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x0, Y: y})
	for x := x0; x > x1; x -= 4 {
		move(r, x, y)
	}
	move(r, x1, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x1, Y: y})
	var order strings.Builder
	for i := range tb.Len() {
		order.WriteString(tb.Title(i))
	}
	// The press was dropped with the removal: nothing moves, and above
	// all not c, which slid into b's index.
	if order.String() != "abcd" || len(got) != 0 {
		t.Errorf("order %s, reorders %v; want abcd and none", order.String(), got)
	}
	if tb.Title(tb.Selected()) != "b" {
		t.Errorf("selected %q, want b", tb.Title(tb.Selected()))
	}
}

// parse reads a long number in time linear in its length (bug hunt 2,
// B11: each character converted the rest of the text to runes; 80k
// digits took 18 s, the 1M here would take about an hour). What it
// returns for 1M digits does not matter here, only that it returns.
func TestSpinParseLong(t *testing.T) {
	sf := newSpinFmt("en-US", 0)
	for _, s := range []string{strings.Repeat("1", 1_000_000), "1,234,567", "12,34", "1\xff2"} {
		v, ok := sf.parse(s)
		switch s {
		case "1,234,567":
			if !ok || v != 1234567 {
				t.Errorf("parse(%q) = %v %v", s, v, ok)
			}
		case "12,34", "1\xff2":
			if ok {
				t.Errorf("parse(%q) = %v, want a failure", s, v)
			}
		}
	}
}
