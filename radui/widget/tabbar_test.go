package widget

import (
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

func TestTabBar(t *testing.T) {
	tb := NewTabBar()
	var picked, closed []int
	tb.OnSelect = func(i int) { picked = append(picked, i) }
	tb.OnClose = func(i int) { closed = append(closed, i) }
	for _, s := range []string{"Shopping", "Plan", "A rather long note title that will not fit"} {
		tb.Add(s)
	}
	tb.SetModified(1, true)
	tb.SetIcon(0, searchIcon)
	r, _ := newTestRoot(t, 600, 80, Column(tb, NewSpacer()))
	if tb.Selected() != 0 {
		t.Fatalf("first tab not selected: %d", tb.Selected())
	}
	tr1 := tb.tabRect(1)
	click(r, tr1.X+20, tr1.Y+tr1.H/2)
	if tb.Selected() != 1 || len(picked) != 1 || picked[0] != 1 {
		t.Fatalf("click: sel %d picked %v", tb.Selected(), picked)
	}
	cr := tb.closeRect(2)
	click(r, cr.X+cr.W/2, cr.Y+cr.H/2)
	if len(closed) != 1 || closed[0] != 2 || tb.Selected() != 1 {
		t.Fatalf("close button: closed %v sel %d", closed, tb.Selected())
	}
	snapshot(t, r, "tabbar")
	// Removing keeps the selection on the same tab.
	tb.Remove(0)
	if tb.Selected() != 0 || tb.Title(0) != "Plan" {
		t.Fatalf("after Remove(0): sel %d %q", tb.Selected(), tb.Title(0))
	}
	tb.Remove(0) // selected: moves to the neighbour
	if tb.Selected() != 0 || tb.Len() != 1 {
		t.Fatalf("after removing the selected tab: sel %d len %d", tb.Selected(), tb.Len())
	}
	tb.Remove(0)
	if tb.Selected() != -1 {
		t.Fatal("empty bar has a selection")
	}
	// Many tabs shrink, then scroll; the selected one stays visible.
	for i := 0; i < 20; i++ {
		tb.Add("Note")
	}
	tb.Select(19)
	r.Layout()
	if rr := tb.tabRect(19); rr.X+rr.W > tb.Rect().W+0.5 || rr.X < 0 {
		t.Errorf("selected tab off screen: %v", rr)
	}
	tb.Focus()
	press(r, window.KeyHome, 0)
	if tb.Selected() != 0 {
		t.Errorf("Home: %d", tb.Selected())
	}
	tree := r.AccessTree("t")
	if n := find(tree, a11y.RoleTab, "Note"); n == nil {
		t.Errorf("no tab nodes:\n%s", dump(tree))
	}
}

func TestTabBarReorder(t *testing.T) {
	for _, rtl := range []bool{false, true} {
		name := "ltr"
		if rtl {
			name = "rtl"
		}
		t.Run(name, func(t *testing.T) {
			tb := NewTabBar()
			if rtl {
				tb.SetDirection(DirRTL)
			}
			var order []string
			var calls [][2]int
			for _, s := range []string{"a", "b", "c", "d"} {
				tb.Add(s)
				order = append(order, s)
			}
			tb.OnReorder = func(from, to int) {
				calls = append(calls, [2]int{from, to})
				s := order[from]
				order = append(order[:from], order[from+1:]...)
				order = append(order[:to], append([]string{s}, order[to:]...)...)
			}
			var picked []int
			tb.OnSelect = func(i int) { picked = append(picked, i) }
			r, _ := newTestRoot(t, 600, 80, Column(tb, NewSpacer()))
			titles := func() string {
				s := ""
				for i := 0; i < tb.Len(); i++ {
					s += tb.Title(i)
				}
				return s
			}
			wr := tb.WindowRect()
			// pos is the window point at fraction f of tab i's width,
			// from its start edge.
			pos := func(i int, f float64) (float64, float64) {
				if rtl {
					f = 1 - f
				}
				tr := tb.tabRect(i)
				return wr.X + tr.X + tr.W*f, wr.Y + tr.H/2
			}
			drag := func(x0, y, x1 float64) {
				move(r, x0, y)
				r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x0, Y: y})
				step := 4.0
				if x1 < x0 {
					step = -4
				}
				for x := x0; ; {
					x += step
					if (step > 0 && x > x1) || (step < 0 && x < x1) {
						x = x1
					}
					move(r, x, y)
					if x == x1 {
						break
					}
				}
				r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x1, Y: y})
			}

			// Not reorderable: a drag only selects.
			x0, y := pos(0, 0.3)
			x1, _ := pos(2, 0.8)
			drag(x0, y, x1)
			if titles() != "abcd" || len(calls) != 0 {
				t.Fatalf("moved without Reorderable: %s %v", titles(), calls)
			}

			tb.Reorderable = true
			tb.Select(0)
			// Drag tab 0 past the middle of tab 2: it lands at index 2.
			drag(x0, y, x1)
			if titles() != "bcad" || tb.Selected() != 2 || len(calls) != 1 || calls[0] != [2]int{0, 2} || titles() != strings.Join(order, "") {
				t.Fatalf("drag right: %s sel %d calls %v order %v", titles(), tb.Selected(), calls, order)
			}
			// Drag tab 3 to before tab 0 (the start edge).
			x0, _ = pos(3, 0.3)
			x1, _ = pos(0, 0.1)
			drag(x0, y, x1)
			if titles() != "dbca" || tb.Selected() != 0 || calls[1] != [2]int{3, 0} {
				t.Fatalf("drag to start: %s sel %d calls %v", titles(), tb.Selected(), calls)
			}
			// Dropping in place, or a press that moves under the threshold,
			// moves nothing and still selects.
			n := len(calls)
			x0, _ = pos(1, 0.3)
			drag(x0, y, x0+3)
			if len(calls) != n || tb.Selected() != 1 || titles() != "dbca" {
				t.Fatalf("click moved or did not select: %v sel %d", calls[n:], tb.Selected())
			}
			x1, _ = pos(1, 0.7)
			drag(x0, y, x1)
			if len(calls) != n {
				t.Fatalf("drop in place reported %v", calls[n:])
			}
			// Escape cancels a drag.
			x1, _ = pos(3, 0.9)
			move(r, x0, y)
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x0, Y: y})
			move(r, x0+(x1-x0)/2, y)
			move(r, x1, y)
			if !tb.dragging {
				t.Fatal("not dragging")
			}
			press(r, window.KeyEscape, 0)
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x1, Y: y})
			if len(calls) != n || titles() != "dbca" || tb.dragging {
				t.Fatalf("escape did not cancel: %v %s", calls[n:], titles())
			}
			// Ctrl+Shift+Page Down and Up move the selected tab; at the
			// ends they do nothing.
			tb.Select(1)
			press(r, window.KeyPageDown, window.ModCtrl|window.ModShift)
			if titles() != "dcba" || tb.Selected() != 2 || calls[len(calls)-1] != [2]int{1, 2} {
				t.Fatalf("Ctrl+Shift+PageDown: %s sel %d %v", titles(), tb.Selected(), calls)
			}
			press(r, window.KeyPageUp, window.ModCtrl|window.ModShift)
			press(r, window.KeyPageUp, window.ModCtrl|window.ModShift)
			press(r, window.KeyPageUp, window.ModCtrl|window.ModShift)
			if titles() != "bdca" || tb.Selected() != 0 {
				t.Fatalf("Ctrl+Shift+PageUp: %s sel %d", titles(), tb.Selected())
			}
			n = len(calls)
			press(r, window.KeyPageUp, window.ModCtrl|window.ModShift)
			if len(calls) != n {
				t.Fatalf("moved past the start: %v", calls[n:])
			}
			tb.Reorderable = false
			press(r, window.KeyPageDown, window.ModCtrl|window.ModShift)
			if len(calls) != n {
				t.Fatal("keyboard move without Reorderable")
			}
			_ = picked
		})
	}
}

