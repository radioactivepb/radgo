//go:build linux

package window

import (
	"slices"
	"testing"
	"time"
)

// A drag that is still unfinished when the app starts another one, from
// the same window or another, ends then with its own DragEndEvent
// (DragNone), as on X11; the new one ends as usual.
func TestWaylandSecondDragEndsFirst(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	c := newWlClipFake(t)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w1, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	w2, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := a.be.(*wlBackend)
	if b.clip.dev == nil {
		t.Fatal("no data device")
	}
	start := func(w *Window) uint32 {
		t.Helper()
		b.pressSerial = 7
		w.be.(*wlWindow).grab = 1
		if !w.StartDrag(map[string][]byte{MimeText: []byte("x")}) {
			t.Fatal("StartDrag failed")
		}
		id := b.clip.dnd.src.ID()
		b.conn.Roundtrip()
		return id
	}
	ends := func(n int) (out []DragEndEvent) {
		for deadline := time.Now().Add(2 * time.Second); len(out) < n && time.Now().Before(deadline); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				if de, ok := e.(DragEndEvent); ok {
					out = append(out, de)
				}
			}
		}
		return out
	}
	for _, tc := range []struct {
		name    string
		second  *Window
		dropped bool // the first drag was dropped; its target never finishes
		kind    DragEndKind
	}{
		{"dropped, other window", w2, true, DragEndDropped},
		{"dropped, same window", w1, true, DragEndDropped},
		{"never begun", w2, false, DragEndUnknown},
	} {
		first := start(w1)
		if tc.dropped {
			c.send(first, 3) // dnd_drop_performed
			b.conn.Roundtrip()
			b.conn.Roundtrip()
		}
		second := start(tc.second)
		if second == first {
			t.Fatalf("%s: both drags have source %d", tc.name, first)
		}
		c.send(second, 3)
		c.send(second, 4) // dnd_finished
		want := []DragEndEvent{
			{Window: w1, Action: DragNone, Kind: tc.kind},
			{Window: tc.second, Action: DragCopy, Kind: DragEndDropped},
		}
		if got := ends(2); !slices.Equal(got, want) {
			t.Errorf("%s: ends %+v, want %+v", tc.name, got, want)
		}
	}
}
