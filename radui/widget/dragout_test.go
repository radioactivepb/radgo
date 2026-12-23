package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

func TestTabBarTabRect(t *testing.T) {
	tb := NewTabBar()
	if !tb.TabRect(0).Empty() {
		t.Error("TabRect before layout is not empty")
	}
	for _, s := range []string{"One", "Two", "Three"} {
		tb.Add(s)
	}
	r, _ := newTestRoot(t, 400, 80, Column(tb, NewSpacer()))
	a, b := tb.TabRect(0), tb.TabRect(1)
	if a.Empty() || b.Empty() || b.X <= a.X || a.H != tb.Bounds().H {
		t.Errorf("TabRect 0 %v, 1 %v", a, b)
	}
	for _, i := range []int{-1, 3} {
		if !tb.TabRect(i).Empty() {
			t.Errorf("TabRect(%d) = %v, want empty", i, tb.TabRect(i))
		}
	}
	// Right to left: the first tab is at the right.
	r.SetDirection(DirRTL)
	r.Layout()
	if a, b := tb.TabRect(0), tb.TabRect(1); a.X <= b.X {
		t.Errorf("right to left: TabRect 0 %v left of 1 %v", a, b)
	}
}

// tabDragOut presses tab i of tb and moves the pointer by dx, dy in
// steps, without letting go.
func tabDragOut(r *Root, tb *TabBar, i int, dx, dy float64) {
	tr := tb.TabRect(i)
	wr := tb.WindowRect()
	x, y := wr.X+tr.X+tr.W/2, wr.Y+tr.Y+tr.H/2
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	for k := 1; k <= 8; k++ {
		f := float64(k) / 8
		move(r, x+dx*f, y+dy*f)
	}
}

func TestTabBarOnDragOut(t *testing.T) {
	for _, tc := range []struct {
		name    string
		dy      float64
		refuse  bool
		wantOut bool
	}{
		{"below, far", 120, false, true},
		{"above, far", -120, false, true},
		{"near", 20, false, false},
		{"refused", 120, true, false},
	} {
		tb := NewTabBar()
		tb.Reorderable = true
		for _, s := range []string{"a", "b", "c"} {
			tb.Add(s)
		}
		reordered := 0
		tb.OnReorder = func(from, to int) { reordered++ }
		asked := -1
		var d *Drag
		tb.OnDragOut = func(i int) *Drag {
			asked = i
			if tc.refuse {
				return nil
			}
			d = &Drag{Label: "b"}
			return d
		}
		host := &dragHost{testHost: newTestHost(400, 300)}
		r := NewRoot(host, testTheme(t, Light))
		r.SetContent(Column(tb, NewSpacer()).WithPadding(Insets{Top: 140}))
		r.Layout()
		tabDragOut(r, tb, 1, 30, tc.dy)
		out := r.drag != nil && r.drag == d
		if out != tc.wantOut {
			t.Errorf("%s: drag started %v, want %v (asked %d)", tc.name, out, tc.wantOut, asked)
		}
		if tc.wantOut && (asked != 1 || tb.dragging || tb.pressTab >= 0) {
			t.Errorf("%s: asked %d, still reordering %v %d", tc.name, asked, tb.dragging, tb.pressTab)
		}
		wr := tb.WindowRect()
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: wr.X + 10, Y: wr.Y + tc.dy})
		if tc.wantOut && reordered != 0 {
			t.Errorf("%s: OnReorder called after a drag out", tc.name)
		}
		if r.drag != nil {
			r.cancelDrag()
		}
	}
}

