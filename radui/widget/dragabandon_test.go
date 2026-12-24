package widget

import (
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// #209: a program that takes a drop and never answers does not block the
// next drag of the window, and the late end of the first drag does not end
// the second.
func TestBeginDragAfterUnansweredDrop(t *testing.T) {
	a, _ := dnd235Lists(10)
	var ended []string
	name := "first"
	a.OnDragStart = func(rows []int) *Drag {
		n := name
		return &Drag{Label: n, OnEnd: func(act window.DragAction) {
			ended = append(ended, n+[]string{" none", " copy", " move"}[act])
		}}
	}
	r, host := dnd235Root(t, 300, 300, a)
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	r.OnEvent = func(ev window.Event) { ended = append(ended, "event") }
	from := dnd235Row(a, 3, 0.5)
	out := gfx.Point{X: 600, Y: from.Y}
	dnd235Drag(r, from, out, 0, false)
	if len(host.started) != 1 || r.drag == nil || !r.drag.out {
		t.Fatal("the first drag was not handed to the desktop")
	}

	// A press in the same batch, as a busy app gets it: the end may come yet.
	name = "early"
	dnd235Drag(r, from, out, 0, true)
	if len(host.started) != 1 || r.drag == nil || r.drag.Label != "first" || len(ended) != 0 {
		t.Fatalf("a press right behind the release ended the first drag: %q", ended)
	}

	// The button is up again somewhere else, and no end comes.
	now = now.Add(2 * time.Second)
	name = "second"
	dnd235Drag(r, from, out, 0, false)
	if len(host.started) != 2 || r.drag == nil || r.drag.Label != "second" || !r.drag.out {
		t.Fatalf("the second drag did not begin: %d handed over", len(host.started))
	}
	if want := []string{"first none"}; !slices.Equal(ended, want) {
		t.Fatalf("ended %q, want %q", ended, want)
	}
	r.Handle(window.DragEndEvent{Action: window.DragMove}) // of the first
	if r.drag == nil || len(ended) != 1 {
		t.Fatalf("the end of the first drag ended the second: %q", ended)
	}
	r.Handle(window.DragEndEvent{Action: window.DragCopy})
	if want := []string{"first none", "second copy"}; r.drag != nil || !slices.Equal(ended, want) {
		t.Errorf("ended %q, want %q", ended, want)
	}
	r.Handle(window.DragEndEvent{}) // of nobody here: the app's
	if len(ended) != 3 || ended[2] != "event" {
		t.Errorf("an end of no drag of ours: %q, want an event for the app", ended)
	}
}

// The same when the first is a raw drag (Root.StartDrag): its end goes to
// Root.OnEvent, not to the Drag that runs by then.
func TestRawDragEndIsNotTheNextDrags(t *testing.T) {
	a, _ := dnd235Lists(10)
	var ended []window.DragAction
	a.OnDragStart = func(rows []int) *Drag {
		return &Drag{OnEnd: func(act window.DragAction) { ended = append(ended, act) }}
	}
	r, _ := dnd235Root(t, 300, 300, a)
	var raw []window.Event
	r.OnEvent = func(ev window.Event) { raw = append(raw, ev) }
	if !r.StartDrag(map[string][]byte{"text/plain": []byte("x")}) {
		t.Fatal("StartDrag refused")
	}
	from := dnd235Row(a, 3, 0.5)
	dnd235Drag(r, from, gfx.Point{X: 600, Y: from.Y}, 0, false)
	r.Handle(window.DragEndEvent{})
	if len(raw) != 1 || len(ended) != 0 || r.drag == nil {
		t.Fatalf("raw events %d, OnEnd %v", len(raw), ended)
	}
	r.Handle(window.DragEndEvent{Action: window.DragMove})
	if len(raw) != 1 || !slices.Equal(ended, []window.DragAction{window.DragMove}) {
		t.Errorf("raw events %d, OnEnd %v", len(raw), ended)
	}
}

// A drag that is still inside the window is not replaced.
func TestBeginDragWhileOneRuns(t *testing.T) {
	r, _ := dnd235Root(t, 300, 300, NewSpacer())
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: 50, Y: 50})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 50, Y: 50})
	n := 0
	d := &Drag{OnEnd: func(window.DragAction) { n++ }}
	if !r.BeginDrag(d) || r.BeginDrag(&Drag{}) || r.drag != d || n != 0 {
		t.Errorf("a second BeginDrag took the first one's place (OnEnd %d)", n)
	}
}

// A move that this process has taken, whose end is still to come, is not
// ended for the next drag: the source deletes the rows then, and the next
// drag would hold the old row numbers.
func TestBeginDragWaitsForAMovesEnd(t *testing.T) {
	r, ended := dragOut331(t)
	now := time.Now().Add(time.Minute)
	r.clock = func() time.Time { return now }
	r.drag.dropped, r.drag.done = true, window.DragMove // window B's DropDrop
	r.buttons = 1
	if r.BeginDrag(&Drag{}) || len(*ended) != 0 {
		t.Fatalf("the next drag did not wait: OnEnd %v", *ended)
	}
	r.Handle(window.DragEndEvent{Action: window.DragMove})
	if !slices.Equal(*ended, []window.DragAction{window.DragMove}) || !r.BeginDrag(&Drag{}) {
		t.Errorf("after the end: OnEnd %v", *ended)
	}
}

type loopDrag209Host struct{ *closeDrag331Host }

func (h loopDrag209Host) hostClosed() bool      { return h.closed }
func (h loopDrag209Host) postLoop(window.Event) {}

// OnEnd of the abandoned drag may close the window; no drag begins then.
func TestBeginDragOldOnEndCloses(t *testing.T) {
	a, _ := dnd235Lists(10)
	host := &closeDrag331Host{dnd235Host: &dnd235Host{testHost: newTestHost(300, 300)}}
	r := NewRoot(loopDrag209Host{host}, testTheme(t, Light))
	a.OnDragStart = func(rows []int) *Drag {
		return &Drag{OnEnd: func(window.DragAction) { host.closed = true }}
	}
	r.SetContent(a)
	r.Layout()
	from := dnd235Row(a, 3, 0.5)
	dnd235Drag(r, from, gfx.Point{X: 600, Y: from.Y}, 0, false)
	now := time.Now().Add(time.Minute)
	r.clock = func() time.Time { return now }
	r.buttons = 1
	if r.BeginDrag(&Drag{}) || !host.closed || r.drag != nil {
		t.Error("a drag began in the closed window")
	}
}

// A Reorderable list still reorders after a drag of it got no answer.
func TestReorderAfterUnansweredDrop(t *testing.T) {
	a, _ := dnd235Lists(10)
	a.Reorderable = true
	moves := 0
	a.OnMove = func(rows []int, to int) { moves++ }
	a.OnDragStart = func(rows []int) *Drag { return &Drag{} }
	r, _ := dnd235Root(t, 300, 300, a)
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	from := dnd235Row(a, 3, 0.5)
	dnd235Drag(r, from, gfx.Point{X: 600, Y: from.Y}, 0, false)
	now = now.Add(2 * time.Second)
	dnd235Drag(r, from, dnd235Row(a, 6, 0.9), 0, true)
	if moves != 1 {
		t.Errorf("%d moves within the list, want 1", moves)
	}
}
