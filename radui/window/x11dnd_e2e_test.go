//go:build linux

package window

import (
	"bytes"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
)

// dndApp runs an App's loop on its own goroutine, as an app does, while
// the test plays another client on the main goroutine. It accepts drops
// of the type in accept and starts a drag of drag on a button press.
type dndApp struct {
	a   *App
	w   *Window
	evs chan Event

	mu      sync.Mutex
	accept  string
	move    bool // accept with AcceptDropMove
	refuse  bool // call MoveFailed on a dropped move
	drag    map[string][]byte
	started chan bool
	// stall, when set, is how long the loop sleeps in its handler of
	// the next pointer event (a slow handler); it is used once.
	stall time.Duration
	// onMove: start the drag on the next pointer motion instead of on
	// a button press; used once, with drag.
	onMove bool

	stop, done chan struct{}
}

func startDndApp(t *testing.T, a *App, w *Window) *dndApp {
	d := &dndApp{a: a, w: w, evs: make(chan Event, 4096), started: make(chan bool, 16),
		stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(d.done)
		for {
			select {
			case <-d.stop:
				return
			default:
			}
			for e := range a.PollTimeout(10 * time.Millisecond) {
				d.mu.Lock()
				accept, move, drag, stall, onMove := d.accept, d.move, d.drag, d.stall, d.onMove
				refuse := d.refuse
				if _, ok := e.(PointerEvent); ok {
					d.stall = 0
				} else {
					stall = 0
				}
				d.mu.Unlock()
				switch e := e.(type) {
				case DropEvent:
					if e.Kind == DropEnter || e.Kind == DropMove {
						if move {
							e.Window.AcceptDropMove(accept)
						} else {
							e.Window.AcceptDrop(accept)
						}
					}
					if e.Kind == DropDrop && refuse {
						e.MoveFailed()
					}
				case ButtonEvent:
					if e.Pressed && drag != nil && !onMove {
						d.started <- e.Window.StartDrag(drag)
					}
				case PointerEvent:
					if e.Kind == PointerMove && drag != nil && onMove {
						d.mu.Lock()
						d.onMove, d.drag = false, nil // not again at a later press
						d.mu.Unlock()
						d.started <- e.Window.StartDrag(drag)
					}
				}
				switch e.(type) {
				case DropEvent, DragEndEvent, ButtonEvent, PointerEvent, ScaleEvent, KeyEvent:
					d.evs <- e
				}
				time.Sleep(stall) // after the test has the event
			}
		}
	}()
	t.Cleanup(d.close)
	return d
}

func (d *dndApp) close() {
	select {
	case <-d.stop:
	default:
		close(d.stop)
		<-d.done
	}
}

// stallNext makes the loop's handler of the next pointer event take dt.
func (d *dndApp) stallNext(dt time.Duration) {
	d.mu.Lock()
	d.stall = dt
	d.mu.Unlock()
}

// dragOnMove makes the loop start its drag on the next pointer motion
// rather than on a button press.
func (d *dndApp) dragOnMove() {
	d.mu.Lock()
	d.onMove = true
	d.mu.Unlock()
}

func (d *dndApp) set(accept string, drag map[string][]byte) {
	d.mu.Lock()
	d.accept, d.drag = accept, drag
	d.mu.Unlock()
}

// next returns the next event that ok takes, skipping others.
func (d *dndApp) next(t *testing.T, what string, ok func(Event) bool) Event {
	t.Helper()
	tm := time.NewTimer(5 * time.Second)
	defer tm.Stop()
	for {
		select {
		case e := <-d.evs:
			if ok(e) {
				return e
			}
		case <-tm.C:
			t.Fatalf("no %s", what)
			return nil
		}
	}
}

// drain drops the events queued now.
func (d *dndApp) drain() {
	time.Sleep(100 * time.Millisecond)
	for {
		select {
		case <-d.evs:
		default:
			return
		}
	}
}

// none checks that no event that bad takes is among those queued now.
func (d *dndApp) none(t *testing.T, what string, bad func(Event) bool) {
	t.Helper()
	time.Sleep(100 * time.Millisecond)
	for {
		select {
		case e := <-d.evs:
			if bad(e) {
				t.Errorf("unexpected %s: %#v", what, e)
			}
		default:
			return
		}
	}
}

