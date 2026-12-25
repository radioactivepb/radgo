package widget

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func plain342(t *testing.T, n int) (*Root, *List, *[]DropAt) {
	l := NewList(n, func(i int) string { return fmt.Sprint(i) })
	got := &[]DropAt{}
	l.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
	l.OnDrop = func(_ *Drag, at DropAt, _ window.DragAction) { *got = append(*got, at) }
	r, _ := dnd235Root(t, 300, 400, l)
	return r, l, got
}

// #342: rows added while the files are fetched do not lose a drop let go
// in a gap, which names no item; one onto a row can't be told.
func TestLateDropGapRowsAdded342(t *testing.T) {
	on, gap := 0.5, 0.05
	for _, c := range []struct {
		name string
		f    float64
		do   func(l *List)
		want []DropAt
	}{
		{"gap, more rows", gap, func(l *List) { l.SetCount(9) }, []DropAt{{Index: 2}}},
		{"gap, fewer rows", gap, func(l *List) { l.SetCount(4) }, nil},
		{"gap, more rows, then its row removed", gap, func(l *List) { l.SetCount(9); l.RemoveRows(2, 1) }, nil},
		{"gap, sections", gap, func(l *List) { l.SetSectionHeaders([]int{0}); l.SetCount(9) }, nil},
		{"on, more rows", on, func(l *List) { l.SetCount(9) }, nil},
		{"on, same count", on, func(l *List) { l.SetCount(5) }, []DropAt{{Index: 2, On: true}}},
	} {
		r, l, got := plain342(t, 5)
		ev := late342(r, dnd235Row(l, 2, c.f))
		c.do(l)
		r.Layout()
		r.Handle(ev)
		if !slices.Equal(*got, c.want) {
			t.Errorf("%s: dropped %v, want %v", c.name, *got, c.want)
		}
	}
}

// #342: an OnMove that applies the move with RemoveRows and InsertRows
// has moved the place already.
func TestLateDropMoveByRows342(t *testing.T) {
	for _, byRows := range []bool{false, true} {
		r, l, got := plain342(t, 6)
		l.Reorderable = true
		l.OnMove = func(rows []int, to int) {
			if byRows {
				l.RemoveRows(0, 1)
				l.InsertRows(5, 1)
			}
		}
		ev := late342(r, dnd235Row(l, 2, 0.5))
		l.move([]int{0}, 6)
		r.Handle(ev)
		if want := []DropAt{{Index: 1, On: true}}; !slices.Equal(*got, want) {
			t.Errorf("by rows %v: dropped %v, want %v", byRows, *got, want)
		}
	}
}

// #342: OnDragOver runs once more at the release; what it does there
// leaves no held place behind, nor an index past the rows.
func TestLateDropOverSideEffects342(t *testing.T) {
	r, l, got := plain342(t, 6)
	armed := false
	l.OnDragOver = func(*Drag, DropAt) window.DragAction {
		if armed {
			armed = false
			l.SetCount(2)
		}
		return window.DragCopy
	}
	p := dnd235Row(l, 4, 0.5)
	ev := window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{window.MimeURIList}}
	r.Handle(ev)
	armed = true
	ev.Kind, ev.Released = window.DropMove, true
	r.Handle(ev)
	ev.Kind, ev.Released, ev.Mime, ev.Data = window.DropDrop, false, window.MimeURIList, []byte("file:///tmp/a\r\n")
	r.Handle(ev)
	if len(*got) != 0 {
		t.Errorf("dropped %v on rows that are gone", *got)
	}

	r, l, _ = plain342(t, 6)
	l.OnDragOver = func(*Drag, DropAt) window.DragAction {
		if armed {
			armed = false
			r.endDragClosed()
		}
		return window.DragCopy
	}
	ev = window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{window.MimeURIList}}
	r.Handle(ev)
	armed = true
	ev.Kind, ev.Released = window.DropMove, true
	r.Handle(ev)
	if l.dnd.held.d != nil {
		t.Error("a window closed from OnDragOver leaves the place held")
	}
}

// #342: however the wait ends, nothing is held after it, and the next
// drop, late or not, goes by its own position.
func TestLateDropWaitEnds342(t *testing.T) {
	for _, c := range []struct {
		name string
		end  func(r *Root, l *List)
	}{
		{"never came", func(r *Root, l *List) { r.Handle(window.DropEvent{Kind: window.DropLeave}) }},
		{"a new drag", func(r *Root, l *List) {
			r.Handle(window.DropEvent{Kind: window.DropEnter, X: 5, Y: 5, Mimes: []string{window.MimeURIList}})
			r.Handle(window.DropEvent{Kind: window.DropLeave})
		}},
		{"removed", func(r *Root, l *List) {
			r.SetContent(NewLabel("x"))
			r.Handle(window.DropEvent{Kind: window.DropDrop, Mime: window.MimeURIList})
			r.SetContent(l)
			r.Layout()
		}},
		{"second late", func(r *Root, l *List) {
			late342(r, dnd235Row(l, 4, 0.5))
			r.Handle(window.DropEvent{Kind: window.DropLeave})
		}},
	} {
		r, l, got := plain342(t, 6)
		late342(r, dnd235Row(l, 2, 0.5))
		c.end(r, l)
		if l.dnd.held.d != nil || l.dnd.show || len(*got) != 0 {
			t.Errorf("%s: held %+v, show %v, dropped %v", c.name, l.dnd.held, l.dnd.show, *got)
		}
		p := dnd235Row(l, 3, 0.5)
		ev := window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{window.MimeURIList}}
		r.Handle(ev)
		l.SetCount(8) // an ordinary drop goes by position whatever the rows do
		ev.Kind, ev.Mime, ev.Data = window.DropDrop, window.MimeURIList, []byte("file:///tmp/a\r\n")
		r.Handle(ev)
		if want := []DropAt{{Index: 3, On: true}}; !slices.Equal(*got, want) {
			t.Errorf("%s: then dropped %v, want %v", c.name, *got, want)
		}
	}
}

