//go:build linux

package window

import (
	"encoding/binary"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/x11"
)

// The app's drags with lost releases, late or missing answers and
// targets or sources that go away (#47 comment 6411 B1, B2, S1, S2, S3,
// N3, N5; comment 6430 B3, N10, N12). Run with
//
//	Xvfb :99 -noreset & RADUI_E2E=1 DISPLAY=:99 go test -run X11Drag ./window

// dragRig is the app's window (at 100,100, 300x200) with a dndApp loop,
// and a peer client with an XdndAware window at 600,100 (200x200).
type dragRig struct {
	a   *App
	w   *Window
	id  uint32
	ctl *x11.Conn
	p   *dndPeer
	app *dndApp
	tgt uint32
}

func newDragRig(t *testing.T, before func(a *App, w *Window, ctl *x11.Conn)) *dragRig {
	t.Helper()
	a, w, ctl, _ := x11E2EWindow(t)
	// A run killed while a button was held (a timeout, a panic) leaves
	// it down on a -noreset server, and this test's press would be lost
	// (N18 of #47 comment 6444). A release of a button that is up does
	// nothing.
	for btn := uint8(1); btn <= 3; btn++ {
		ctl.FakeInput(x11.EvButtonRelease, btn, 0, 0)
	}
	ctl.Sync()
	p := newDndPeer(t, ctl)
	tgt, err := ctl.NewID()
	if err != nil {
		t.Fatal(err)
	}
	ctl.CreateWindow(tgt, ctl.Screen().Root, 600, 100, 200, 200, 0, 0, x11.Values{{Bit: x11.CWBackPixel, Val: 0x00ff00}})
	ctl.ChangeProperty32(tgt, p.as.Aware, x11.AtomAtom, 5)
	ctl.MapWindow(tgt)
	ctl.Sync()
	t.Cleanup(func() { ctl.DestroyWindow(tgt); ctl.Sync() })
	// The button stays down on the server if a test fails while it is
	// held, and the next test's press would be lost.
	t.Cleanup(func() { ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0); ctl.Sync() })
	if before != nil {
		before(a, w, ctl)
	}
	r := &dragRig{a: a, w: w, id: uint32(w.Native()), ctl: ctl, p: p, tgt: tgt}
	r.app = startDndApp(t, a, w)
	r.app.set("", map[string][]byte{x11MimeUTF8: []byte("dragged")})
	return r
}

