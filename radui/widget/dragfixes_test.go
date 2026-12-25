package widget

import (
	"fmt"
	"runtime"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Ctrl held before the press, then a drag of one of several selected
// items: the usual "copy these" gesture. All selected ones must be
// dragged.
func TestListCtrlDragTakesTheSelection(t *testing.T) {
	a := NewList(6, func(i int) string { return fmt.Sprint("a", i) })
	b := NewList(3, func(i int) string { return fmt.Sprint("b", i) })
	a.Multi = true
	a.OnDragStart = func([]int) *Drag { return &Drag{} }
	var got any
	var act window.DragAction
	b.OnDragOver = func(d *Drag, at DropAt) window.DragAction {
		if d.CopyKey() {
			return window.DragCopy
		}
		return window.DragMove
	}
	b.OnDrop = func(d *Drag, at DropAt, x window.DragAction) { got, act = d.Items, x }
	r, _ := dnd235Root(t, 500, 400, Row(a, b).WithPadding(Pad(10)))
	dnd235Select(a.selected, 1, 2, 3)
	// On macOS Option copies, so there the rows are only moved.
	want := window.DragCopy
	if runtime.GOOS == "darwin" {
		want = window.DragMove
	}
	dnd235Drag(r, dnd235Row(a, 2, 0.5), dnd235Row(b, 1, 0.1), window.ModCtrl, true)
	if fmt.Sprint(got) != "[1 2 3]" || act != want {
		t.Errorf("Ctrl+drag of rows 1,2,3 dropped %v (%v); selection now %v", got, act, a.Selected())
	}
}

func TestGridCtrlDragTakesTheSelection(t *testing.T) {
	g := NewGridView(20, func(i int) string { return fmt.Sprint("t", i) })
	g.Multi = true
	g.OnDragStart = func([]int) *Drag { return &Drag{} }
	b := NewList(3, func(i int) string { return fmt.Sprint("b", i) })
	var got any
	b.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
	b.OnDrop = func(d *Drag, at DropAt, _ window.DragAction) { got = d.Items }
	r, _ := dnd235Root(t, 700, 400, Row(g, b).WithPadding(Pad(10)))
	dnd235Select(g.selected, 1, 2)
	tr, wr := g.tileRect(2), g.WindowRect()
	from := dnd235Row(b, 0, 0)
	from.X, from.Y = wr.X+tr.X+tr.W/2, wr.Y+tr.Y+tr.H/2
	dnd235Drag(r, from, dnd235Row(b, 1, 0.1), window.ModCtrl, true)
	if fmt.Sprint(got) != "[1 2]" {
		t.Errorf("Ctrl+drag of tiles 1,2 dropped %v; selection now %v", got, g.Selected())
	}
}

// An app that puts the keyboard in the document when a note is picked:
// Escape must still cancel the reorder drag of the list.
func TestListReorderEscapeWithFocusElsewhere(t *testing.T) {
	l := NewList(4, func(i int) string { return "n" })
	l.Reorderable = true
	moved := 0
	l.OnMove = func([]int, int) { moved++ }
	ed := NewTextArea()
	l.OnSelect = func() { ed.Focus() }
	r, _ := dnd235Root(t, 300, 400, Column(l, ed).WithPadding(Pad(10)))
	dnd235Drag(r, dnd235Row(l, 0, 0.5), dnd235Row(l, 2, 0.9), 0, false)
	r.Handle(window.KeyEvent{Key: window.KeyEscape, Pressed: true})
	p := dnd235Row(l, 3, 0.9) // the button still down
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: p.X, Y: p.Y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: p.X, Y: p.Y})
	if moved != 0 {
		t.Errorf("moved %d times after Escape", moved)
	}
}