// A drag past an end of the bar and out of the window leaves the bar as
// one above or below does (#159). Inside the window it stays a reorder,
// also after it has scrolled a bar with more tabs to its end.
func TestTabBarDragOutSideways(t *testing.T) {
	const left, width = 100.0, 300.0 // the bar in a window 500 wide
	for _, dir := range []Direction{DirLTR, DirRTL} {
		for _, tc := range []struct {
			name   string
			tabs   int
			press  int     // tab pressed
			x      float64 // where to, from the bar's start edge
			out    bool
			moved  int // index the tab has after a release there, if not out
			scroll bool
		}{
			{"just past the end", 3, 0, width + 20, false, 2, false},
			{"just before the start", 3, 2, -20, false, 0, false},
			{"in the empty part", 3, 0, width - 5, false, 2, false},
			{"far past the end", 3, 0, width + 90, false, 2, false},
			{"far past the start", 3, 2, -90, false, 0, false},
			{"far past the end, more tabs there", 12, 0, width + 90, false, 11, true},
			{"out of the window at the end", 3, 0, width + 120, true, 0, false},
			{"out of the window at the start", 3, 2, -120, true, 0, false},
			{"out of the window, more tabs there", 12, 0, width + 120, true, 0, false},
		} {
			tb := NewTabBar()
			tb.Reorderable = true
			for i := range tc.tabs {
				tb.Add(string(rune('a' + i)))
			}
			movedTo := tc.press
			tb.OnReorder = func(_, to int) { movedTo = to }
			var d *Drag
			tb.OnDragOut = func(int) *Drag { d = &Drag{Label: "x"}; return d }
			r := NewRoot(&dragHost{testHost: newTestHost(500, 200)}, testTheme(t, Light))
			r.SetDirection(dir)
			r.SetContent(Column(tb, NewSpacer()).WithPadding(Insets{Top: 60, Left: left, Right: 500 - left - width}))
			r.Layout()
			tb.Select(tc.press)
			tb.Arrange()

			tr, x := tb.TabRect(tc.press), tc.x
			if dir == DirRTL {
				x = width - x
			}
			tabDragOut(r, tb, tc.press, x-(tr.X+tr.W/2), 0)
			if out := d != nil && r.drag == d; out != tc.out {
				t.Errorf("%v %s: drag started %v, want %v", dir, tc.name, out, tc.out)
			}
			if on := tb.stopAuto != nil; tc.scroll && !on || tc.out && on {
				t.Errorf("%v %s: scrolling %v, want %v", dir, tc.name, tb.stopAuto != nil, tc.scroll)
			}
			wr := tb.WindowRect()
			if tc.scroll { // to the end, where the next move must not drag it out
				tb.scroll = tb.tabX[len(tb.tabX)-1] - tb.Bounds().W
				r.Handle(window.PointerEvent{Kind: window.PointerMove, X: wr.X + x, Y: wr.Y + tb.Bounds().H/2})
				if d != nil {
					t.Errorf("%v %s: dragged out once scrolled to the end", dir, tc.name)
				}
			}
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: wr.X + x, Y: wr.Y + tb.Bounds().H/2})
			if tc.out {
				tc.moved = tc.press
			}
			if movedTo != tc.moved {
				t.Errorf("%v %s: tab moved to %d, want %d", dir, tc.name, movedTo, tc.moved)
			}
			if r.drag != nil {
				r.cancelDrag()
			}
		}
	}
}

func TestDragDroppedOutside(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ev      window.DragEndEvent
		outside bool
		point   bool
	}{
		{"dropped on nothing", window.DragEndEvent{Action: window.DragNone, Kind: window.DragEndDropped, ScreenX: 500, ScreenY: 400, ScreenKnown: true}, true, true},
		{"taken by an app", window.DragEndEvent{Action: window.DragCopy, Kind: window.DragEndDropped, ScreenKnown: true}, false, true},
		{"cancelled", window.DragEndEvent{Action: window.DragNone, Kind: window.DragEndCancelled, ScreenKnown: true}, false, true},
		{"unknown", window.DragEndEvent{Action: window.DragNone}, false, false},
	} {
		host := &dragHost{testHost: newTestHost(300, 200)}
		src := NewLabel("source")
		r := NewRoot(host, testTheme(t, Light))
		r.SetContent(Column(src).WithPadding(Pad(10)))
		r.Layout()
		var ended *Drag
		d := &Drag{Source: src, Label: "x"}
		d.OnEnd = func(window.DragAction) { ended = d }
		click0 := src.WindowRect()
		move(r, click0.X+2, click0.Y+2)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: click0.X + 2, Y: click0.Y + 2})
		if !r.BeginDrag(d) {
			t.Fatalf("%s: BeginDrag failed", tc.name)
		}
		move(r, 600, 50) // out of the window: handed to the desktop
		if !d.out {
			t.Fatalf("%s: not handed out", tc.name)
		}
		ev := tc.ev
		ev.Window = nil
		r.Handle(ev)
		if ended != d {
			t.Fatalf("%s: OnEnd not called", tc.name)
		}
		if d.DroppedOutside() != tc.outside {
			t.Errorf("%s: DroppedOutside %v, want %v", tc.name, d.DroppedOutside(), tc.outside)
		}
		x, y, ok := d.DropPoint()
		if ok != tc.point || ok && (x != tc.ev.ScreenX || y != tc.ev.ScreenY) {
			t.Errorf("%s: DropPoint %d,%d %v", tc.name, x, y, ok)
		}
	}
	// A drag that ended in its window was not dropped outside.
	host := &dragHost{testHost: newTestHost(300, 200)}
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(NewLabel("x"))
	r.Layout()
	move(r, 5, 5)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 5, Y: 5})
	d := &Drag{}
	r.BeginDrag(d)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: 20, Y: 20})
	if d.DroppedOutside() {
		t.Error("an in-window drop counts as dropped outside")
	}
	if _, _, ok := d.DropPoint(); ok {
		t.Error("an in-window drop has a desktop point")
	}
}