func (d *dndApp) drop(t *testing.T, kind DropKind) DropEvent {
	t.Helper()
	return d.next(t, "drop event", func(e Event) bool {
		de, ok := e.(DropEvent)
		return ok && de.Kind == kind
	}).(DropEvent)
}

func (d *dndApp) dragEnd(t *testing.T) DragEndEvent {
	t.Helper()
	return d.next(t, "DragEndEvent", func(e Event) bool { _, ok := e.(DragEndEvent); return ok }).(DragEndEvent)
}

// dndPeer is another client taking part in drags: as a source it owns
// XdndSelection through its own Selections, as a target it has a mapped
// XdndAware window.
type dndPeer struct {
	c     *x11.Conn
	sel   *x11.Selections
	as    x11.DndAtoms
	queue []x11.DndMessage
}

func newDndPeer(t *testing.T, c *x11.Conn) *dndPeer {
	sel, err := x11.NewSelections(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sel.Close)
	as, err := c.InternDndAtoms()
	if err != nil {
		t.Fatal(err)
	}
	return &dndPeer{c: c, sel: sel, as: as}
}

func (p *dndPeer) atom(t *testing.T, name string) uint32 {
	a, err := p.c.InternAtom(name, false)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// msg waits for an XDND message of kind, serving selection requests
// meanwhile. Other XDND messages are kept for later calls.
func (p *dndPeer) msg(t *testing.T, kind x11.DndKind) x11.DndMessage {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		for i, m := range p.queue {
			if m.Kind == kind {
				p.queue = slices.Delete(p.queue, i, i+1)
				return m
			}
		}
		if err := p.c.Wait(20 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
		for _, ev := range p.c.Events() {
			if p.sel.Handle(ev) {
				continue
			}
			if m, ok := p.as.Decode(ev); ok {
				p.queue = append(p.queue, m)
			}
		}
	}
	t.Fatalf("no XDND message of kind %d", kind)
	return x11.DndMessage{}
}

// none checks that no XDND message of kind comes within d.
func (p *dndPeer) none(t *testing.T, kind x11.DndKind, d time.Duration) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); {
		p.c.Wait(20 * time.Millisecond)
		for _, ev := range p.c.Events() {
			if p.sel.Handle(ev) {
				continue
			}
			if m, ok := p.as.Decode(ev); ok {
				if m.Kind == kind {
					t.Fatalf("unexpected XDND message %+v", m)
				}
				p.queue = append(p.queue, m)
			}
		}
	}
}

func (p *dndPeer) send(dest uint32, ev [32]byte) {
	p.c.SendEvent(false, dest, 0, ev)
	p.c.Flush()
}