func (r *dragRig) press(t *testing.T, x, y int16) {
	t.Helper()
	r.ctl.FakeInput(x11.EvMotionNotify, 0, x, y)
	r.ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	r.ctl.Sync()
	select {
	case ok := <-r.app.started:
		if !ok {
			t.Fatal("StartDrag returned false")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no button press")
	}
}

func (r *dragRig) moveTo(x, y int16) {
	r.ctl.FakeInput(x11.EvMotionNotify, 0, x, y)
	r.ctl.Sync()
}

func (r *dragRig) release() {
	r.ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	r.ctl.Sync()
}

// overTarget presses in the app's window, drags to the peer's window
// and returns the source window once the peer has the XdndPosition.
func (r *dragRig) overTarget(t *testing.T) uint32 {
	t.Helper()
	r.press(t, 150, 150)
	r.moveTo(650, 160)
	enter := r.p.msg(t, x11.DndEnter)
	r.p.msg(t, x11.DndPosition)
	return enter.From
}

// pointerIn waits for a pointer event of the app's window, which the
// drag no longer swallows.
func (r *dragRig) pointerIn(t *testing.T, what string) PointerEvent {
	t.Helper()
	return r.app.next(t, what, func(e Event) bool {
		pe, ok := e.(PointerEvent)
		return ok && pe.Window == r.w && pe.Kind != PointerLeave
	}).(PointerEvent)
}

func shorten(t *testing.T, v *time.Duration, d time.Duration) {
	old := *v
	*v = d
	t.Cleanup(func() { *v = old })
}

// TestX11DragRigStuckButtonE2E (N18 of #47 comment 6444): buttons 1 to
// 3 are left down on the server, as a killed run leaves them; a drag
// rig still works.
func TestX11DragRigStuckButtonE2E(t *testing.T) {
	needX11E2E(t)
	c, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	for btn := uint8(1); btn <= 3; btn++ {
		c.FakeInput(x11.EvButtonPress, btn, 0, 0)
	}
	c.Sync()
	c.Close()
	r := newDragRig(t, nil)
	src := r.overTarget(t)
	r.p.send(src, r.p.as.StatusMsg(src, r.tgt, true, r.p.as.ActionCopy))
	r.release()
	r.p.msg(t, x11.DndDrop)
	r.p.send(src, r.p.as.FinishedMsg(src, r.tgt, true, r.p.as.ActionCopy))
	if e := r.app.dragEnd(t); e.Action != DragCopy {
		t.Errorf("DragEnd %v, want DragCopy", e.Action)
	}
}

// TestX11DragUnmappedE2E (B1): the window is unmapped while the button
// is down, so the release goes elsewhere. The drag ends and the window
// gets the pointer again.
func TestX11DragUnmappedE2E(t *testing.T) {
	r := newDragRig(t, nil)
	src := r.overTarget(t)
	r.p.send(src, r.p.as.StatusMsg(src, r.tgt, true, r.p.as.ActionCopy))
	r.ctl.UnmapWindow(r.id)
	r.ctl.Sync()
	r.release()
	r.ctl.MapWindow(r.id)
	r.ctl.Sync()
	if e := r.app.dragEnd(t); e.Action != DragNone {
		t.Errorf("DragEnd %v, want DragNone", e.Action)
	}
	r.p.msg(t, x11.DndLeave)
	r.moveTo(160, 160)
	r.moveTo(170, 170)
	r.pointerIn(t, "pointer event after the drag")
	// A click is a click again.
	r.app.set("", nil)
	r.ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	r.ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	r.ctl.Sync()
	r.app.next(t, "click after the drag", func(e Event) bool { b, ok := e.(ButtonEvent); return ok && b.Pressed })
}

// TestX11DragNoButtonE2E (B1): a pointer event with no button down ends
// the drag as a release, here a MotionNotify another client sends.
func TestX11DragNoButtonE2E(t *testing.T) {
	r := newDragRig(t, nil)
	src := r.overTarget(t)
	r.p.send(src, r.p.as.StatusMsg(src, r.tgt, true, r.p.as.ActionCopy))
	time.Sleep(50 * time.Millisecond)
	var ev [32]byte
	le := binary.LittleEndian
	ev[0] = x11.EvMotionNotify
	le.PutUint32(ev[8:], r.ctl.Screen().Root)
	le.PutUint32(ev[12:], r.id)
	le.PutUint16(ev[20:], 650)
	le.PutUint16(ev[22:], 160)
	le.PutUint16(ev[24:], 550)
	le.PutUint16(ev[26:], 60)
	ev[30] = 1 // same screen; state 0: no button
	r.ctl.SendEvent(false, r.id, 0, ev)
	r.ctl.Flush()
	r.p.msg(t, x11.DndDrop)
	r.p.send(src, r.p.as.FinishedMsg(src, r.tgt, true, r.p.as.ActionCopy))
	if e := r.app.dragEnd(t); e.Action != DragCopy {
		t.Errorf("DragEnd %v, want DragCopy", e.Action)
	}
	r.release()
}

// TestX11DragMoveAfterReleaseE2E (B2): the pointer moves on after the
// release, before the target answered the last position. The drop goes
// to the window the button went up over.
func TestX11DragMoveAfterReleaseE2E(t *testing.T) {
	r := newDragRig(t, nil)
	r.app.set(x11MimeUTF8, map[string][]byte{x11MimeUTF8: []byte("dragged")}) // the app would take it
	src := r.overTarget(t)
	r.release()
	r.moveTo(250, 200) // back over the app's own window
	time.Sleep(100 * time.Millisecond)
	r.p.send(src, r.p.as.StatusMsg(src, r.tgt, true, r.p.as.ActionCopy))
	drop := r.p.msg(t, x11.DndDrop)
	if drop.Window != r.tgt {
		t.Errorf("drop %+v, want to %#x", drop, r.tgt)
	}
	r.p.none(t, x11.DndLeave, 100*time.Millisecond)
	r.p.send(src, r.p.as.FinishedMsg(src, r.tgt, true, r.p.as.ActionCopy))
	if e := r.app.dragEnd(t); e.Action != DragCopy {
		t.Errorf("DragEnd %v, want DragCopy", e.Action)
	}
	r.app.none(t, "drop on the app", func(e Event) bool { _, ok := e.(DropEvent); return ok })
}

// TestX11DragPointerBackE2E (S1): after the drop, while the drag waits
// for XdndFinished, the window has the pointer again.
func TestX11DragPointerBackE2E(t *testing.T) {
	r := newDragRig(t, nil)
	src := r.overTarget(t)
	r.p.send(src, r.p.as.StatusMsg(src, r.tgt, true, r.p.as.ActionCopy))
	r.release()
	r.p.msg(t, x11.DndDrop)
	r.app.set("", nil)
	r.app.drain()
	r.moveTo(160, 160)
	r.moveTo(170, 170)
	r.pointerIn(t, "pointer event while waiting for XdndFinished")
	r.ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	r.ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	r.ctl.Sync()
	r.app.next(t, "click while waiting for XdndFinished", func(e Event) bool {
		switch e := e.(type) {
		case DragEndEvent:
			t.Fatal("the drag ended before the click")
		case ButtonEvent:
			return e.Pressed
		}
		return false
	})
	r.p.send(src, r.p.as.FinishedMsg(src, r.tgt, true, r.p.as.ActionCopy))
	if e := r.app.dragEnd(t); e.Action != DragCopy {
		t.Errorf("DragEnd %v, want DragCopy", e.Action)
	}

	// Released over the app's window: the pointer is back at once, with
	// a PointerEnter there.
	r.app.set("", map[string][]byte{x11MimeUTF8: []byte("dragged")})
	r.press(t, 150, 150)
	r.app.drain()
	r.moveTo(160, 170)
	r.release()
	enter := r.app.next(t, "PointerEnter at the release", func(e Event) bool {
		switch e := e.(type) {
		case PointerEvent:
			return e.Kind == PointerEnter
		case DragEndEvent:
			t.Fatal("DragEnd before the PointerEnter")
		}
		return false
	}).(PointerEvent)
	if enter.X != 60 || enter.Y != 70 {
		t.Errorf("PointerEnter at %v,%v, want 60,70", enter.X, enter.Y)
	}
	if e := r.app.dragEnd(t); e.Action != DragNone {
		t.Errorf("DragEnd %v, want DragNone (the app refuses)", e.Action)
	}
}

// TestX11DropSourceGoneE2E (S2, and B3 of #47 comment 6430): a source
// sends XdndEnter and XdndPosition. A pointer event over the app does
// not end the drag while the source keeps sending; once the source has
// died, a pointer event ends it with a DropLeave after x11DropGoneWait.
// A drop for a drag the app is not following is refused.
func TestX11DropSourceGoneE2E(t *testing.T) {
	shorten(t, &x11DropGoneWait, 300*time.Millisecond)
	r := newDragRig(t, nil)
	r.app.set(x11MimeUTF8, nil)
	sc, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	as, err := sc.InternDndAtoms()
	if err != nil {
		t.Fatal(err)
	}
	src, _ := sc.NewID()
	sc.CreateWindow(src, sc.Screen().Root, 0, 0, 1, 1, 0, 0, nil)
	utf8, _ := sc.InternAtom("UTF8_STRING", false)
	sc.SendEvent(false, r.id, 0, as.EnterMsg(r.id, src, 5, []uint32{utf8}))
	sc.SendEvent(false, r.id, 0, as.PositionMsg(r.id, src, 150, 130, 0, as.ActionCopy))
	sc.Sync()
	r.app.drop(t, DropEnter)

	// The source is alive: its next position ends the wait a pointer
	// event started.
	leave := func(e Event) bool { de, ok := e.(DropEvent); return ok && de.Kind == DropLeave }
	r.moveTo(200, 200)
	time.Sleep(100 * time.Millisecond)
	sc.SendEvent(false, r.id, 0, as.PositionMsg(r.id, src, 160, 140, 0, as.ActionCopy))
	sc.Sync()
	time.Sleep(500 * time.Millisecond)
	r.app.none(t, "DropLeave from a live source", leave)

	sc.Close()
	time.Sleep(100 * time.Millisecond)
	r.app.none(t, "DropLeave before any pointer event", leave)
	start := time.Now()
	r.moveTo(210, 210)
	r.app.drop(t, DropLeave)
	if d := time.Since(start); d < 250*time.Millisecond || d > 2*time.Second {
		t.Errorf("DropLeave %v after the pointer event, want about 300ms", d)
	}

	// The peer's drop of a drag the app is not following is refused.
	ps := r.p.sel.Window()
	r.p.send(r.id, r.p.as.DropMsg(r.id, ps, 0))
	if fin := r.p.msg(t, x11.DndFinished); fin.Accept {
		t.Errorf("finished %+v: want refused", fin)
	}
}

// TestX11DropMotionAtReleaseE2E (B3 of #47 comment 6430): one radui App
// drags text to another. The source rides the implicit grab of its
// press, so motion right after the release reaches the target before
// the source's XdndDrop. The drop must still arrive.
func TestX11DropMotionAtReleaseE2E(t *testing.T) {
	r := newDragRig(t, nil)
	b := NewApp()
	if b.Err() != nil {
		t.Fatal(b.Err())
	}
	t.Cleanup(b.Close)
	wb, err := b.NewWindow(Options{Title: "x11 e2e drop target", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	r.ctl.ConfigureWindow(uint32(wb.Native()), x11.Values{{Bit: x11.ConfigX, Val: 900}, {Bit: x11.ConfigY, Val: 100}})
	r.ctl.Sync()
	for range b.PollTimeout(200 * time.Millisecond) {
	}
	tb := startDndApp(t, b, wb)
	tb.set(x11MimeUTF8, nil)

	for i := range 3 {
		r.press(t, 150, 150)
		r.moveTo(950, 150)
		tb.drop(t, DropEnter)
		r.moveTo(960, 160)
		tb.drop(t, DropMove)
		time.Sleep(150 * time.Millisecond) // the status reaches the source
		// The release and a motion of 2 pixels in one burst.
		r.ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
		r.ctl.FakeInput(x11.EvMotionNotify, 0, 962, 160)
		r.ctl.Sync()
		e := tb.next(t, "DropDrop", func(e Event) bool {
			de, ok := e.(DropEvent)
			if ok && de.Kind == DropLeave {
				t.Fatalf("round %d: DropLeave instead of the drop", i)
			}
			return ok && de.Kind == DropDrop
		}).(DropEvent)
		if e.Mime != x11MimeUTF8 || string(e.Data) != "dragged" {
			t.Errorf("round %d: DropDrop %q %q", i, e.Mime, e.Data)
		}
		if e := r.app.dragEnd(t); e.Action != DragCopy {
			t.Errorf("round %d: DragEnd %v, want DragCopy", i, e.Action)
		}
		// No late DropLeave from the wait the motion started.
		time.Sleep(x11DropGoneWait + 200*time.Millisecond)
		tb.none(t, "DropLeave after the drop", func(e Event) bool {
			de, ok := e.(DropEvent)
			return ok && de.Kind == DropLeave
		})
		r.moveTo(150, 150)
	}
}

// TestX11DropImplicitGrabE2E (B3 of #47 comment 6430): a raw client
// drags with only the implicit grab of a press on its own window. After
// the release the pointer moves over the app, and the XdndDrop comes
// 30 ms later. The drop must arrive and be finished as accepted.
func TestX11DropImplicitGrabE2E(t *testing.T) { dropImplicitGrab(t, 0, 0) }

// TestX11DropStalledE2E (S4 of #47 comment 6444): as
// TestX11DropImplicitGrabE2E, but the app's handler of the pointer event
// after the release takes 1.3 s, longer than x11DropGoneWait. The
// source's XdndDrop is queued in the socket by then; it must be read
// before the source is taken as gone. The flood case (S5 of #76 comment
// 6486) queues 2000 ignored XdndPositions from another window before the
// XdndDrop, more than the connection's 512-packet channel holds, as a
// fast mouse's motion would during the stall. It catches the old bug only
// part of the time; TestX11DropExpiredBacklog is the deterministic guard.
func TestX11DropStalledE2E(t *testing.T) {
	if x11DropGoneWait != time.Second {
		t.Fatalf("x11DropGoneWait %v: the stall below assumes 1s", x11DropGoneWait)
	}
	t.Run("plain", func(t *testing.T) { dropImplicitGrab(t, 1300*time.Millisecond, 0) })
	t.Run("flood", func(t *testing.T) { dropImplicitGrab(t, 1300*time.Millisecond, 2000) })
}

// dropImplicitGrab runs the implicit-grab drop; stall, when not 0, is
// how long the app's handler of the pointer event after the release
// takes, and flood is how many XdndPositions from a window that is not
// the drag's source are queued for the app before the XdndDrop.
func dropImplicitGrab(t *testing.T, stall time.Duration, flood int) {
	r := newDragRig(t, nil)
	r.app.set(x11MimeUTF8, nil)
	sc, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sc.Close() })
	p := newDndPeer(t, sc)
	gw, err := sc.NewID()
	if err != nil {
		t.Fatal(err)
	}
	sc.CreateWindow(gw, sc.Screen().Root, 600, 400, 100, 100, 0, 0,
		x11.Values{{Bit: x11.CWEventMask, Val: x11.ButtonPressMask | x11.ButtonReleaseMask}})
	sc.MapWindow(gw)
	sc.Sync()
	src := p.sel.Window()
	utf8 := p.atom(t, "UTF8_STRING")
	if err := p.sel.Offer(p.as.Selection, 0, map[uint32][]byte{utf8: []byte("grabbed")}); err != nil {
		t.Fatal(err)
	}

	// The press on the client's window gives it the implicit grab.
	r.ctl.FakeInput(x11.EvMotionNotify, 0, 620, 420)
	r.ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	r.ctl.Sync()
	pressed := false
	for end := time.Now().Add(5 * time.Second); !pressed && time.Now().Before(end); {
		sc.Wait(20 * time.Millisecond)
		for _, ev := range sc.Events() {
			pressed = pressed || x11.Code(ev) == x11.EvButtonPress
		}
	}
	if !pressed {
		t.Fatal("the source got no button press")
	}
	r.moveTo(150, 130)
	p.send(r.id, p.as.EnterMsg(r.id, src, 5, []uint32{utf8}))
	p.send(r.id, p.as.PositionMsg(r.id, src, 150, 130, 0, p.as.ActionCopy))
	r.app.drop(t, DropEnter)
	if st := p.msg(t, x11.DndStatus); !st.Accept {
		t.Fatalf("status %+v: want accepted", st)
	}
	r.app.none(t, "pointer event under the source's grab", func(e Event) bool {
		_, ok := e.(PointerEvent)
		return ok
	})

	r.app.stallNext(stall)
	r.ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	r.ctl.FakeInput(x11.EvMotionNotify, 0, 152, 130)
	r.ctl.Sync()
	// The motion reached the app: the grab is over.
	r.pointerIn(t, "pointer event after the source's release")
	time.Sleep(30 * time.Millisecond)
	for range flood {
		// Another source's positions: ignored, and they do not show
		// that the drag's source is alive.
		sc.SendEvent(false, r.id, 0, p.as.PositionMsg(r.id, gw, 152, 130, 0, p.as.ActionCopy))
	}
	p.send(r.id, p.as.DropMsg(r.id, src, 0))
	if fin := p.msg(t, x11.DndFinished); !fin.Accept || fin.Action != p.as.ActionCopy {
		t.Errorf("finished %+v: want an accepted copy", fin)
	}
	e := r.app.next(t, "DropDrop", func(e Event) bool {
		de, ok := e.(DropEvent)
		if ok && de.Kind == DropLeave {
			t.Fatal("DropLeave instead of the drop")
		}
		return ok && de.Kind == DropDrop
	}).(DropEvent)
	if string(e.Data) != "grabbed" {
		t.Errorf("DropDrop %q", e.Data)
	}
}

// TestX11DragOtherButtonE2E (N12 of #47 comment 6430): the release of
// another button during the drag does not drop; the release of the
// drag's button does.
func TestX11DragOtherButtonE2E(t *testing.T) {
	r := newDragRig(t, nil)
	t.Cleanup(func() { r.ctl.FakeInput(x11.EvButtonRelease, 3, 0, 0); r.ctl.Sync() })
	src := r.overTarget(t)
	r.p.send(src, r.p.as.StatusMsg(src, r.tgt, true, r.p.as.ActionCopy))
	r.ctl.FakeInput(x11.EvButtonPress, 3, 0, 0)
	r.ctl.FakeInput(x11.EvButtonRelease, 3, 0, 0)
	r.ctl.Sync()
	r.p.none(t, x11.DndDrop, 300*time.Millisecond)
	r.release()
	r.p.msg(t, x11.DndDrop)
	r.p.send(src, r.p.as.FinishedMsg(src, r.tgt, true, r.p.as.ActionCopy))
	if e := r.app.dragEnd(t); e.Action != DragCopy {
		t.Errorf("DragEnd %v, want DragCopy", e.Action)
	}
}

// TestX11DragStalePressE2E (N15 of #47 comment 6444): button 1 is
// pressed, then button 3 is pressed and released, and the drag starts on
// a motion, so the latest press (3) is not a button still held. The
// release of an unrelated button 2 during the drag does not drop while
// button 1 is down; the release of button 1 does.
func TestX11DragStalePressE2E(t *testing.T) {
	r := newDragRig(t, nil)
	t.Cleanup(func() {
		r.ctl.FakeInput(x11.EvButtonRelease, 2, 0, 0)
		r.ctl.FakeInput(x11.EvButtonRelease, 3, 0, 0)
		r.ctl.Sync()
	})
	r.app.set("", nil) // no drag on the presses
	r.ctl.FakeInput(x11.EvMotionNotify, 0, 150, 150)
	r.ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	r.ctl.FakeInput(x11.EvButtonPress, 3, 0, 0)
	r.ctl.FakeInput(x11.EvButtonRelease, 3, 0, 0)
	r.ctl.Sync()
	r.app.next(t, "release of button 3", func(e Event) bool {
		be, ok := e.(ButtonEvent)
		return ok && be.Button == ButtonRight && !be.Pressed
	})
	r.app.set("", map[string][]byte{x11MimeUTF8: []byte("dragged")})
	r.app.dragOnMove()
	r.moveTo(160, 160)
	select {
	case ok := <-r.app.started:
		if !ok {
			t.Fatal("StartDrag returned false")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no motion to start the drag")
	}
	r.moveTo(650, 160)
	enter := r.p.msg(t, x11.DndEnter)
	r.p.msg(t, x11.DndPosition)
	src := enter.From
	r.p.send(src, r.p.as.StatusMsg(src, r.tgt, true, r.p.as.ActionCopy))
	time.Sleep(100 * time.Millisecond)
	r.ctl.FakeInput(x11.EvButtonPress, 2, 0, 0)
	r.ctl.FakeInput(x11.EvButtonRelease, 2, 0, 0)
	r.ctl.Sync()
	r.p.none(t, x11.DndDrop, 300*time.Millisecond)
	r.release()
	r.p.msg(t, x11.DndDrop)
	r.p.send(src, r.p.as.FinishedMsg(src, r.tgt, true, r.p.as.ActionCopy))
	if e := r.app.dragEnd(t); e.Action != DragCopy {
		t.Errorf("DragEnd %v, want DragCopy", e.Action)
	}
}

// TestX11DragEscapeFocusE2E (N10 of #47 comment 6430): the focus moves
// away while the Escape that cancelled a drag is still held, so its
// release goes elsewhere. The next Escape is reported.
func TestX11DragEscapeFocusE2E(t *testing.T) {
	r := newDragRig(t, nil)
	esc := x11FindKey(r.a.be.(*x11Backend), 0xff1b)
	t.Cleanup(func() { r.ctl.FakeInput(x11.EvKeyRelease, esc, 0, 0); r.ctl.Sync() })
	r.overTarget(t)
	r.ctl.SetInputFocus(r.id)
	r.ctl.FakeInput(x11.EvKeyPress, esc, 0, 0)
	r.ctl.Sync()
	if e := r.app.dragEnd(t); e.Action != DragNone {
		t.Errorf("Escape: %v", e.Action)
	}
	r.release()
	r.ctl.SetInputFocus(r.tgt)
	r.ctl.Sync()
	time.Sleep(100 * time.Millisecond)
	r.ctl.FakeInput(x11.EvKeyRelease, esc, 0, 0)
	r.ctl.SetInputFocus(r.id)
	r.ctl.Sync()
	r.app.drain()
	r.ctl.FakeInput(x11.EvKeyPress, esc, 0, 0)
	r.ctl.FakeInput(x11.EvKeyRelease, esc, 0, 0)
	r.ctl.Sync()
	for _, pressed := range []bool{true, false} {
		r.app.next(t, "Escape key event after the focus came back", func(e Event) bool {
			k, ok := e.(KeyEvent)
			return ok && k.Key == KeyEscape && k.Pressed == pressed
		})
	}
}

// TestX11DragEscapeBusyFocusE2E (N19 of #76 comment 6486): as
// TestX11DragEscapeFocusE2E, but the app is busy when the focus comes
// back and a new Escape is pressed, so it reads the FocusIn only while
// that new Escape is held. The key state that counts is the one when the
// focus came back, so the new Escape is reported.
func TestX11DragEscapeBusyFocusE2E(t *testing.T) {
	r := newDragRig(t, nil)
	esc := x11FindKey(r.a.be.(*x11Backend), 0xff1b)
	t.Cleanup(func() { r.ctl.FakeInput(x11.EvKeyRelease, esc, 0, 0); r.ctl.Sync() })
	r.overTarget(t)
	r.ctl.SetInputFocus(r.id)
	r.ctl.FakeInput(x11.EvKeyPress, esc, 0, 0)
	r.ctl.Sync()
	if e := r.app.dragEnd(t); e.Action != DragNone {
		t.Errorf("Escape: %v", e.Action)
	}
	r.release()
	r.ctl.SetInputFocus(r.tgt)
	r.ctl.Sync()
	time.Sleep(100 * time.Millisecond)
	r.ctl.FakeInput(x11.EvKeyRelease, esc, 0, 0)
	r.ctl.Sync()
	r.app.drain()
	// The app's handler of the pointer event takes 400 ms. Meanwhile
	// the focus comes back and Escape is pressed again; it is released
	// after the app has read the FocusIn, within the 660 ms before the
	// server's auto-repeat.
	r.app.stallNext(400 * time.Millisecond)
	r.moveTo(150, 150)
	r.pointerIn(t, "pointer event to stall on")
	r.ctl.SetInputFocus(r.id)
	r.ctl.FakeInput(x11.EvKeyPress, esc, 0, 0)
	r.ctl.Sync()
	time.Sleep(500 * time.Millisecond)
	r.ctl.FakeInput(x11.EvKeyRelease, esc, 0, 0)
	r.ctl.Sync()
	for _, pressed := range []bool{true, false} {
		r.app.next(t, "Escape key event pressed while the app was busy", func(e Event) bool {
			k, ok := e.(KeyEvent)
			return ok && k.Key == KeyEscape && k.Pressed == pressed && !k.Repeat
		})
	}
}

// TestX11DragEscapeRepeatE2E (N16 of #47 comment 6444): while the
// Escape that cancelled a drag is held, the focus moves to another of
// the app's windows. The key's auto-repeat presses there are not a new
// Escape; its release ends the swallowing, and the next Escape is
// reported.
func TestX11DragEscapeRepeatE2E(t *testing.T) {
	var w2 *Window
	r := newDragRig(t, func(a *App, w *Window, ctl *x11.Conn) {
		var err error
		w2, err = a.NewWindow(Options{Title: "x11 e2e second", Width: 200, Height: 100})
		if err != nil {
			t.Fatal(err)
		}
		ctl.ConfigureWindow(uint32(w2.Native()), x11.Values{{Bit: x11.ConfigX, Val: 100}, {Bit: x11.ConfigY, Val: 500}})
		ctl.Sync()
		for range a.PollTimeout(200 * time.Millisecond) {
		}
	})
	esc := x11FindKey(r.a.be.(*x11Backend), 0xff1b)
	// Without the server's auto-repeat the test would pass without
	// testing the repeats (N21 of #76 comment 6486).
	if kc, err := r.ctl.GetKeyboardControl(); err != nil {
		t.Fatal(err)
	} else if !kc.Repeats(esc) {
		t.Skip("the server does not auto-repeat Escape (xset r on)")
	}
	t.Cleanup(func() { r.ctl.FakeInput(x11.EvKeyRelease, esc, 0, 0); r.ctl.Sync() })
	r.overTarget(t)
	r.ctl.SetInputFocus(r.id)
	r.ctl.FakeInput(x11.EvKeyPress, esc, 0, 0)
	r.ctl.Sync()
	if e := r.app.dragEnd(t); e.Action != DragNone {
		t.Errorf("Escape: %v", e.Action)
	}
	r.release()
	r.ctl.SetInputFocus(uint32(w2.Native()))
	r.ctl.Sync()
	time.Sleep(100 * time.Millisecond)
	// The server's auto-repeat (660 ms delay by default) sends presses.
	time.Sleep(900 * time.Millisecond)
	r.ctl.FakeInput(x11.EvKeyRelease, esc, 0, 0)
	r.ctl.Sync()
	r.app.none(t, "Escape key event while the cancelling Escape is held", func(e Event) bool {
		k, ok := e.(KeyEvent)
		return ok && k.Key == KeyEscape
	})
	r.ctl.FakeInput(x11.EvKeyPress, esc, 0, 0)
	r.ctl.FakeInput(x11.EvKeyRelease, esc, 0, 0)
	r.ctl.Sync()
	for _, pressed := range []bool{true, false} {
		k := r.app.next(t, "Escape key event after the release", func(e Event) bool {
			k, ok := e.(KeyEvent)
			return ok && k.Key == KeyEscape && k.Pressed == pressed
		}).(KeyEvent)
		if k.Window != w2 || k.Repeat {
			t.Errorf("Escape %+v: want a new press on the second window", k)
		}
	}
}

// TestX11DragStatusTimeoutE2E (S3): the target never answers the last
// position: the drag ends with DragNone after x11DndStatusWait and
// leaves the target.
func TestX11DragStatusTimeoutE2E(t *testing.T) {
	shorten(t, &x11DndStatusWait, 300*time.Millisecond)
	r := newDragRig(t, nil)
	r.overTarget(t)
	start := time.Now()
	r.release()
	if e := r.app.dragEnd(t); e.Action != DragNone {
		t.Errorf("DragEnd %v, want DragNone", e.Action)
	}
	if d := time.Since(start); d < 250*time.Millisecond || d > 1500*time.Millisecond {
		t.Errorf("DragEnd after %v, want about 300ms", d)
	}
	r.p.msg(t, x11.DndLeave)
}

// TestX11DragFinishTimeoutE2E (S3, N5): the target takes the drop and
// never finishes: the drag ends with DragNone after x11DndFinishWait,
// and the target can still read the data until the next drag.
func TestX11DragFinishTimeoutE2E(t *testing.T) {
	shorten(t, &x11DndFinishWait, 300*time.Millisecond)
	r := newDragRig(t, nil)
	src := r.overTarget(t)
	r.p.send(src, r.p.as.StatusMsg(src, r.tgt, true, r.p.as.ActionCopy))
	r.release()
	drop := r.p.msg(t, x11.DndDrop)
	start := time.Now()
	if e := r.app.dragEnd(t); e.Action != DragNone {
		t.Errorf("DragEnd %v, want DragNone", e.Action)
	}
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("DragEnd after %v, want about 300ms", d)
	}
	utf8 := r.p.atom(t, "UTF8_STRING")
	if _, got, err := r.p.sel.ConvertAt(r.p.as.Selection, utf8, drop.Time); err != nil || string(got) != "dragged" {
		t.Errorf("read after the finish timeout: %q, %v", got, err)
	}
	// The next drag replaces the offer.
	r.app.set("", map[string][]byte{x11MimeUTF8: []byte("second")})
	r.press(t, 150, 150)
	if _, got, err := r.p.sel.ConvertAt(r.p.as.Selection, utf8, drop.Time); err == nil {
		t.Errorf("old drop still read after the next drag: %q", got)
	}
	r.release()
	r.app.dragEnd(t)
}

// TestX11DragTargetDestroyedE2E (S3): the target window is destroyed
// during the drag. The drag ends with DragNone and the app goes on.
func TestX11DragTargetDestroyedE2E(t *testing.T) {
	shorten(t, &x11DndStatusWait, 300*time.Millisecond)
	r := newDragRig(t, nil)
	r.overTarget(t)
	r.ctl.DestroyWindow(r.tgt)
	r.ctl.Sync()
	r.release()
	if e := r.app.dragEnd(t); e.Action != DragNone {
		t.Errorf("DragEnd %v, want DragNone", e.Action)
	}
	if err := r.a.Err(); err != nil {
		t.Fatalf("app error after the target went away: %v", err)
	}
	r.app.set("", nil)
	r.moveTo(160, 160)
	r.moveTo(170, 170)
	r.pointerIn(t, "pointer event after the drag")
}

// TestX11DragFromPopupE2E (N3): a drag from a popup that holds the
// pointer grab leaves the popup.
func TestX11DragFromPopupE2E(t *testing.T) {
	var m *Window
	r := newDragRig(t, func(a *App, w *Window, ctl *x11.Conn) {
		ctl.FakeInput(x11.EvMotionNotify, 0, 120, 120)
		ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
		ctl.Sync()
		for range a.PollTimeout(50 * time.Millisecond) {
		}
		var err error
		m, err = w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 20}, Width: 100, Height: 80, Grab: true})
		if err != nil {
			t.Fatal(err)
		}
		if xb := a.be.(*x11Backend); xb.grabber == nil || !xb.ptrGrab {
			t.Fatal("the popup holds no pointer grab")
		}
		ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
		ctl.Sync()
		for range a.PollTimeout(100 * time.Millisecond) {
		}
	})
	px, py := m.Position()
	r.press(t, int16(100+px+30), int16(100+py+30))
	r.moveTo(650, 160)
	enter := r.p.msg(t, x11.DndEnter)
	r.p.msg(t, x11.DndPosition)
	r.p.send(enter.From, r.p.as.StatusMsg(enter.From, r.tgt, true, r.p.as.ActionCopy))
	r.release()
	r.p.msg(t, x11.DndDrop)
	r.p.send(enter.From, r.p.as.FinishedMsg(enter.From, r.tgt, true, r.p.as.ActionCopy))
	if e := r.app.dragEnd(t); e.Action != DragCopy || e.Window != m {
		t.Errorf("DragEnd %v from %p, want DragCopy from the popup", e.Action, e.Window)
	}
}

