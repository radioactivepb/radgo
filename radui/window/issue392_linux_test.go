//go:build linux

package window

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/internal/wltest"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// drop392 drags over the windows of an app whose compositor is a fake.
type drop392 struct {
	t    *testing.T
	c    *wlClipFake
	a    *App
	w    *Window
	b    *wlBackend
	move bool // accept with AcceptDropMove
}

const mime392 = "text/plain"

func newDrop392(t *testing.T) *drop392 {
	t.Helper()
	t.Setenv("RADUI_BACKEND", "wayland")
	c := newWlClipFake(t)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	t.Cleanup(a.Close)
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := a.be.(*wlBackend)
	if b.clip.dev == nil {
		t.Fatal("no data device")
	}
	return &drop392{t: t, c: c, a: a, w: w, b: b}
}

// serve sets what the source of the next drops sends, and holds it back
// until the returned func is called.
func (d *drop392) serve(data string) (release func()) {
	hold := make(chan struct{})
	d.c.mu.Lock()
	d.c.offered, d.c.hold = map[string][]byte{mime392: []byte(data)}, hold
	d.c.mu.Unlock()
	open := true
	release = func() {
		if open {
			close(hold)
		}
		open = false
	}
	d.t.Cleanup(release)
	return release
}

func (d *drop392) dev() uint32 {
	d.c.mu.Lock()
	defer d.c.mu.Unlock()
	return d.c.dev
}

// enter brings a drag over w at (x, y) and returns its offer.
func (d *drop392) enter(w *Window, x, y uint32) uint32 {
	id := d.c.newID("wl_data_offer")
	d.c.send(d.dev(), 0, id) // data_offer
	d.c.send(id, 0, mime392) // offer
	ww := w.be.(*wlWindow)   // positions are the surface's
	x, y = x+uint32(ww.marginW()), y+uint32(ww.marginW()+ww.titleH())
	d.c.send(d.dev(), 1, uint32(1), ww.surface.ID(), x<<8, y<<8, id)
	return id
}

func (d *drop392) leave() { d.c.send(d.dev(), 2) }

func (d *drop392) drop(offer uint32, action uint32) {
	d.c.send(offer, 2, action)
	d.c.send(d.dev(), 4)
}

// poll handles events until n DropEvents came, and for a moment more,
// and returns them in short.
func (d *drop392) poll(n int) []string {
	d.t.Helper()
	var got []string
	more := 5
	for end := time.Now().Add(5 * time.Second); more > 0 && time.Now().Before(end); {
		for e := range d.a.PollTimeout(10 * time.Millisecond) {
			de, ok := e.(DropEvent)
			if !ok {
				continue
			}
			name := [...]string{"enter", "move", "leave", "drop"}[de.Kind]
			if de.Released {
				name = "released"
			}
			if de.Kind == DropEnter || de.Kind == DropMove {
				if d.move {
					de.Window.AcceptDropMove(mime392)
				} else {
					de.Window.AcceptDrop(mime392)
				}
			}
			if de.Kind == DropDrop {
				name += fmt.Sprintf(" %s %d", de.Data, de.Action)
			}
			got = append(got, fmt.Sprintf("%s %v,%v", name, de.X, de.Y))
		}
		if len(got) >= n {
			more--
		}
	}
	return got
}

func (d *drop392) want(what string, want ...string) {
	d.t.Helper()
	if got := d.poll(len(want)); !slices.Equal(got, want) {
		d.t.Fatalf("%s: events %q, want %q", what, got, want)
	}
}

// ops returns the requests on an offer from the drop on: 1 receive, 2
// destroy, 3 finish.
func (d *drop392) ops(offer uint32) (ops []uint16) {
	d.b.conn.Roundtrip()
	for _, r := range d.c.requests("wl_data_offer") {
		if r.id == offer && r.op != 0 && r.op != 4 {
			ops = append(ops, r.op)
		}
	}
	return ops
}

func (d *drop392) wantOps(what string, offer uint32, want ...uint16) {
	d.t.Helper()
	if got := d.ops(offer); !slices.Equal(got, want) {
		d.t.Fatalf("%s: requests %v, want %v", what, got, want)
	}
}