func TestTabBarMoveSelection(t *testing.T) {
	for _, c := range []struct{ sel, from, to, want int }{
		{0, 0, 2, 2}, {1, 0, 2, 0}, {2, 0, 2, 1}, {3, 0, 2, 3},
		{3, 3, 1, 1}, {1, 3, 1, 2}, {2, 3, 1, 3}, {0, 3, 1, 0},
	} {
		tb := NewTabBar()
		for _, s := range []string{"a", "b", "c", "d"} {
			tb.Add(s)
		}
		tb.sel = c.sel
		tb.move(c.from, c.to)
		if tb.Selected() != c.want {
			t.Errorf("sel %d, move %d->%d: selected %d, want %d", c.sel, c.from, c.to, tb.Selected(), c.want)
		}
	}
}

func TestTabBarDragAutoScroll(t *testing.T) {
	tb := NewTabBar()
	tb.Reorderable = true
	for i := 0; i < 30; i++ {
		tb.Add("Note")
	}
	r, _ := newTestRoot(t, 400, 80, Column(tb, NewSpacer()))
	wr := tb.WindowRect()
	y := wr.Y + wr.H/2
	x0 := wr.X + 100
	move(r, x0, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x0, Y: y})
	move(r, x0+50, y)
	move(r, wr.X+wr.W-4, y) // inside the end zone
	if !tb.dragging || tb.stopAuto == nil {
		t.Fatalf("no auto-scroll: dragging %v", tb.dragging)
	}
	before := tb.scroll
	now := time.Now()
	for k := 1; k <= 10; k++ {
		r.runAnims(now.Add(time.Duration(k) * 16 * time.Millisecond))
	}
	if tb.scroll <= before {
		t.Fatalf("scroll %v did not grow from %v", tb.scroll, before)
	}
	if tb.dragGap < 5 {
		t.Errorf("gap %d did not follow the scroll", tb.dragGap)
	}
	press(r, window.KeyEscape, 0)
	if tb.dragging || tb.stopAuto != nil {
		t.Error("escape left the drag running")
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: wr.X + wr.W - 4, Y: y})
}