// TestX11DropE2E: another client drags text and a custom type over the
// app's window (at 100,100) and drops it; then a refused drop and a
// drag that leaves. Run with
//
//	Xvfb :99 -noreset & RADUI_E2E=1 DISPLAY=:99 go test -run X11Drop ./window
func TestX11DropE2E(t *testing.T) {
	a, w, ctl, _ := x11E2EWindow(t)
	p := newDndPeer(t, ctl)
	app := startDndApp(t, a, w)
	app.set(x11MimeUTF8, nil)
	id := uint32(w.Native())
	src := p.sel.Window()

	// Five types, so the target reads XdndTypeList.
	names := []string{"text/uri-list", "UTF8_STRING", "application/x-radui-e2e", "image/png", "STRING"}
	types := make([]uint32, len(names))
	for i, n := range names {
		types[i] = p.atom(t, n)
	}
	text := []byte("dropped ✓ text")
	data := map[uint32][]byte{types[0]: []byte("file:///tmp/a%20b\r\n"), types[1]: text, types[2]: []byte("custom")}
	ctl.ChangeProperty32(src, p.as.TypeList, x11.AtomAtom, types...)
	if err := p.sel.Offer(p.as.Selection, 0, data); err != nil {
		t.Fatal(err)
	}

	p.send(id, p.as.EnterMsg(id, src, 5, types))
	p.send(id, p.as.PositionMsg(id, src, 150, 130, 0, p.as.ActionCopy))
	enter := app.drop(t, DropEnter)
	if enter.X != 50 || enter.Y != 30 || enter.Window != w {
		t.Errorf("DropEnter at %v,%v, want 50,30", enter.X, enter.Y)
	}
	want := []string{"text/uri-list", "UTF8_STRING", x11MimeUTF8, "application/x-radui-e2e", "image/png", "STRING"}
	if !slices.Equal(enter.Mimes, want) {
		t.Errorf("Mimes = %q, want %q", enter.Mimes, want)
	}
	st := p.msg(t, x11.DndStatus)
	if !st.Accept || st.Action != p.as.ActionCopy || st.From != id || st.Window != src {
		t.Errorf("status %+v: want an accepted copy from %#x", st, id)
	}
	p.send(id, p.as.PositionMsg(id, src, 200, 150, 0, p.as.ActionCopy))
	if mv := app.drop(t, DropMove); mv.X != 100 || mv.Y != 50 {
		t.Errorf("DropMove at %v,%v, want 100,50", mv.X, mv.Y)
	}
	p.msg(t, x11.DndStatus)
	// The peer serves the app's read of XdndSelection while it waits
	// for XdndFinished, so that comes first.
	p.send(id, p.as.DropMsg(id, src, 0))
	if fin := p.msg(t, x11.DndFinished); !fin.Accept || fin.Action != p.as.ActionCopy || fin.From != id {
		t.Errorf("finished %+v: want accepted copy", fin)
	}
	dr := app.drop(t, DropDrop)
	if dr.Mime != x11MimeUTF8 || !bytes.Equal(dr.Data, text) || dr.X != 100 || dr.Y != 50 {
		t.Errorf("DropDrop %q %q at %v,%v", dr.Mime, dr.Data, dr.X, dr.Y)
	}

	// A file list, asked to move, with three types in the message: a copy,
	// unless the app lets it be moved (#285).
	app.set("text/uri-list", nil)
	for _, move := range []bool{false, true} {
		app.mu.Lock()
		app.move = move
		app.mu.Unlock()
		want, action := p.as.ActionCopy, DragCopy
		if move {
			want, action = p.as.ActionMove, DragMove
		}
		p.send(id, p.as.EnterMsg(id, src, 5, types[:3]))
		p.send(id, p.as.PositionMsg(id, src, 110, 110, 0, p.as.ActionMove))
		if e := app.drop(t, DropEnter); len(e.Mimes) != 4 {
			t.Errorf("Mimes from the message = %q", e.Mimes)
		}
		if st := p.msg(t, x11.DndStatus); !st.Accept || st.Action != want {
			t.Errorf("move %v: status %+v, want accepted with %d", move, st, want)
		}
		p.send(id, p.as.DropMsg(id, src, 0))
		if fin := p.msg(t, x11.DndFinished); !fin.Accept || fin.Action != want {
			t.Errorf("move %v: finished %+v, want accepted with %d", move, fin, want)
		}
		if dr := app.drop(t, DropDrop); dr.Mime != "text/uri-list" || string(dr.Data) != "file:///tmp/a%20b\r\n" || dr.Action != action {
			t.Errorf("move %v: DropDrop %q %q %v", move, dr.Mime, dr.Data, dr.Action)
		}
	}

	// A move that the app could not take after all: the source is told
	// that the drop was not accepted, so it keeps the data.
	app.mu.Lock()
	app.refuse = true
	app.mu.Unlock()
	p.send(id, p.as.EnterMsg(id, src, 5, types[:3]))
	p.send(id, p.as.PositionMsg(id, src, 115, 115, 0, p.as.ActionMove))
	app.drop(t, DropEnter)
	p.msg(t, x11.DndStatus)
	p.send(id, p.as.DropMsg(id, src, 0))
	if fin := p.msg(t, x11.DndFinished); fin.Accept {
		t.Errorf("finished %+v after MoveFailed: want not accepted", fin)
	}
	app.drop(t, DropDrop)
	app.mu.Lock()
	app.move, app.refuse = false, false
	app.mu.Unlock()

	// Nothing accepted: the drop is refused and reported as a leave.
	app.set("", nil)
	p.send(id, p.as.EnterMsg(id, src, 5, types[:3]))
	p.send(id, p.as.PositionMsg(id, src, 120, 120, 0, p.as.ActionCopy))
	app.drop(t, DropEnter)
	if st := p.msg(t, x11.DndStatus); st.Accept {
		t.Errorf("status %+v: want refused", st)
	}
	p.send(id, p.as.DropMsg(id, src, 0))
	app.drop(t, DropLeave)
	if fin := p.msg(t, x11.DndFinished); fin.Accept {
		t.Errorf("finished %+v: want not accepted", fin)
	}

	// A drag that leaves.
	p.send(id, p.as.EnterMsg(id, src, 5, types[:3]))
	p.send(id, p.as.PositionMsg(id, src, 120, 120, 0, p.as.ActionCopy))
	app.drop(t, DropEnter)
	p.msg(t, x11.DndStatus)
	p.send(id, p.as.LeaveMsg(id, src))
	app.drop(t, DropLeave)

	// At scale 2 the position is in logical units.
	root := ctl.Screen().Root
	ctl.ChangeProperty(root, x11.AtomResourceManager, x11.AtomString, 8, []byte("Xft.dpi:\t192\n"))
	ctl.Sync()
	defer func() { ctl.DeleteProperty(root, x11.AtomResourceManager); ctl.Sync() }()
	app.next(t, "ScaleEvent", func(e Event) bool { s, ok := e.(ScaleEvent); return ok && s.Scale == 2 })
	app.set(x11MimeUTF8, nil)
	p.send(id, p.as.EnterMsg(id, src, 5, types[:3]))
	p.send(id, p.as.PositionMsg(id, src, 160, 140, 0, p.as.ActionCopy))
	if e := app.drop(t, DropEnter); e.X != 30 || e.Y != 20 {
		t.Errorf("DropEnter at scale 2 at %v,%v, want 30,20", e.X, e.Y)
	}
	p.msg(t, x11.DndStatus)
	p.send(id, p.as.LeaveMsg(id, src))
	app.drop(t, DropLeave)
}

