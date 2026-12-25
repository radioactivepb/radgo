//go:build linux

package window

import (
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// A drag between two windows of the app, or from another one, says what
// is held: the window under it has no keyboard. Also a key pressed with
// the pointer at rest, and one held at the release.
func TestX11DragModsE2E(t *testing.T) {
	a, w, ctl, _ := x11E2EWindow(t)
	app := startDndApp(t, a, w)
	ctrl := x11FindKey(a.be.(*x11Backend), 0xffe3) // Control_L
	data := map[string][]byte{x11MimeUTF8: []byte("x")}
	app.set(x11MimeUTF8, data)
	key := func(code uint8) {
		ctl.FakeInput(code, ctrl, 0, 0)
		ctl.Sync()
	}
	move := func(x, y int16) {
		ctl.FakeInput(x11.EvMotionNotify, 0, x, y)
		ctl.Sync()
	}
	t.Cleanup(func() {
		ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
		ctl.FakeInput(x11.EvKeyRelease, ctrl, 0, 0)
		ctl.Sync()
	})
	ctl.SetInputFocus(uint32(w.Native()))
	move(150, 150)
	ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	ctl.Sync()
	select {
	case ok := <-app.started:
		if !ok {
			t.Fatal("StartDrag returned false")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no button press")
	}
	move(250, 200)
	if e := app.drop(t, DropEnter); !e.ModsKnown || e.Mods.Has(ModCtrl) {
		t.Errorf("DropEnter: mods %v, known %v, want none", e.Mods, e.ModsKnown)
	}
	// Pressed with the pointer at rest, once the drag is quiet.
	time.Sleep(200 * time.Millisecond)
	app.drain()
	key(x11.EvKeyPress)
	app.next(t, "DropMove with Control", func(ev Event) bool {
		e, ok := ev.(DropEvent)
		return ok && e.Kind == DropMove && e.ModsKnown && e.Mods.Has(ModCtrl)
	})
	time.Sleep(100 * time.Millisecond) // the status reaches the source
	ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	ctl.Sync()
	if e := app.drop(t, DropDrop); !e.ModsKnown || !e.Mods.Has(ModCtrl) {
		t.Errorf("DropDrop: mods %v, known %v, want Control", e.Mods, e.ModsKnown)
	}
	app.dragEnd(t)
	key(x11.EvKeyRelease)

	// Another client's drag, Control held all along.
	p := newDndPeer(t, ctl)
	key(x11.EvKeyPress)
	text := p.atom(t, x11MimeUTF8)
	id := uint32(w.Native())
	p.send(id, p.as.EnterMsg(id, p.sel.Window(), 5, []uint32{text}))
	p.send(id, p.as.PositionMsg(id, p.sel.Window(), 120, 120, 0, p.as.ActionCopy))
	e := app.drop(t, DropEnter)
	if !e.ModsKnown || !e.Mods.Has(ModCtrl) || !slices.Contains(e.Mimes, x11MimeUTF8) {
		t.Errorf("another client's drag: mods %v, known %v", e.Mods, e.ModsKnown)
	}
	p.send(id, p.as.LeaveMsg(id, p.sel.Window()))
	app.drop(t, DropLeave)
}

// On Wayland the modifiers come with the keyboard: a drop says what was
// held at the release, not what is when its data has come, and nothing
// while the app has no keyboard.
func TestWaylandDropMods(t *testing.T) {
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
	ww := w.be.(*wlWindow)
	const mime = "text/uri-list"
	for _, focused := range []bool{true, false} {
		c.mu.Lock()
		c.offered = map[string][]byte{mime: []byte("file:///x")}
		dev := c.dev
		c.mu.Unlock()
		b.kbFocus, b.mods = nil, 0
		if focused {
			b.kbFocus, b.mods = ww, ModCtrl
		}
		id := c.newID("wl_data_offer")
		c.send(dev, 0, id)                                                           // data_offer
		c.send(id, 0, mime)                                                          // offer
		c.send(id, 1, uint32(wayland.DndCopy))                                       // source_actions
		c.send(dev, 1, uint32(1), ww.surface.ID(), uint32(10<<8), uint32(50<<8), id) // enter
		wait := func(kind DropKind, released bool) {
			t.Helper()
			for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
				for e := range a.PollTimeout(10 * time.Millisecond) {
					de, ok := e.(DropEvent)
					if !ok || de.Kind != kind || de.Released != released {
						continue
					}
					if de.ModsKnown != focused || de.Mods.Has(ModCtrl) != focused {
						t.Errorf("focused %v, %v (released %v): mods %v, known %v", focused, kind, released, de.Mods, de.ModsKnown)
					}
					if kind == DropEnter {
						w.AcceptDrop(mime)
					}
					if released {
						b.mods = 0 // the key goes up before the data is there
					}
					return
				}
			}
			t.Fatalf("no %v", kind)
		}
		wait(DropEnter, false)
		c.send(id, 2, uint32(wayland.DndCopy)) // action
		c.send(dev, 4)                         // drop
		wait(DropMove, true)
		wait(DropDrop, false)
		b.conn.Roundtrip()
	}
}