func TestTabBarEscapeStaysCancelled(t *testing.T) {
	tb := NewTabBar()
	tb.Reorderable = true
	for _, s := range []string{"a", "b", "c", "d"} {
		tb.Add(s)
	}
	calls := 0
	tb.OnReorder = func(f, to int) { calls++ }
	r, _ := newTestRoot(t, 600, 80, Column(tb, NewSpacer()))
	wr := tb.WindowRect()
	tr0, tr3 := tb.tabRect(0), tb.tabRect(3)
	y := wr.Y + tr0.H/2
	x0 := wr.X + tr0.X + 10
	x3 := wr.X + tr3.X + 10
	move(r, x0, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x0, Y: y})
	move(r, x0+20, y)
	move(r, x3, y)
	press(r, window.KeyEscape, 0)

	move(r, x3+1, y)
	move(r, x3+2, y)
	if tb.dragging {
		t.Fatal("drag restarted after escape")
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x3, Y: y})

	if calls != 0 {
		t.Fatal("reordered after escape")
	}
}

// TestTabBarReorderSnippet: the OnReorder snippet in the field's doc and
// the README keeps an app's slice in step with the bar for every move.
func TestTabBarReorderSnippet(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e"}
	for from := range names {
		for to := range names {
			tb := NewTabBar()
			tb.Reorderable = true
			docs := slices.Clone(names)
			for _, s := range names {
				tb.Add(s)
			}
			tb.OnReorder = func(from, to int) {
				d := docs[from] // before Delete shifts the slice
				docs = slices.Insert(slices.Delete(docs, from, from+1), to, d)
			}
			tb.move(from, to)
			for i := range docs {
				if tb.Title(i) != docs[i] {
					t.Fatalf("move %d to %d: docs %v, bar tab %d is %q", from, to, docs, i, tb.Title(i))
				}
			}
		}
	}
}

