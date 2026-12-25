//go:build linux

package window

import (
	"slices"
	"testing"
	"time"
)

// Only a drop whose data was read is finished: wl_data_offer.finish tells
// the source that it worked, and the source of a move then deletes what
// it dragged. One that could not be read (here more than maxReceive) is a
// DropLeave and its offer is only destroyed, which cancels the drag.
func TestWaylandDropFinish(t *testing.T) {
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
	const mime = "text/plain"
	for _, tc := range []struct {
		name string
		huge string
		end  DropKind
		data string
		ops  []uint16 // wl_data_offer requests after the drop: 1 receive, 2 destroy, 3 finish
	}{
		{"read", "", DropDrop, "hello", []uint16{1, 3, 2}},
		{"too large", mime, DropLeave, "", []uint16{1, 2}},
	} {
		c.mu.Lock()
		c.offered, c.huge = map[string][]byte{mime: []byte("hello")}, tc.huge
		dev := c.dev
		c.mu.Unlock()
		before := len(c.requests("wl_data_offer"))
		id := c.newID("wl_data_offer")
		c.send(dev, 0, id)                                                                         // data_offer
		c.send(id, 0, mime)                                                                        // offer
		c.send(dev, 1, uint32(1), w.be.(*wlWindow).surface.ID(), uint32(10<<8), uint32(50<<8), id) // enter
		wait := func(kind DropKind) (ev DropEvent) {
			t.Helper()
			for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
				for e := range a.PollTimeout(10 * time.Millisecond) {
					if de, ok := e.(DropEvent); ok && !de.Released { // that the data is awaited (#392)
						if de.Kind == DropEnter {
							w.AcceptDrop(mime)
						}
						ev = de
					}
				}
				if ev.Window != nil {
					break
				}
			}
			if ev.Kind != kind {
				t.Fatalf("%s: event %+v, want kind %v", tc.name, ev, kind)
			}
			return ev
		}
		wait(DropEnter)
		c.send(id, 2, uint32(1)) // action: copy
		c.send(dev, 4)           // drop
		if ev := wait(tc.end); string(ev.Data) != tc.data {
			t.Errorf("%s: data %q, want %q", tc.name, ev.Data, tc.data)
		}
		b.conn.Roundtrip()
		var ops []uint16
		for _, r := range c.requests("wl_data_offer")[before:] {
			if r.op != 0 && r.op != 4 { // accept, set_actions: before the drop
				ops = append(ops, r.op)
			}
		}
		if !slices.Equal(ops, tc.ops) {
			t.Errorf("%s: requests %v, want %v", tc.name, ops, tc.ops)
		}
	}
}