// TestX11DragE2E: the app drags text out of its window (at 100,100)
// with XTEST to another client's XdndAware window (at 600,100), which
// reads both types and finishes with a move; then a drag dropped on
// nothing, a drag ended with Escape, and a drag dropped on the app's
// own window.
func TestX11DragE2E(t *testing.T) {
	a, w, ctl, _ := x11E2EWindow(t)
	p := newDndPeer(t, ctl)
	tgt, err := ctl.NewID()
	if err != nil {
		t.Fatal(err)
	}
	ctl.CreateWindow(tgt, ctl.Screen().Root, 600, 100, 200, 200, 0, 0, x11.Values{{Bit: x11.CWBackPixel, Val: 0x00ff00}})
	ctl.ChangeProperty32(tgt, p.as.Aware, x11.AtomAtom, 5)
	ctl.MapWindow(tgt)
	ctl.Sync()
	defer func() { ctl.DestroyWindow(tgt); ctl.Sync() }()
	// The button stays down on the server if the test fails while it is
	// held, and every later test's press would be lost.
	t.Cleanup(func() { ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0); ctl.Sync() })

	esc := x11FindKey(a.be.(*x11Backend), 0xff1b)
	app := startDndApp(t, a, w)
	text := "dragged ✓"
	data := map[string][]byte{x11MimeUTF8: []byte(text), "application/x-radui-e2e": []byte("custom")}
	app.set("", data)
	press := func(x, y int16) {
		t.Helper()
		ctl.FakeInput(x11.EvMotionNotify, 0, x, y)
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
	}
	moveTo := func(x, y int16) {
		ctl.FakeInput(x11.EvMotionNotify, 0, x, y)
		ctl.Sync()
	}
	release := func() {
		ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
		ctl.Sync()
	}

	press(150, 150)
	// The app sees its press released and the pointer leave.
	app.next(t, "release", func(e Event) bool { b, ok := e.(ButtonEvent); return ok && !b.Pressed })
	moveTo(650, 160)
	enter := p.msg(t, x11.DndEnter)
	if enter.Version != 5 || enter.Window != tgt {
		t.Errorf("enter %+v", enter)
	}
	var names []string
	for _, a := range enter.Types {
		n, _ := ctl.GetAtomName(a)
		names = append(names, n)
	}
	slices.Sort(names)
	if want := []string{"UTF8_STRING", "application/x-radui-e2e", x11MimeUTF8}; !slices.Equal(names, want) {
		t.Errorf("types %q, want %q", names, want)
	}
	pos := p.msg(t, x11.DndPosition)
	if pos.RootX != 650 || pos.RootY != 160 || pos.Action != p.as.ActionCopy || pos.From != enter.From {
		t.Errorf("position %+v", pos)
	}
	src := enter.From
	p.send(src, p.as.StatusMsg(src, tgt, true, p.as.ActionCopy))
	moveTo(660, 170)
	p.msg(t, x11.DndPosition)
	p.send(src, p.as.StatusMsg(src, tgt, true, p.as.ActionMove))
	release()
	drop := p.msg(t, x11.DndDrop)
	for name, want := range map[string]string{"UTF8_STRING": text, x11MimeUTF8: text, "application/x-radui-e2e": "custom"} {
		_, got, err := p.sel.ConvertAt(p.as.Selection, p.atom(t, name), drop.Time)
		if err != nil || string(got) != want {
			t.Errorf("reading %s: %q, %v; want %q", name, got, err, want)
		}
	}
	p.send(src, p.as.FinishedMsg(src, tgt, true, p.as.ActionMove))
	if e := app.dragEnd(t); e.Action != DragMove || e.Window != w || e.Kind != DragEndDropped {
		t.Errorf("DragEnd %v %v, want DragMove, dropped", e.Action, e.Kind)
	} else if sc := w.Scale(); !e.ScreenKnown || e.ScreenX != int(math.Round(660/sc)) || e.ScreenY != int(math.Round(170/sc)) {
		t.Errorf("DragEnd at %d,%d (%v), want the release's root point 660,170 at scale %v", e.ScreenX, e.ScreenY, e.ScreenKnown, sc)
	}
	// The selection is no longer served.
	if _, _, err := p.sel.ConvertAt(p.as.Selection, p.atom(t, "UTF8_STRING"), 0); err == nil {
		t.Error("XdndSelection still served after the drag")
	}

	// Dropped on the root: no target.
	press(150, 150)
	moveTo(1000, 700)
	release()
	if e := app.dragEnd(t); e.Action != DragNone || e.Kind != DragEndDropped || !e.ScreenKnown {
		t.Errorf("drop on nothing: %v %v %v, want DragNone, dropped, with a point", e.Action, e.Kind, e.ScreenKnown)
	} else if sc := w.Scale(); e.ScreenX != int(math.Round(1000/sc)) || e.ScreenY != int(math.Round(700/sc)) {
		t.Errorf("drop on nothing at %d,%d, want 1000,700 at scale %v", e.ScreenX, e.ScreenY, sc)
	}
	moveTo(150, 150)

	// A target that refuses: the source leaves.
	press(150, 150)
	moveTo(650, 160)
	p.msg(t, x11.DndEnter)
	p.msg(t, x11.DndPosition)
	p.send(src, p.as.StatusMsg(src, tgt, false, 0))
	release()
	p.msg(t, x11.DndLeave)
	if e := app.dragEnd(t); e.Action != DragNone {
		t.Errorf("refused drop: %v", e.Action)
	}

	// Escape cancels.
	press(150, 150)
	moveTo(650, 160)
	p.msg(t, x11.DndEnter)
	p.msg(t, x11.DndPosition)
	p.send(src, p.as.StatusMsg(src, tgt, true, p.as.ActionCopy))
	ctl.SetInputFocus(uint32(w.Native()))
	ctl.FakeInput(x11.EvKeyPress, esc, 0, 0)
	ctl.Sync()
	time.Sleep(800 * time.Millisecond) // held past the auto-repeat delay
	ctl.FakeInput(x11.EvKeyRelease, esc, 0, 0)
	ctl.Sync()
	p.msg(t, x11.DndLeave)
	if e := app.dragEnd(t); e.Action != DragNone || e.Kind != DragEndCancelled || !e.ScreenKnown {
		t.Errorf("Escape: %v %v %v, want DragNone, cancelled, with a point", e.Action, e.Kind, e.ScreenKnown)
	} else if sc := w.Scale(); e.ScreenX != int(math.Round(650/sc)) || e.ScreenY != int(math.Round(160/sc)) {
		t.Errorf("Escape at %d,%d, want the pointer's 650,160 at scale %v", e.ScreenX, e.ScreenY, sc)
	}
	release()
	p.none(t, x11.DndDrop, 200*time.Millisecond)
	// Neither the Escape press nor its auto-repeat presses nor its
	// release is reported (N2 of #47 comment 6411).
	app.none(t, "Escape key event", func(e Event) bool {
		k, ok := e.(KeyEvent)
		return ok && k.Key == KeyEscape
	})

	// Onto the app's own window: both ends are the app.
	app.set(x11MimeUTF8, data)
	press(150, 150)
	moveTo(250, 200)
	// The drag starts where the button was pressed.
	if e := app.drop(t, DropEnter); e.X != 50 || e.Y != 50 || !slices.Contains(e.Mimes, "UTF8_STRING") {
		t.Errorf("self DropEnter %v,%v %q", e.X, e.Y, e.Mimes)
	}
	if e := app.drop(t, DropMove); e.X != 150 || e.Y != 100 {
		t.Errorf("self DropMove %v,%v", e.X, e.Y)
	}
	time.Sleep(100 * time.Millisecond) // the status reaches the source
	release()
	if e := app.drop(t, DropDrop); e.Mime != x11MimeUTF8 || string(e.Data) != text {
		t.Errorf("self DropDrop %q %q", e.Mime, e.Data)
	}
	if e := app.dragEnd(t); e.Action != DragCopy {
		t.Errorf("self drop: %v", e.Action)
	}
}

