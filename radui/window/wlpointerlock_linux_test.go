//go:build linux

package window

import (
	"image"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// pointerLockWlFake is the fake compositor's side of pointer lock: the
// client's ids for its pointer, relative pointer and latest lock.
type pointerLockWlFake struct {
	mu                 sync.Mutex
	pointer, rel, lock uint32
	lockArgs           []byte
}

func (f *pointerLockWlFake) get(p *uint32) uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *p
}

func (f *pointerLockWlFake) hook(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
	u := func(i int) uint32 { return wle.Uint32(a[4*i:]) }
	set := func(p *uint32, v uint32) { f.mu.Lock(); *p = v; f.mu.Unlock() }
	switch iface {
	case "wl_registry":
		ifc, rest := str(a[4:])
		nid := wle.Uint32(rest[4:])
		s.bind(nid, ifc)
		if ifc == "wl_seat" {
			s.send(nid, 0, uint32(wayland.SeatPointer))
		}
		return true
	case "wl_seat":
		if op == 0 {
			s.bind(u(0), "wl_pointer")
			set(&f.pointer, u(0))
		}
		return true
	case "zwp_relative_pointer_manager_v1":
		if op == 1 {
			s.bind(u(0), "zwp_relative_pointer_v1")
			set(&f.rel, u(0))
		}
		return true
	case "zwp_pointer_constraints_v1":
		if op == 1 {
			s.bind(u(0), "zwp_locked_pointer_v1")
			f.mu.Lock()
			f.lock, f.lockArgs = u(0), a
			f.mu.Unlock()
		}
		return true
	}
	return false
}