// TestTabBarRemoveDuringDrag: a tab removed or inserted while another is
// being dragged ends the drag, so the release moves nothing (it would
// have moved whichever tab now has the dragged tab's old index).
func TestTabBarRemoveDuringDrag(t *testing.T) {
	for _, change := range []string{"remove", "insert"} {
		t.Run(change, func(t *testing.T) {
			tb := NewTabBar()
			tb.Reorderable = true
			for _, s := range []string{"a", "b", "c", "d"} {
				tb.Add(s)
			}
			moved := 0
			tb.OnReorder = func(from, to int) { moved++ }
			r, _ := newTestRoot(t, 600, 80, Column(tb, NewSpacer()))
			wr := tb.WindowRect()
			at := func(i int, f float64) (float64, float64) {
				tr := tb.tabRect(i)
				return wr.X + tr.X + tr.W*f, wr.Y + tr.H/2
			}
			x0, y := at(1, 0.5)
			x1, _ := at(3, 0.9)
			move(r, x0, y)
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x0, Y: y})
			for x := x0; x < x1; x += 4 {
				move(r, x, y)
			}
			if !tb.dragging {
				t.Fatal("no drag started")
			}
			if change == "remove" {
				tb.Remove(0)
			} else {
				tb.Insert(0, "z")
			}
			move(r, x1, y)
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x1, Y: y})
			if moved != 0 {
				s := ""
				for i := 0; i < tb.Len(); i++ {
					s += tb.Title(i)
				}
				t.Fatalf("release after %s moved a tab: %s", change, s)
			}
		})
	}
}

// Only the button that started a drag ends it: a right-button release
// mid-drag neither drops nor cancels it.
func TestTabBarOtherButtonDoesNotEndDrag(t *testing.T) {
	tb := NewTabBar()
	tb.Reorderable = true
	for _, s := range []string{"a", "b", "c", "d"} {
		tb.Add(s)
	}
	var got [][2]int
	tb.OnReorder = func(f, to int) { got = append(got, [2]int{f, to}) }
	r, _ := newTestRoot(t, 600, 80, Column(tb, NewSpacer()))
	wr := tb.WindowRect()
	tr0, tr3 := tb.tabRect(0), tb.tabRect(3)
	y := wr.Y + tr0.H/2
	x0, x3 := wr.X+tr0.X+10, wr.X+tr3.X+10
	move(r, x0, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x0, Y: y})
	move(r, x0+20, y)
	move(r, x3, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: x3, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: false, X: x3, Y: y})
	if !tb.dragging || len(got) != 0 {
		t.Fatalf("right release ended the drag: dragging=%v reorders=%v", tb.dragging, got)
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x3, Y: y})
	if len(got) != 1 || got[0] != [2]int{0, 2} {
		t.Fatalf("left release: reorders = %v, want [[0 2]]", got)
	}
}

// In a bar narrower than its tabs the selected one shows from its start,
// at every layout, and the accessibility tree follows it.
func TestTabBarNarrow(t *testing.T) {
	b := NewTabBar()
	b.Add("first")
	b.Add("second")
	r, _ := newTestRoot(t, 44, 100, Column(b))
	b.Select(1)
	for i := range 4 {
		b.Relayout()
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		if x := b.TabRect(1).X; x != 0 {
			t.Errorf("layout %d: the selected tab is at %v", i, x)
		}
		for _, n := range r.AccessTree("").Nodes {
			if n.Name == "second" && n.Bounds.X != b.TabRect(1).X {
				t.Errorf("layout %d: its node is at %v", i, n.Bounds.X)
			}
		}
	}
}