func TestTabReorderEscapeWithFocusElsewhere(t *testing.T) {
	bar := NewTabBar()
	bar.Add("Alpha")
	bar.Add("Beta")
	bar.Add("Gamma")
	bar.Reorderable = true
	moved := 0
	bar.OnReorder = func(int, int) { moved++ }
	ed := NewTextArea()
	bar.OnSelect = func(int) { ed.Focus() }
	bar.Select(2)
	r, _ := dnd235Root(t, 400, 300, Column(bar, ed))
	w := bar.WindowRect()
	a, c := bar.tabRect(0), bar.tabRect(2)
	from, to := dnd235Row(NewList(0, nil), 0, 0), dnd235Row(NewList(0, nil), 0, 0)
	from.X, from.Y = w.X+a.X+a.W/2, w.Y+a.Y+a.H/2
	to.X, to.Y = w.X+c.X+c.W-3, from.Y
	dnd235Drag(r, from, to, 0, false)
	r.Handle(window.KeyEvent{Key: window.KeyEscape, Pressed: true})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: to.X, Y: to.Y})
	if moved != 0 {
		t.Errorf("moved %d times after Escape", moved)
	}
}

// A playlist that reorders its own rows and also gives them away (a
// move takes them out of it): reordering must not delete them.
func TestListReorderIsNoMoveForItsSource(t *testing.T) {
	items := []string{"a", "b", "c", "d"}
	l := NewList(len(items), func(i int) string { return items[i] })
	l.Reorderable = true
	l.OnMove = func(rows []int, to int) { MoveRows(items, rows, to) }
	l.OnDragStart = func(rows []int) *Drag {
		taken := items[rows[0]]
		return &Drag{Text: taken, OnEnd: func(a window.DragAction) {
			if a == window.DragMove {
				items = slices.DeleteFunc(items, func(s string) bool { return s == taken })
				l.SetCount(len(items))
			}
		}}
	}
	r, _ := dnd235Root(t, 300, 400, Column(l).WithPadding(Pad(10)))
	dnd235Drag(r, dnd235Row(l, 0, 0.5), dnd235Row(l, 2, 0.9), 0, true)
	if want := []string{"b", "c", "a", "d"}; !slices.Equal(items, want) {
		t.Errorf("after reordering: %q, want %q", items, want)
	}
}

// A drag resting on a tab selects it, also the second time.
func TestTabSpringsForEveryDrag(t *testing.T) {
	bar := NewTabBar()
	bar.Add("A")
	bar.Add("B")
	r, _ := newTestRoot(t, 400, 300, Column(bar))
	now := time.Now()
	r.clock = func() time.Time { return now }
	src := gfx.Point{X: 100, Y: 200}
	tab := func(i int) gfx.Point {
		c := bar.tabRect(i)
		w := bar.WindowRect()
		return gfx.Point{X: w.X + c.X + c.W/2, Y: w.Y + c.Y + c.H/2}
	}
	drag := func() {
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: src.X, Y: src.Y})
		if !r.BeginDrag(&Drag{Label: "f"}) {
			t.Fatal("no drag")
		}
	}
	drop := func() {
		r.Handle(window.PointerEvent{Kind: window.PointerMove, X: src.X, Y: src.Y})
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: src.X, Y: src.Y})
	}
	rest := func(i int) {
		p := tab(i)
		r.Handle(window.PointerEvent{Kind: window.PointerMove, X: p.X, Y: p.Y})
		now = now.Add(time.Second)
		r.runTimers(now)
	}
	bar.Select(0)
	drag()
	rest(1)
	if bar.Selected() != 1 {
		t.Fatalf("first drag did not select tab 1: %d", bar.Selected())
	}
	drop()
	bar.Select(0)
	drag()
	rest(1)
	if bar.Selected() != 1 {
		t.Errorf("second drag resting on tab 1 does not select it: %d", bar.Selected())
	}
	drop()

	// The same after a drag merely passed over the selected tab.
	bar.Select(0)
	drag()
	rest(0)
	drop()
	bar.Select(1)
	drag()
	rest(0)
	if bar.Selected() != 0 {
		t.Errorf("drag resting on tab 0 after an earlier drag crossed it: selected %d", bar.Selected())
	}
	drop()
}

