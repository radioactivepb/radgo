//go:build linux

package window

import (
	"testing"
	"time"
)

// TestWaylandDragEndKind: a drag the app started ends Dropped when the
// compositor sent dnd_drop_performed (or dnd_finished), and Unknown
// for a cancel alone, which may be Escape or a drop nothing took. No
// point on Wayland.
func TestWaylandDragEndKind(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	c := newWlClipFake(t)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := a.be.(*wlBackend)
	if b.clip.dev == nil {
		t.Fatal("no data device")
	}
	for _, tc := range []struct {
		name   string
		events []uint16 // wl_data_source events: 2 cancelled, 3 dnd_drop_performed, 4 dnd_finished
		kind   DragEndKind
		action DragAction
	}{
		{"finished", []uint16{3, 4}, DragEndDropped, DragCopy},
		{"dropped then cancelled", []uint16{3, 2}, DragEndDropped, DragNone},
		{"cancelled", []uint16{2}, DragEndUnknown, DragNone},
	} {
		b.pressSerial = 7
		ww := w.be.(*wlWindow)
		ww.grab = 0
		if ww.startDrag(map[string][]byte{MimeText: []byte("x")}) {
			t.Fatalf("%s: a drag started with the button up (#172)", tc.name)
		}
		ww.grab = 1
		if !w.be.(*wlWindow).startDrag(map[string][]byte{MimeText: []byte("x")}) {
			t.Fatalf("%s: startDrag failed", tc.name)
		}
		var src uint32
		wlPump(t, a, tc.name+": start_drag", func() bool {
			for _, r := range c.requests("wl_data_device") {
				if r.op == 0 { // start_drag(source, origin, icon, serial)
					src = wle.Uint32(r.args)
				}
			}
			return src != 0 && b.clip.dnd.src != nil && b.clip.dnd.src.ID() == src
		})
		for _, e := range tc.events {
			c.send(src, e)
		}
		var end *DragEndEvent
		for deadline := time.Now().Add(2 * time.Second); end == nil; {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				if de, ok := e.(DragEndEvent); ok {
					end = &de
				}
			}
			if end == nil && time.Now().After(deadline) {
				t.Fatalf("%s: no DragEndEvent", tc.name)
			}
		}
		if end.Kind != tc.kind || end.Action != tc.action || end.ScreenKnown {
			t.Errorf("%s: kind %v action %v screen known %v; want %v %v false", tc.name, end.Kind, end.Action, end.ScreenKnown, tc.kind, tc.action)
		}
	}
}