// #392: the window goes on while the source of a drop takes its time,
// for longer than the two seconds it was once waited for, and the drop
// comes as it was let go. It is finished only then.
func TestWaylandDropWaitsInBackground392(t *testing.T) {
	d := newDrop392(t)
	for _, tc := range []struct {
		move   bool
		action uint32
		want   string
	}{{false, wayland.DndCopy, "drop hello 1 10,50"}, {true, wayland.DndMove, "drop hello 2 10,50"}} {
		d.move = tc.move
		release := d.serve("hello")
		o := d.enter(d.w, 10, 50)
		d.want("enter", "enter 10,50")
		d.drop(o, tc.action)
		start := time.Now()
		d.want("dropped", "released 10,50")
		if el := time.Since(start); el > time.Second {
			t.Fatalf("the app was held up for %v", el)
		}
		d.leave() // as some compositors send behind a drop
		if !tc.move {
			for end := start.Add(2200 * time.Millisecond); time.Now().Before(end); {
				d.want("waiting")
			}
		}
		d.wantOps("waiting", o, 1)
		release()
		d.want("the data came", tc.want)
		d.wantOps("after the drop", o, 1, 3, 2)
	}
}

// A drag that comes over the window during the wait is kept from the app
// until the drop is over, or for lateDropHold.
func TestWaylandDropSecondDrag392(t *testing.T) {
	d := newDrop392(t)
	begin := func() (offer uint32, release func()) {
		t.Helper()
		release = d.serve("hello")
		offer = d.enter(d.w, 10, 50)
		d.want("enter", "enter 10,50")
		d.drop(offer, wayland.DndCopy)
		d.want("dropped", "released 10,50")
		return offer, release
	}

	o, release := begin()
	gone := d.enter(d.w, 20, 60) // comes and goes
	d.want("another drag")
	d.leave()
	d.want("it left")
	d.wantOps("the drag that left", gone, 2)
	lost := d.enter(d.w, 20, 60) // is let go
	d.c.send(d.dev(), 4)
	d.want("it was let go")
	d.wantOps("the drag let go", lost, 2)
	next := d.enter(d.w, 30, 70) // stays
	d.c.send(d.dev(), 3, uint32(0), uint32(d.w.be.(*wlWindow).marginW()+31)<<8, uint32(d.w.be.(*wlWindow).marginW()+d.w.be.(*wlWindow).titleH()+71)<<8)
	d.want("it moved")
	d.wantOps("the drop waits", o, 1)
	release()
	d.want("the data came", "drop hello 1 10,50", "enter 31,71")
	d.wantOps("after the drop", o, 1, 3, 2)
	d.serve("second")()
	d.drop(next, wayland.DndCopy)
	d.want("the second drop", "released 31,71", "drop second 1 31,71")

	// A drag over another window has nothing to do with it.
	w2, err := d.a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	o, release = begin()
	o2 := d.enter(w2, 5, 6)
	d.want("another window", "enter 5,6")
	d.drop(o2, wayland.DndCopy)
	d.want("another window's drop", "released 5,6")
	w2.Close()
	d.wantOps("another window closed", o2, 1, 2)
	release()
	d.want("the data came", "drop hello 1 10,50")

	// One that has waited too long is given up.
	o, release = begin()
	d.b.clip.dnd.drops[0].since = time.Now().Add(-lateDropHold)
	d.enter(d.w, 20, 60)
	d.want("too long", "leave 10,50", "enter 20,60")
	d.wantOps("too long", o, 1, 2)
	release()
	d.want("its data came")
}

// A drop whose data does not come is not finished, and neither is one
// whose action the compositor took back.
func TestWaylandDropFails392(t *testing.T) {
	defer func(old time.Duration) { dropStall = old }(dropStall)
	d := newDrop392(t)
	dropStall = 50 * time.Millisecond
	d.serve("hello")
	o := d.enter(d.w, 10, 50)
	d.want("enter", "enter 10,50")
	d.drop(o, wayland.DndCopy)
	d.want("stalled", "released 10,50", "leave 10,50")
	d.wantOps("stalled", o, 1, 2)

	dropStall = 10 * time.Second
	release := d.serve("hello")
	o = d.enter(d.w, 10, 50)
	d.want("enter", "enter 10,50")
	d.drop(o, wayland.DndCopy)
	d.want("dropped", "released 10,50")
	d.c.send(o, 2, uint32(wayland.DndNone))
	d.want("action taken back") // before the data, which comes another way
	release()
	d.want("no action", "leave 10,50")
	d.wantOps("no action", o, 1, 2)
}

