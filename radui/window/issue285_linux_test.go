//go:build linux

package window

import (
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11/x11test"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// The source of a move deletes what it dragged, so a drop is accepted as a
// copy unless the app says that it lets it be moved (#285).
func TestWaylandDropActions(t *testing.T) {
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
	const (
		mime = "text/uri-list"
		both = wayland.DndCopy | wayland.DndMove
	)
	copyOnly := []uint32{wayland.DndCopy, wayland.DndCopy}
	withMove := []uint32{both, wayland.DndCopy}
	accept := func() { w.AcceptDrop(mime) }
	acceptMove := func() { w.AcceptDropMove(mime) }
	for _, tc := range []struct {
		name   string
		accept func()
		sets   [][]uint32 // the set_actions requests
		chosen uint32     // by the compositor
		end    DropKind
		action DragAction
	}{
		{"copy", accept, [][]uint32{copyOnly}, wayland.DndCopy, DropDrop, DragCopy},
		{"move", acceptMove, [][]uint32{withMove}, wayland.DndMove, DropDrop, DragMove},
		{"copy of a move", acceptMove, [][]uint32{withMove}, wayland.DndCopy, DropDrop, DragCopy},
		{"changed", func() { acceptMove(); acceptMove(); accept() }, [][]uint32{withMove, copyOnly}, wayland.DndCopy, DropDrop, DragCopy},
		{"move refused", acceptMove, [][]uint32{withMove}, wayland.DndMove, DropDrop, DragMove},
		{"move taken back late", func() { acceptMove(); accept() }, [][]uint32{withMove, copyOnly}, wayland.DndMove, DropLeave, DragNone},
		// Nothing would come, and the source would be told of a move (#339).
		{"not offered", func() { w.AcceptDropMove("text/plain") }, nil, wayland.DndNone, DropLeave, DragNone},
		{"not offered any more", func() { acceptMove(); w.AcceptDropMove("text/plain") }, [][]uint32{withMove, {0, 0}}, wayland.DndMove, DropLeave, DragNone},
		{"empty move", acceptMove, [][]uint32{withMove}, wayland.DndMove, DropLeave, DragNone},
		{"no common action", accept, [][]uint32{copyOnly}, wayland.DndNone, DropLeave, DragNone},
	} {
		c.mu.Lock()
		c.offered = map[string][]byte{mime: []byte("file:///x")}
		if tc.name == "empty move" {
			c.offered[mime] = nil
		}
		dev := c.dev
		c.mu.Unlock()
		before := len(c.requests("wl_data_offer"))
		id := c.newID("wl_data_offer")
		c.send(dev, 0, id)                                                                         // data_offer
		c.send(id, 0, mime)                                                                        // offer
		c.send(id, 1, uint32(both))                                                                // source_actions
		c.send(dev, 1, uint32(1), w.be.(*wlWindow).surface.ID(), uint32(10<<8), uint32(50<<8), id) // enter
		finished := func() bool {
			return slices.ContainsFunc(c.requests("wl_data_offer")[before:], func(r wlReq) bool { return r.op == 3 })
		}
		wait := func(kind DropKind) (ev DropEvent) {
			t.Helper()
			for deadline := time.Now().Add(10 * time.Second); ev.Window == nil && time.Now().Before(deadline); {
				for e := range a.PollTimeout(10 * time.Millisecond) {
					if de, ok := e.(DropEvent); ok && !de.Released { // that the data is awaited (#392)
						if de.Kind == DropEnter {
							tc.accept()
						}
						if de.Kind == DropDrop && de.Action == DragMove {
							b.conn.Roundtrip()
							if finished() {
								t.Errorf("%s: the source was told before the app had the move", tc.name)
							}
							if tc.name == "move refused" {
								de.MoveFailed()
							}
						}
						ev = de
					}
				}
			}
			if ev.Kind != kind {
				t.Fatalf("%s: event %+v, want kind %v", tc.name, ev, kind)
			}
			return ev
		}
		wait(DropEnter)
		c.send(id, 2, tc.chosen) // action
		c.send(dev, 4)           // drop
		if ev := wait(tc.end); ev.Action != tc.action {
			t.Errorf("%s: action %v, want %v", tc.name, ev.Action, tc.action)
		}
		for range a.PollTimeout(0) { // the app is back
		}
		b.conn.Roundtrip()
		var sets [][]uint32
		for _, r := range c.requests("wl_data_offer")[before:] {
			if r.op == 4 {
				sets = append(sets, []uint32{wle.Uint32(r.args), wle.Uint32(r.args[4:])})
			}
		}
		if !slices.EqualFunc(sets, tc.sets, slices.Equal) {
			t.Errorf("%s: set_actions %v, want %v", tc.name, sets, tc.sets)
		}
		if got, want := finished(), tc.end == DropDrop && tc.name != "move refused"; got != want {
			t.Errorf("%s: finished %v, want %v", tc.name, got, want)
		}
	}
}

// On X11 the target names the action in XdndStatus and XdndFinished.
func TestX11DropActions(t *testing.T) {
	_, a, xb := x11Fake(t, x11test.Options{})
	w, ww := x11FakeWindow(t, a)
	as := &xb.dnd.atoms
	for _, tc := range []struct {
		name   string
		accept func(string)
		asked  uint32
		want   uint32
	}{
		{"copy", w.AcceptDrop, as.ActionCopy, as.ActionCopy},
		{"copy of a move", w.AcceptDrop, as.ActionMove, as.ActionCopy},
		{"move", w.AcceptDropMove, as.ActionMove, as.ActionMove},
		{"copy where a move is allowed", w.AcceptDropMove, as.ActionCopy, as.ActionCopy},
	} {
		const src, typ = 0x900001, 5000
		xb.dnd.in = x11DropIn{win: ww, src: src, entered: true, action: tc.asked, statusDue: true, conv: map[string]uint32{"t": typ}}
		tc.accept("t")
		if in := &xb.dnd.in; !in.sentAccept || in.sentAction != tc.want {
			t.Errorf("%s: status %v with action %d, want %d", tc.name, in.sentAccept, in.sentAction, tc.want)
		}
		xb.dnd.in = x11DropIn{}
	}
}

// A move that the app never got, because the window closed or a modal
// window held it back, is not told to its source as done.
func TestLateDropLost(t *testing.T) {
	a, _ := newFakeApp()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []bool
	drop := func() {
		got = nil
		a.finishMove(DropEvent{Window: w, Kind: DropDrop, Action: DragMove}, func(ok bool) { got = append(got, ok) })
	}
	drop()
	for range a.PollTimeout(0) {
		if got != nil {
			t.Error("told while the app handles it")
		}
	}
	a.finishDrops(nil)
	if !slices.Equal(got, []bool{true}) {
		t.Errorf("after the app handled it: %v", got)
	}
	// Closing windows while the app handles the drop tells nothing yet.
	w2, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	drop()
	for range a.PollTimeout(0) {
		w2.Close()
		if got != nil {
			t.Error("told when another window closed")
		}
	}
	a.finishDrops(nil)
	if !slices.Equal(got, []bool{true}) {
		t.Errorf("after the app closed another window: %v", got)
	}
	drop()
	a.finishDrops(nil)
	if got != nil {
		t.Errorf("before the app has it: %v", got)
	}
	w.Close()
	if !slices.Equal(got, []bool{false}) {
		t.Errorf("window closed before the app had it: %v", got)
	}
}