// A Tree folder that a drag opened, then closed again, opens again for
// the next drag that comes straight onto it.
func TestTreeSpringsForEveryDrag(t *testing.T) {
	kids := map[string][]string{"B": {"B1"}}
	tr := NewTree([]string{"A", "B"}, func(n string) []string { return kids[n] }, func(n string) string { return n })
	tr.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
	r, _ := newTestRoot(t, 300, 300, tr)
	now := time.Now()
	r.clock = func() time.Time { return now }
	_, h := tr.rowSpan(0)
	over := gfx.Point{X: 50, Y: h * 1.5}
	for n := 1; n <= 2; n++ {
		// From outside: a file held still over folder B.
		r.Handle(window.DropEvent{Kind: window.DropEnter, X: over.X, Y: over.Y, Mimes: []string{"text/uri-list"}})
		now = now.Add(time.Second)
		r.runTimers(now)
		if !tr.Expanded("B") {
			t.Errorf("drag %d resting on B does not open it", n)
		}
		r.Handle(window.DropEvent{Kind: window.DropLeave})
		tr.SetExpanded("B", false)
		r.Layout()
	}
}

// A finger swiping a list whose rows can be dragged must scroll it (or
// drag), and never leave a drag running after the finger is lifted.
func TestTouchSwipeStartsNoListDrag(t *testing.T) {
	dropped := []string{}
	l := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
	ended := []window.DragAction{}
	l.OnDragStart = func(rows []int) *Drag {
		return &Drag{Label: "x", OnEnd: func(a window.DragAction) { ended = append(ended, a) }}
	}
	l.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragMove }
	l.OnDrop = func(d *Drag, at DropAt, _ window.DragAction) {
		dropped = append(dropped, fmt.Sprint(d.Items, "->", at.Index))
	}
	r, _ := newTestRoot(t, 300, 300, l)
	f := &fingers{r: r}
	f.down_(1, 50, 200)
	for y := 196.0; y >= 80; y -= 4 { // a swipe up, 4px a report
		f.move(1, 50, y)
	}
	f.up(1, 50, 80)
	if r.Dragging() != nil {
		t.Errorf("finger lifted, drag still running (scrolled to %v, OnEnd %v)", l.s.off.Y, ended)
	}
	// The next tap anywhere must be a tap, not a drop.
	f.down_(2, 50, 250)
	f.up(2, 50, 250)
	if len(dropped) != 0 {
		t.Errorf("a tap dropped the stuck drag: %v", dropped)
	}
}

func TestTouchSwipeStartsNoGridDrag(t *testing.T) {
	g := NewGridView(200, func(i int) string { return fmt.Sprint("t", i) })
	g.OnDragStart = func([]int) *Drag { return &Drag{Label: "x"} }
	r, _ := newTestRoot(t, 300, 300, g)
	f := &fingers{r: r}
	tr := g.tileRect(0)
	x, y0 := tr.X+tr.W/2, tr.Y+(tr.H+g.gap())+tr.H/2 // a tile in the second row
	f.down_(1, x, y0)
	y := y0
	for range 30 { // a swipe up, 4px a report
		y -= 4
		f.move(1, x, y)
	}
	f.up(1, x, y)
	if r.Dragging() != nil {
		t.Errorf("finger lifted, drag still running (scrolled to %v)", g.s.off.Y)
	}
}

// A long press with a little jitter (a finger moves 7px, then rests)
// must not end in a drop.
func TestTouchLongPressWithJitterDropsNothing(t *testing.T) {
	dropped := []string{}
	l := NewList(5, func(i int) string { return fmt.Sprint("row ", i) })
	l.OnDragStart = func([]int) *Drag { return &Drag{Label: "x"} }
	l.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragMove }
	l.OnDrop = func(d *Drag, at DropAt, _ window.DragAction) {
		dropped = append(dropped, fmt.Sprint(d.Items, "->", at.Index))
	}
	l.ContextMenu = func() []*MenuItem { return []*MenuItem{{Label: "Delete"}} }
	r, _ := newTestRoot(t, 300, 300, l)
	now := time.Now()
	r.clock = func() time.Time { return now }
	f := &fingers{r: r}
	_, h := l.rowSpan(0)
	f.down_(1, 50, h*1.5)
	f.move(1, 50, h*1.5+7)
	now = now.Add(600 * time.Millisecond)
	r.runTimers(now)
	f.up(1, 50, h*1.5+7)
	if len(dropped) != 0 || r.Dragging() != nil {
		t.Errorf("long press: dropped %v, dragging %v", dropped, r.Dragging() != nil)
	}
}