// TestX11DropReadPumpsE2E: while the app reads a drop from a slow
// source, it still answers _NET_WM_PING (x11.Selections.Pump), and the
// drop arrives once the source answers.
func TestX11DropReadPumpsE2E(t *testing.T) {
	r := newDragRig(t, nil)
	r.app.set(x11MimeUTF8, nil)
	p, ctl, id := r.p, r.ctl, r.id
	root := ctl.Screen().Root
	protocols, _ := ctl.InternAtom("WM_PROTOCOLS", false)
	ping, _ := ctl.InternAtom("_NET_WM_PING", false)
	ctl.ChangeWindowAttributes(root, x11.Values{{Bit: x11.CWEventMask, Val: x11.SubstructureNotify}})
	t.Cleanup(func() { ctl.ChangeWindowAttributes(root, x11.Values{{Bit: x11.CWEventMask, Val: 0}}); ctl.Sync() })
	src := p.sel.Window()
	utf8 := p.atom(t, "UTF8_STRING")
	if err := p.sel.Offer(p.as.Selection, 0, map[uint32][]byte{utf8: []byte("slow")}); err != nil {
		t.Fatal(err)
	}
	p.send(id, p.as.EnterMsg(id, src, 5, []uint32{utf8}))
	p.send(id, p.as.PositionMsg(id, src, 150, 130, 0, p.as.ActionCopy))
	r.app.drop(t, DropEnter)
	p.msg(t, x11.DndStatus)
	p.send(id, p.as.DropMsg(id, src, 0))
	// Hold the app's request back while the app is pinged.
	var req []byte
	if ctl.WaitEvent(time.Now().Add(2*time.Second), func(ev []byte) (bool, bool) {
		if x11.Code(ev) == x11.EvSelectionRequest {
			req = ev
			return true, true
		}
		return false, false
	}) != nil {
		t.Fatal("no SelectionRequest for the drop")
	}
	ctl.SendEvent(false, id, 0, x11.ClientMessage(id, protocols, ping, 0, id))
	if ctl.WaitEvent(time.Now().Add(time.Second), func(ev []byte) (bool, bool) {
		if x11.Code(ev) != x11.EvClientMessage {
			return false, false
		}
		cm := x11.DecodeClientMessage(ev)
		ok := cm.Window == root && cm.Data[0] == ping && cm.Data[2] == id
		return ok, ok
	}) != nil {
		t.Error("_NET_WM_PING not answered while the drop was read")
	}
	r.app.none(t, "drop before the source answered", func(e Event) bool {
		de, ok := e.(DropEvent)
		return ok && de.Kind == DropDrop
	})
	p.sel.Handle(req)
	if fin := p.msg(t, x11.DndFinished); !fin.Accept {
		t.Errorf("finished %+v: want accepted", fin)
	}
	if dr := r.app.drop(t, DropDrop); string(dr.Data) != "slow" {
		t.Errorf("DropDrop %q", dr.Data)
	}
}