// Closing the window, or the App, ends the wait: no event, no finish and
// no goroutine or file left behind.
func TestWaylandDropClosed392(t *testing.T) {
	for _, app := range []bool{false, true} {
		d := newDrop392(t)
		if _, err := d.a.NewWindow(Options{}); err != nil { // so that the App has one left
			t.Fatal(err)
		}
		release := d.serve("hello")
		o := d.enter(d.w, 10, 50)
		d.want("enter", "enter 10,50")
		d.drop(o, wayland.DndCopy)
		d.want("dropped", "released 10,50")
		l := d.b.clip.dnd.drops[0]
		if app {
			d.a.Close()
		} else {
			d.w.Close()
			d.wantOps("closed", o, 1, 2)
		}
		for end := time.Now().Add(5 * time.Second); !l.done.Load(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("the read goes on after the close")
			}
		}
		if len(d.b.clip.dnd.drops) != 0 {
			t.Error("the drop is kept")
		}
		release()
		if !app {
			d.want("the data came")
		}
	}
}

// TestWaylandDropE2E drags within one app through a real compositor, once
// with a wait: sway's headless backend, as TestWaylandPointerLockE2E.
func TestWaylandDropE2E(t *testing.T) {
	needWaylandE2E(t, "a sway headless session")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "drop", Maximized: true}) // under the pointer on any screen
	if err != nil {
		t.Fatal(err)
	}
	ptr, err := wltest.NewPointer(1024, 768)
	if err != nil {
		t.Skip(err)
	}
	defer ptr.Close()
	big := strings.Repeat("0123456789", 100_000) // more than a pipe holds
	for _, move := range []bool{false, true} {
		var got []string
		drag := false
		pump := func(d time.Duration) {
			for end := time.Now().Add(d); time.Now().Before(end); {
				for e := range a.PollTimeout(10 * time.Millisecond) {
					switch e := e.(type) {
					case PointerEvent:
						if drag {
							drag = false
							if !w.StartDrag(map[string][]byte{mime392: []byte(big)}) {
								t.Fatal("StartDrag = false")
							}
						}
					case DropEvent:
						switch {
						case e.Released:
							got = append(got, "released")
						case e.Kind == DropDrop:
							got = append(got, fmt.Sprintf("drop %v %d", string(e.Data) == big, e.Action))
						case e.Kind == DropLeave:
							got = append(got, "leave")
						case move:
							w.AcceptDropMove(mime392)
						default:
							w.AcceptDrop(mime392)
						}
					case DragEndEvent:
						got = append(got, fmt.Sprint("end ", e.Action, e.Kind))
					}
				}
				if !w.FramePending() {
					w.Framebuffer().Clear(gfxWhite)
					w.Present()
				}
			}
		}
		pump(300 * time.Millisecond)
		ptr.MoveTo(400, 300)
		pump(100 * time.Millisecond)
		ptr.Button(wayland.BtnLeft, true)
		pump(100 * time.Millisecond)
		drag = true
		for x := uint32(410); x < 500; x += 10 {
			ptr.MoveTo(x, 300)
			pump(30 * time.Millisecond)
		}
		ptr.Button(wayland.BtnLeft, false)
		pump(500 * time.Millisecond)
		// A copy, which we prefer, also where a move would do.
		want := []string{"released", fmt.Sprintf("drop true %d", DragCopy), fmt.Sprint("end ", DragCopy, DragEndDropped)}
		if !slices.Equal(got, want) {
			t.Errorf("move %v: %q, want %q", move, got, want)
		}
	}
	if len(a.be.(*wlBackend).clip.dnd.drops) != 0 {
		t.Error("a drop is kept")
	}
}