// #341, #342: a target asked again (DragOver) as the late drop is
// delivered answers for the place held, not for the position.
func TestLateDropAskedAgain342(t *testing.T) {
	r, l, got := plain342(t, 6)
	at := dnd235Row(l, 2, 0.5)
	late342(r, at)
	l.InsertRows(0, 1)
	d := r.late
	free := r.endLate()
	pos := l.ToLocal(at)
	if act := l.DragOver(d, pos); act != window.DragCopy || l.dnd.at != (DropAt{Index: 3, On: true}) {
		t.Errorf("asked again: %v at %+v", act, l.dnd.at)
	}
	l.DragDrop(d, pos, window.DragCopy)
	free()
	if want := []DropAt{{Index: 3, On: true}}; !slices.Equal(*got, want) || l.dnd.show {
		t.Errorf("dropped %v (show %v), want %v", *got, l.dnd.show, want)
	}

	tb := NewTabBar()
	for _, s := range []string{"a", "b", "c"} {
		tb.Add(s)
	}
	var tabs []string
	tb.OnDragOver = func(*Drag, int) window.DragAction { return window.DragCopy }
	tb.OnDrop = func(_ *Drag, i int, _ window.DragAction) { tabs = append(tabs, tb.Title(i)) }
	r, _ = dnd235Root(t, 500, 40, tb)
	wr, tab := tb.WindowRect(), tb.TabRect(1)
	p := gfx.Point{X: wr.X + tab.X + tab.W/2, Y: wr.Y + tab.H/2}
	late342(r, p)
	tb.Remove(0)
	r.Layout()
	d = r.late
	free = r.endLate()
	tb.DragOver(d, tb.ToLocal(p))
	tb.DragDrop(d, tb.ToLocal(p), window.DragCopy)
	free()
	if !slices.Equal(tabs, []string{"b"}) || tb.dnd.over >= 0 {
		t.Errorf("tabs: dropped on %v, over %d", tabs, tb.dnd.over)
	}
}

// #392: on Wayland a drag of ours comes back late too, once it was let go
// on a window of ours. It moves its rows where they were let go, not where
// that place is by then, and only once. The next drag, which a busy app may
// be given before the data, does not end it.
func TestLateDropOwnDrag392(t *testing.T) {
	for _, comes := range []bool{true, false} {
		a, b := dnd235Lists(10)
		now := time.Unix(1000, 0)
		var ended []window.DragAction
		a.OnDragStart = func([]int) *Drag {
			return &Drag{OnEnd: func(act window.DragAction) { ended = append(ended, act) }}
		}
		var got []DropAt
		b.OnDragOver = func(d *Drag, _ DropAt) window.DragAction { return window.DragMove }
		b.OnDrop = func(_ *Drag, at DropAt, _ window.DragAction) { got = append(got, at) }
		ra, host := dnd235Root(t, 300, 300, a)
		rb, _ := dnd235Root(t, 300, 300, b)
		ra.clock = func() time.Time { return now }
		from, to := dnd235Row(a, 3, 0.5), dnd235Row(b, 2, 0.5)
		dnd235Drag(ra, from, gfx.Point{X: 600, Y: from.Y}, 0, false)
		if len(host.started) != 1 {
			t.Fatal("the drag was not handed to the desktop")
		}
		ev := window.DropEvent{Kind: window.DropEnter, X: to.X, Y: to.Y, Mimes: []string{ownDragMime}}
		rb.Handle(ev)
		ev.Kind, ev.Released = window.DropMove, true
		rb.Handle(ev)

		now = now.Add(5 * time.Second)
		dnd235Drag(ra, from, gfx.Point{X: 600, Y: from.Y}, 0, false)
		if len(host.started) != 1 || len(ended) != 0 {
			t.Fatalf("the next drag ended the one that waits: OnEnd %v", ended)
		}
		b.InsertRows(0, 1)
		rb.Handle(window.PointerEvent{Kind: window.PointerMove, X: 5, Y: 5})

		ev.Kind, ev.Released = window.DropLeave, false
		var want []DropAt
		act := window.DragNone
		if comes {
			ev.Kind, ev.Mime, ev.Data = window.DropDrop, ownDragMime, host.started[0][ownDragMime]
			want, act = []DropAt{{Index: 3, On: true}}, window.DragMove
		}
		rb.Handle(ev)
		if !slices.Equal(got, want) {
			t.Errorf("comes %v: dropped %v, want %v", comes, got, want)
		}
		if rb.pointer != (gfx.Point{X: 5, Y: 5}) {
			t.Errorf("comes %v: the pointer went to %v", comes, rb.pointer)
		}
		ra.Handle(window.DragEndEvent{Action: act})
		if !slices.Equal(ended, []window.DragAction{act}) {
			t.Errorf("comes %v: OnEnd %v, want %v", comes, ended, act)
		}
	}
}