func pointerLockWlSetup(t *testing.T, globals bool) (*wlFake, *pointerLockWlFake, *App, *Window) {
	t.Setenv("RADUI_BACKEND", "wayland")
	f := &pointerLockWlFake{}
	gs := []wlFakeGlobal{{"wl_seat", 9}}
	if globals {
		gs = append(gs, wlFakeGlobal{"zwp_relative_pointer_manager_v1", 1}, wlFakeGlobal{"zwp_pointer_constraints_v1", 1})
	}
	s := newWlFake(t, wlFakeOptions{Globals: gs, Hook: f.hook})
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	t.Cleanup(a.Close)
	w, err := a.NewWindow(Options{Title: "lock", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	wlPump(t, a, "pointer", func() bool { return f.get(&f.pointer) != 0 })
	return s, f, a, w
}

// pointerLockWlEnter sends the pointer into content point (x, y).
func pointerLockWlEnter(s *wlFake, f *pointerLockWlFake, w *Window, serial uint32, x, y float64) {
	ww := w.be.(*wlWindow)
	m, tb := float64(ww.marginW()), float64(ww.titleH())
	s.send(f.get(&f.pointer), 0, serial, ww.surface.ID(), fx(x+m), fx(y+m+tb))
	s.send(f.get(&f.pointer), 5) // frame
}

// pointerLockWlCursors returns the surfaces of the client's
// wl_pointer.set_cursor requests (0 hides the cursor) and their hot spots.
func pointerLockWlCursors(s *wlFake) (surfs []uint32, hots []image.Point) {
	for _, r := range s.requests("wl_pointer") {
		if r.op == 0 {
			surfs = append(surfs, wle.Uint32(r.args[4:]))
			hots = append(hots, image.Pt(int(int32(wle.Uint32(r.args[8:]))), int(int32(wle.Uint32(r.args[12:])))))
		}
	}
	return surfs, hots
}

func TestWaylandFakePointerLock(t *testing.T) {
	s, f, a, w := pointerLockWlSetup(t, true)
	ww := w.be.(*wlWindow)
	wlPump(t, a, "relative pointer", func() bool { return f.get(&f.rel) != 0 })
	pointerLockWlEnter(s, f, w, 7, 40, 30)
	wlPump(t, a, "enter", func() bool { return ww.b.ptrFocus == ww })

	if w.PointerLocked() {
		t.Fatal("locked before LockPointer")
	}
	if !w.LockPointer() || !w.LockPointer() {
		t.Fatal("LockPointer = false")
	}
	wlPump(t, a, "lock_pointer", func() bool { return f.get(&f.lock) != 0 })
	f.mu.Lock()
	args := f.lockArgs
	f.mu.Unlock()
	if got := wle.Uint32(args[4:]); got != ww.surface.ID() {
		t.Errorf("lock_pointer surface %d, want %d", got, ww.surface.ID())
	}
	if got := wle.Uint32(args[8:]); got != f.get(&f.pointer) {
		t.Errorf("lock_pointer pointer %d, want %d", got, f.get(&f.pointer))
	}
	if region, life := wle.Uint32(args[12:]), wle.Uint32(args[16:]); region != 0 || life != wayland.LifetimeOneshot {
		t.Errorf("lock_pointer region %d lifetime %d, want 0 and oneshot", region, life)
	}
	if n := showHideCount(s, "zwp_pointer_constraints_v1", 1); n != 1 {
		t.Errorf("%d lock_pointer requests for two LockPointer calls, want 1", n)
	}
	if w.PointerLocked() {
		t.Error("locked before the compositor's locked event")
	}

	// Relative motion before the lock holds is not reported.
	s.send(f.get(&f.rel), 0, uint32(0), uint32(1), fx(3), fx(4), fx(3), fx(4))
	lock := f.get(&f.lock)
	s.send(lock, 0) // locked
	evs := wlPump(t, a, "locked", w.PointerLocked)
	if !pointerLockHasEvent(evs, PointerLockEvent{w, true}) {
		t.Errorf("no PointerLockEvent{Locked: true}: %#v", evs)
	}
	for _, e := range evs {
		if _, ok := e.(RelativeMotionEvent); ok {
			t.Errorf("relative motion before the lock: %+v", e)
		}
	}
	wlPump(t, a, "cursor hidden while locked", func() bool {
		surfs, _ := pointerLockWlCursors(s)
		return len(surfs) > 0 && surfs[len(surfs)-1] == 0
	})

	s.send(f.get(&f.rel), 0, uint32(0), uint32(2), fx(2.5), fx(-1), fx(9), fx(9))
	s.send(f.get(&f.pointer), 3, uint32(8), uint32(0), uint32(0x110), uint32(1)) // left press
	var got []Event
	for i := 0; i < 100 && len(got) < 2; i++ {
		got = append(got, pointerLockWlPumpFor(a, 20)...)
	}
	if len(got) < 2 {
		t.Fatalf("events %#v, want relative motion and a press", got)
	}
	if want := (RelativeMotionEvent{w, 2.5, -1, 0}); got[0] != want {
		t.Errorf("first event %#v, want %#v", got[0], want)
	}
	if b, ok := got[1].(ButtonEvent); !ok || b.X != 40 || b.Y != 30 {
		t.Errorf("press while locked: %#v, want at 40,30", got[1])
	}

	// The compositor ends the lock: the object is destroyed, the cursor
	// comes back, and the app hears of it.
	s.send(lock, 1) // unlocked
	evs = wlPump(t, a, "unlocked", func() bool { return !w.PointerLocked() })
	if !pointerLockHasEvent(evs, PointerLockEvent{w, false}) {
		t.Errorf("no PointerLockEvent{Locked: false}: %#v", evs)
	}
	wlPump(t, a, "destroy", func() bool { return showHideCount(s, "zwp_locked_pointer_v1", 0) == 1 })
	wlPump(t, a, "cursor back after the lock", func() bool {
		surfs, _ := pointerLockWlCursors(s)
		return surfs[len(surfs)-1] != 0
	})
	s.send(f.get(&f.rel), 0, uint32(0), uint32(3), fx(1), fx(1), fx(1), fx(1))
	for _, e := range pointerLockWlPumpFor(a, 50) {
		if _, ok := e.(RelativeMotionEvent); ok {
			t.Errorf("relative motion after the lock: %+v", e)
		}
	}

	// UnlockPointer of a lock that holds; and of a pending one, which
	// ends with no event.
	if !w.LockPointer() {
		t.Fatal("LockPointer again = false")
	}
	wlPump(t, a, "second lock", func() bool { return f.get(&f.lock) != lock })
	lock = f.get(&f.lock)
	s.send(lock, 0)
	wlPump(t, a, "locked again", w.PointerLocked)
	w.UnlockPointer()
	evs = pointerLockWlPumpFor(a, 50)
	if w.PointerLocked() || !pointerLockHasEvent(evs, PointerLockEvent{w, false}) {
		t.Errorf("UnlockPointer: locked %v, events %#v", w.PointerLocked(), evs)
	}
	w.LockPointer()
	w.UnlockPointer()
	for _, e := range pointerLockWlPumpFor(a, 50) {
		if _, ok := e.(PointerLockEvent); ok {
			t.Errorf("event for a lock that never held: %#v", e)
		}
	}
	wlPump(t, a, "three locks destroyed", func() bool { return showHideCount(s, "zwp_locked_pointer_v1", 0) == 3 })

	// Hide ends a lock; a hidden window cannot lock.
	w.LockPointer()
	pointerLockWlPumpFor(a, 20)
	s.send(f.get(&f.lock), 0)
	wlPump(t, a, "locked before hide", w.PointerLocked)
	w.Hide()
	if w.PointerLocked() || w.LockPointer() {
		t.Error("lock survives Hide, or a hidden window locks")
	}
}

func TestWaylandFakePointerLockUnsupported(t *testing.T) {
	_, _, _, w := pointerLockWlSetup(t, false)
	if w.LockPointer() {
		t.Error("LockPointer = true without pointer-constraints")
	}
}

func TestWaylandFakeCustomCursor(t *testing.T) {
	s, f, a, w := pointerLockWlSetup(t, false)
	ww := w.be.(*wlWindow)
	pointerLockWlEnter(s, f, w, 7, 40, 30)
	wlPump(t, a, "enter", func() bool { return ww.b.ptrFocus == ww })
	img := image.NewNRGBA(image.Rect(10, 10, 26, 22))
	c, err := a.NewCursor(img, image.Pt(3, 5))
	if err != nil {
		t.Fatal(err)
	}
	w.SetCursor(c)
	wlPump(t, a, "custom cursor", func() bool { return showHideCount(s, "wl_pointer", 0) >= 2 })
	surfs, hots := pointerLockWlCursors(s)
	if len(surfs) == 0 || surfs[len(surfs)-1] == 0 || hots[len(hots)-1] != image.Pt(3, 5) {
		t.Fatalf("set_cursor %v hot spots %v, want a surface at 3,5", surfs, hots)
	}
	cs := surfs[len(surfs)-1]
	// At scale 2 the image is made at twice the size, with buffer scale 2,
	// and the hot spot stays in surface units.
	ww.w.scale = 2
	w.SetCursor(c)
	wlPump(t, a, "custom cursor at scale 2", func() bool { return showHideCount(s, "wl_pointer", 0) >= 3 })
	surfs, hots = pointerLockWlCursors(s)
	if surfs[len(surfs)-1] != cs || hots[len(hots)-1] != image.Pt(3, 5) {
		t.Errorf("at scale 2: set_cursor %v hot %v", surfs, hots)
	}
	scale := int32(0)
	for _, r := range s.requests("wl_surface") {
		if r.id == cs && r.op == 8 { // set_buffer_scale
			scale = int32(wle.Uint32(r.args))
		}
	}
	if scale != 2 {
		t.Errorf("cursor buffer scale %d, want 2", scale)
	}
	a.ReleaseCursor(c)
	if w.cursor != CursorDefault || len(ww.b.plock.custom) != 0 {
		t.Errorf("after ReleaseCursor: cursor %d, %d images kept", w.cursor, len(ww.b.plock.custom))
	}
	if err := a.Err(); err != nil {
		t.Fatal(err)
	}
}

// pointerLockWlPumpFor polls a for about ms milliseconds and returns the events.
func pointerLockWlPumpFor(a *App, ms int) []Event {
	var evs []Event
	for range ms / 10 {
		for e := range a.PollTimeout(10 * 1e6) {
			evs = append(evs, e)
		}
	}
	return evs
}
