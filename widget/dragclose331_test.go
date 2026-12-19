package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

// closeDrag331Host is a drag-and-drop test host that can be closed.
type closeDrag331Host struct {
	*dnd235Host
	closed bool
}

func (h *closeDrag331Host) Close() { h.closed = true }

func dragOut331(t *testing.T) (*Root, *[]window.DragAction) {
	t.Helper()
	a, _ := dnd235Lists(10)
	ended := new([]window.DragAction)
	a.OnDragStart = func(rows []int) *Drag {
		return &Drag{OnEnd: func(act window.DragAction) { *ended = append(*ended, act) }}
	}
	host := &closeDrag331Host{dnd235Host: &dnd235Host{testHost: newTestHost(300, 300)}}
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(a)
	r.Layout()
	from := dnd235Row(a, 3, 0.5)
	dnd235Drag(r, from, gfx.Point{X: 600, Y: from.Y}, 0, false) // out of the window
	if len(host.started) != 1 || r.drag == nil || !r.drag.out {
		t.Fatalf("drag not handed to the desktop: started %d", len(host.started))
	}
	return r, ended
}

// #331: a Drag handed to the desktop ends when its source window
// closes: OnEnd(DragNone) once, and dragSession lets go of it.
func TestDragEndOnClose331(t *testing.T) {
	r, ended := dragOut331(t)
	r.Close() // e.g. a drop target's OnDrop closes the emptied source window
	r.Step(nil)
	r.frameClosed() // a later closed frame ends nothing twice
	if len(*ended) != 1 || (*ended)[0] != window.DragNone {
		t.Errorf("OnEnd calls after the source window closed: %v, want [DragNone]", *ended)
	}
	if d := sessionDrag(nil); d != nil {
		t.Errorf("dragSession still holds the closed window's drag")
	}
	// A late DragEndEvent from the desktop is not for it any more.
	if r.dragEnded(window.DragEndEvent{Action: window.DragCopy}) || len(*ended) != 1 {
		t.Errorf("late DragEndEvent: OnEnd calls %v", *ended)
	}
}

// A drop in this process (another window's target) already happened
// when the source window closes: OnEnd gets what it did.
func TestDragEndOnCloseAfterDrop331(t *testing.T) {
	r, ended := dragOut331(t)
	r.drag.dropped, r.drag.done = true, window.DragMove // window B's DropDrop
	r.frameClosed()                                     // closed by Window.Close or App.Close
	if len(*ended) != 1 || (*ended)[0] != window.DragMove {
		t.Errorf("OnEnd calls: %v, want [DragMove]", *ended)
	}
	if d := sessionDrag(nil); d != nil {
		t.Errorf("dragSession still holds the closed window's drag")
	}
}