// A reorder that left its window and came back is no move for OnEnd
// either.
func TestListReorderThroughTheDesktop(t *testing.T) {
	l := NewList(4, func(int) string { return "n" })
	l.Reorderable = true
	moved := 0
	l.OnMove = func([]int, int) { moved++ }
	var ended []window.DragAction
	l.OnDragStart = func([]int) *Drag {
		return &Drag{OnEnd: func(a window.DragAction) { ended = append(ended, a) }}
	}
	r, h := dnd235Root(t, 300, 400, Column(l).WithPadding(Pad(10)))
	dnd235Drag(r, dnd235Row(l, 0, 0.5), gfx.Point{X: 600, Y: 100}, 0, false)
	p := dnd235Row(l, 2, 0.9)
	r.Handle(window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{ownDragMime}})
	r.Handle(window.DropEvent{Kind: window.DropDrop, X: p.X, Y: p.Y, Mime: ownDragMime, Data: h.started[0][ownDragMime]})
	r.Handle(window.DragEndEvent{Action: window.DragMove, Kind: window.DragEndDropped})
	if moved != 1 || !slices.Equal(ended, []window.DragAction{window.DragNone}) {
		t.Errorf("moved %d, OnEnd %v, want one move and DragNone", moved, ended)
	}
}

// With rows that drag, Ctrl (Command) on a selected row takes it out of
// the selection when let go, not at the press; on another row it adds it
// at the press.
func TestCtrlClickOnDraggableSelection(t *testing.T) {
	l := NewList(5, func(int) string { return "n" })
	l.Multi = true
	l.OnDragStart = func([]int) *Drag { return &Drag{} }
	r, _ := dnd235Root(t, 300, 400, l)
	dnd235Select(l.selected, 1, 2)
	at := func(i int, pressed bool) {
		p := dnd235Row(l, i, 0.5)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: pressed, X: p.X, Y: p.Y, Mods: window.ModPrimary})
	}
	at(1, true)
	if got := l.Selected(); !slices.Equal(got, []int{1, 2}) {
		t.Errorf("at the press on a selected row: %v", got)
	}
	at(1, false)
	if got := l.Selected(); !slices.Equal(got, []int{2}) {
		t.Errorf("after the click: %v, want [2]", got)
	}
	r.lastClick.at = time.Time{}
	at(3, true)
	at(3, false)
	if got := l.Selected(); !slices.Equal(got, []int{2, 3}) {
		t.Errorf("after a click on another row: %v, want [2 3]", got)
	}
}

// A second finger, or the system taking the finger, ends a drag the first
// one started: its release is dropped with the rest of its events.
func TestTouchTakenEndsTheDrag(t *testing.T) {
	for _, how := range []string{"second finger", "cancel"} {
		l := NewList(5, func(int) string { return "n" })
		var ended []window.DragAction
		l.OnDragStart = func([]int) *Drag {
			return &Drag{OnEnd: func(a window.DragAction) { ended = append(ended, a) }}
		}
		r, _ := newTestRoot(t, 300, 300, l)
		f := &fingers{r: r}
		_, h := l.rowSpan(0)
		f.down_(1, 50, h/2)
		f.move(1, 50, h/2+20) // at the top: nothing to pan, a drag
		if r.Dragging() == nil {
			t.Fatalf("%s: no drag", how)
		}
		if how == "cancel" {
			r.Handle(window.TouchEvent{Kind: window.TouchCancel, ID: 1, X: 50, Y: h/2 + 20})
		} else {
			f.down_(2, 200, 200)
		}
		if r.Dragging() != nil || !slices.Equal(ended, []window.DragAction{window.DragNone}) {
			t.Errorf("%s: still dragging %v, OnEnd %v", how, r.Dragging() != nil, ended)
		}
	}
}

