package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Ctrl held for the whole drag from one window of the app into another
// copies, as inside one window, also where the system says nothing of
// the keys over the other window.
func TestCopyKeyKeptAcrossWindows(t *testing.T) {
	a := NewList(5, func(int) string { return "a" })
	b := NewList(5, func(int) string { return "b" })
	var ended []window.DragAction
	a.OnDragStart = func([]int) *Drag {
		return &Drag{OnEnd: func(x window.DragAction) { ended = append(ended, x) }}
	}
	var got []window.DragAction
	b.OnDragOver = func(d *Drag, at DropAt) window.DragAction {
		if d.CopyKey() {
			return window.DragCopy
		}
		return window.DragMove
	}
	b.OnDrop = func(_ *Drag, _ DropAt, x window.DragAction) { got = append(got, x) }
	ra, ha := dnd235Root(t, 300, 300, a)
	rb, _ := dnd235Root(t, 300, 300, b)
	ctrl := dragCopyMod
	dnd235Drag(ra, dnd235Row(a, 0, 0.5), gfx.Point{X: 600, Y: 100}, ctrl, false)
	data := ha.started[0]
	p := dnd235Row(b, 2, 0.1)
	rb.Handle(window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{ownDragMime}})
	rb.Handle(window.DropEvent{Kind: window.DropDrop, X: p.X, Y: p.Y, Mime: ownDragMime, Data: data[ownDragMime]})
	ra.Handle(window.DragEndEvent{Action: window.DragCopy, Kind: window.DragEndDropped})
	if len(got) != 1 || got[0] != window.DragCopy {
		t.Errorf("drop action %v, want copy (%v)", got, window.DragCopy)
	}
	if len(ended) != 1 || ended[0] != window.DragCopy {
		t.Errorf("source OnEnd %v, want copy (%v): a move deletes the originals", ended, window.DragCopy)
	}
}

// The copy key over another window is what the system says is held there:
// pressed or let go after the drag left its window, and at the drop.
func TestCopyKeyFromTheDropEvent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		leftWith window.Mods // held as the drag left its window
		over     window.Mods // held over the other one
		atDrop   window.Mods
		released bool // the drop waits for its data
		want     window.DragAction
	}{
		{"held", dragCopyMod, dragCopyMod, dragCopyMod, false, window.DragCopy},
		{"pressed after leaving", 0, dragCopyMod, dragCopyMod, false, window.DragCopy},
		{"let go after leaving", dragCopyMod, 0, 0, false, window.DragMove},
		{"pressed at the drop", 0, 0, dragCopyMod, false, window.DragCopy},
		{"let go before a late drop's data", 0, dragCopyMod, 0, true, window.DragCopy},
	} {
		a := NewList(5, func(int) string { return "a" })
		b := NewList(5, func(int) string { return "b" })
		var ended []window.DragAction
		a.OnDragStart = func([]int) *Drag {
			return &Drag{OnEnd: func(x window.DragAction) { ended = append(ended, x) }}
		}
		var got []window.DragAction
		b.OnDragOver = func(d *Drag, at DropAt) window.DragAction {
			if d.CopyKey() {
				return window.DragCopy
			}
			return window.DragMove
		}
		b.OnDrop = func(_ *Drag, _ DropAt, x window.DragAction) { got = append(got, x) }
		ra, ha := dnd235Root(t, 300, 300, a)
		rb, _ := dnd235Root(t, 300, 300, b)
		dnd235Drag(ra, dnd235Row(a, 0, 0.5), gfx.Point{X: 600, Y: 100}, tc.leftWith, false)
		data := ha.started[0]
		p := dnd235Row(b, 2, 0.1)
		rb.Handle(window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{ownDragMime}, Mods: tc.over, ModsKnown: true})
		drop := window.DropEvent{Kind: window.DropDrop, X: p.X, Y: p.Y, Mime: ownDragMime, Data: data[ownDragMime], Mods: tc.atDrop, ModsKnown: true}
		if tc.released {
			rb.Handle(window.DropEvent{Kind: window.DropMove, X: p.X, Y: p.Y, Released: true, Mods: tc.over, ModsKnown: true})
		}
		rb.Handle(drop)
		ra.Handle(window.DragEndEvent{Action: window.DragCopy, Kind: window.DragEndDropped})
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s: dropped as %v, want %v", tc.name, got, tc.want)
		}
		if len(ended) != 1 || ended[0] != tc.want {
			t.Errorf("%s: source OnEnd %v, want %v", tc.name, ended, tc.want)
		}
	}
}

// Files dragged from another program with Ctrl held are to be copied,
// though the window has not had a key.
func TestCopyKeyOfAForeignDrag(t *testing.T) {
	l := NewList(3, func(int) string { return "l" })
	var copyKey []bool
	l.OnDragOver = func(d *Drag, _ DropAt) window.DragAction {
		copyKey = append(copyKey, d.CopyKey())
		return window.DragCopy
	}
	r, _ := dnd235Root(t, 300, 300, l)
	p := dnd235Row(l, 1, 0.5)
	r.Handle(window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{"text/uri-list"}, Mods: dragCopyMod, ModsKnown: true})
	r.Handle(window.DropEvent{Kind: window.DropMove, X: p.X, Y: p.Y, ModsKnown: true})
	if !slices.Equal(copyKey, []bool{true, false}) {
		t.Errorf("CopyKey %v, want true then false", copyKey)
	}
}

// A copy key that changed between the last move and the drop counts for
// files from another program too: the action the drop gets must not be the
// move of before.
func TestForeignDropActionFollowsLastCopyKey(t *testing.T) {
	l := NewList(3, func(int) string { return "l" })
	l.OnDragOver = func(d *Drag, _ DropAt) window.DragAction {
		if d.CopyKey() {
			return window.DragCopy
		}
		return window.DragMove
	}
	var got []window.DragAction
	l.OnDrop = func(_ *Drag, _ DropAt, a window.DragAction) { got = append(got, a) }
	r, _ := dnd235Root(t, 300, 300, l)
	p := dnd235Row(l, 1, 0.5)
	r.Handle(window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{"text/uri-list"}, ModsKnown: true})
	r.Handle(window.DropEvent{Kind: window.DropDrop, X: p.X, Y: p.Y, Mime: "text/uri-list", Data: []byte("file:///a\r\n"), Mods: dragCopyMod, ModsKnown: true})
	if !slices.Equal(got, []window.DragAction{window.DragCopy}) {
		t.Errorf("dropped as %v, want one copy", got)
	}
	if l.dnd.show {
		t.Error("the drop line stays")
	}
}