// TestX11DragLateE2E: the app is busy while the pointer leaves its window
// and the button goes up, so StartDrag comes when the button is up
// already. The drag is dropped where it went up: on the app's other
// window, on another client's, or on nothing (#172), also when a click or
// a press waits behind it (#187). A StartDrag after the app was given the
// release is refused.
func TestX11DragLateE2E(t *testing.T) {
	a, w, ctl, poll := x11E2EWindow(t)
	w2, err := a.NewWindow(Options{Title: "x11 e2e target", Width: 200, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	ctl.ConfigureWindow(uint32(w2.Native()), x11.Values{{Bit: x11.ConfigX, Val: 600}, {Bit: x11.ConfigY, Val: 100}})
	ctl.Sync()
	poll(200 * time.Millisecond)
	p := newDndPeer(t, ctl)
	tgt, err := ctl.NewID()
	if err != nil {
		t.Fatal(err)
	}
	ctl.CreateWindow(tgt, ctl.Screen().Root, 600, 400, 200, 200, 0, 0, x11.Values{{Bit: x11.CWBackPixel, Val: 0x00ff00}})
	ctl.ChangeProperty32(tgt, p.as.Aware, x11.AtomAtom, 5)
	ctl.MapWindow(tgt)
	ctl.Sync()
	t.Cleanup(func() {
		ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
		ctl.DestroyWindow(tgt)
		ctl.Sync()
	})
	app := startDndApp(t, a, w)
	data := map[string][]byte{x11MimeUTF8: []byte("late")}
	drag := func(x, y int16, after ...func()) {
		t.Helper()
		app.set(x11MimeUTF8, nil)
		ctl.FakeInput(x11.EvMotionNotify, 0, 150, 150)
		ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
		ctl.Sync()
		app.next(t, "press", func(e Event) bool { b, ok := e.(ButtonEvent); return ok && b.Pressed })
		app.drain()
		app.stallNext(500 * time.Millisecond)
		ctl.FakeInput(x11.EvMotionNotify, 0, 155, 150)
		ctl.Sync()
		app.next(t, "move", func(e Event) bool { _, ok := e.(PointerEvent); return ok })
		app.set(x11MimeUTF8, data)
		app.dragOnMove()
		ctl.FakeInput(x11.EvMotionNotify, 0, x, y)
		ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
		// Where the pointer goes after the release does not matter.
		for _, f := range after {
			f()
		}
		ctl.FakeInput(x11.EvMotionNotify, 0, 1000, 700)
		ctl.Sync()
		if !<-app.started {
			t.Fatal("StartDrag refused the drag whose release the app had not seen")
		}
	}

	drag(650, 160)
	if e := app.drop(t, DropEnter); e.Window != w2 || e.X != 50 || e.Y != 60 {
		t.Errorf("DropEnter at %v,%v of %q, want 50,60 of the other window", e.X, e.Y, e.Window.Title())
	}
	if e := app.drop(t, DropDrop); e.Window != w2 || string(e.Data) != "late" {
		t.Errorf("DropDrop %q on %q", e.Data, e.Window.Title())
	}
	if e := app.dragEnd(t); e.Window != w || e.Action != DragCopy || e.Kind != DragEndDropped || e.ScreenX != 650 || e.ScreenY != 160 {
		t.Errorf("end %+v, want a copy dropped at 650,160", e)
	}

	// All of this waits with the drag; its release is still the first.
	press := func(button uint8) func() {
		return func() {
			ctl.FakeInput(x11.EvMotionNotify, 0, 200, 180)
			ctl.FakeInput(x11.EvButtonPress, button, 0, 0)
		}
	}
	up := func(button uint8) func() {
		return func() { ctl.FakeInput(x11.EvButtonRelease, button, 0, 0) }
	}
	for _, c := range []struct {
		name  string
		after []func()
		held  uint8 // still down when the drag starts
	}{
		{name: "a click", after: []func(){press(1), up(1)}},
		{name: "a right click", after: []func(){press(3), up(3)}},
		{name: "two clicks", after: []func(){press(1), up(1), press(1), up(1)}},
		{name: "a press", after: []func(){press(1)}, held: 1},
	} {
		drag(650, 160, c.after...)
		if e := app.drop(t, DropDrop); e.Window != w2 || e.X != 50 || e.Y != 60 || string(e.Data) != "late" {
			t.Errorf("%s behind it: DropDrop %q at %v,%v of %q", c.name, e.Data, e.X, e.Y, e.Window.Title())
		}
		if e := app.dragEnd(t); e.Action != DragCopy || e.ScreenX != 650 || e.ScreenY != 160 {
			t.Errorf("%s behind it: end %+v, want a copy dropped at 650,160", c.name, e)
		}
		if c.held != 0 {
			up(c.held)()
			ctl.Sync()
		}
		app.drain()
	}

	drag(650, 460)
	enter := p.msg(t, x11.DndEnter)
	p.msg(t, x11.DndPosition)
	p.send(enter.From, p.as.StatusMsg(enter.From, tgt, true, p.as.ActionCopy))
	drop := p.msg(t, x11.DndDrop)
	if _, got, err := p.sel.ConvertAt(p.as.Selection, p.atom(t, "UTF8_STRING"), drop.Time); err != nil || string(got) != "late" {
		t.Errorf("another client read %q, %v", got, err)
	}
	p.send(enter.From, p.as.FinishedMsg(enter.From, tgt, true, p.as.ActionCopy))
	if e := app.dragEnd(t); e.Action != DragCopy {
		t.Errorf("end on another client %+v", e)
	}

	drag(900, 700)
	if e := app.dragEnd(t); e.Action != DragNone || e.Kind != DragEndDropped {
		t.Errorf("end on nothing %+v, want none, dropped", e)
	}

	// The next press works, and once its release was given it is over.
	app.close()
	ctl.FakeInput(x11.EvMotionNotify, 0, 150, 150)
	ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	ctl.Sync()
	if n := clicks(poll(200*time.Millisecond), w); n != 1 {
		t.Errorf("%d clicks after the drags, want 1", n)
	}
	if w.StartDrag(data) {
		t.Error("StartDrag took a drag whose release the app was given")
	}
}