// Escape cancels a GridView's rubber band wherever the focus went.
func TestGridBandEscapeWithFocusElsewhere(t *testing.T) {
	g := NewGridView(3, func(int) string { return "t" })
	g.Multi = true
	ed := NewTextArea()
	r, _ := dnd235Root(t, 500, 500, Column(g, ed))
	wr := g.WindowRect()
	from := gfx.Point{X: wr.X + wr.W - 20, Y: wr.Y + wr.H - 5}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: from.X, Y: from.Y})
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: wr.X + 5, Y: wr.Y + 5})
	if len(g.Selected()) == 0 {
		t.Fatal("the band picked nothing")
	}
	ed.Focus()
	r.Handle(window.KeyEvent{Key: window.KeyEscape, Pressed: true})
	if got := g.Selected(); g.band || len(got) != 0 {
		t.Errorf("after Escape: band %v, selected %v", g.band, got)
	}
}

// The same for a Table's and a Tree's rows, which a List runs.
func TestTreeReorderEscapeWithFocusElsewhere(t *testing.T) {
	tr := NewTree([]string{"A", "B", "C"}, func(string) []string { return nil }, func(n string) string { return n })
	tr.Reorderable = true
	moved := 0
	tr.OnMove = func([]int, int) { moved++ }
	ed := NewTextArea()
	tr.OnSelect = func() { ed.Focus() }
	r, _ := dnd235Root(t, 300, 400, Column(tr, ed))
	_, h := tr.rowSpan(0)
	wr := tr.WindowRect()
	from := gfx.Point{X: wr.X + 40, Y: wr.Y + h/2}
	to := gfx.Point{X: wr.X + 40, Y: wr.Y + h*2.9}
	dnd235Drag(r, from, to, 0, false)
	r.Handle(window.KeyEvent{Key: window.KeyEscape, Pressed: true})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: to.X, Y: to.Y})
	if moved != 0 {
		t.Errorf("moved %d times after Escape", moved)
	}
}

// A finger that pulls a list past its end moves no rows; where the list
// has nothing to scroll it still drags them, and turning back scrolls.
func TestTouchPullAtListEndMovesNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rows  int
		moves int
	}{{"scrolls", 100, 0}, {"fits", 5, 1}} {
		l := NewList(tc.rows, func(i int) string { return fmt.Sprint("row ", i) })
		l.Reorderable = true
		moves := 0
		l.OnMove = func([]int, int) { moves++ }
		r, _ := newTestRoot(t, 300, 300, l)
		f := &fingers{r: r}
		f.down_(1, 50, 40)
		for y := 44.0; y <= 120; y += 4 {
			f.move(1, 50, y)
		}
		f.up(1, 50, 120)
		if moves != tc.moves {
			t.Errorf("%s: pulled down at the top: %d moves, want %d", tc.name, moves, tc.moves)
		}
		f.down_(2, 50, 100)
		f.move(2, 50, 120)
		for y := 116.0; y >= 20; y -= 4 {
			f.move(2, 50, y)
		}
		if tc.rows == 100 && l.s.off.Y == 0 {
			t.Error("turning back does not scroll")
		}
		f.up(2, 50, 20)
	}
}

// A finger still drags the scroll bar of a reorderable list from the top.
func TestTouchDragsListScrollBar(t *testing.T) {
	l := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
	l.Reorderable = true
	r, _ := newTestRoot(t, 300, 300, l)
	_, thumb, ok := l.s.thumb(1)
	if !ok {
		t.Fatal("no scroll bar")
	}
	x, y := thumb.X+thumb.W/2, thumb.Y+thumb.H/2
	f := &fingers{r: r}
	f.down_(1, x, y)
	// The first report is past the slop, before the bar has moved: slower
	// ones move it, and then the finger pans instead (known, not wanted).
	for i := 1; i <= 5; i++ {
		f.move(1, x, y+float64(16*i))
	}
	f.up(1, x, y+80)
	if l.s.off.Y < 500 {
		t.Errorf("the bar dragged by 80 scrolled to %v", l.s.off.Y)
	}
}
