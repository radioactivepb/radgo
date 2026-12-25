//go:build linux

package window

import (
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// wlInputFake is what the touch test's hook learned: the client's ids
// for the seat's devices and the gesture and tablet objects.
type wlInputFake struct {
	mu                         sync.Mutex
	pointer, touch             uint32
	pinch, swipe, hold, tseat  uint32
	tool                       uint32
	gestureVersion, tabletSeen bool
}

func (f *wlInputFake) get(p *uint32) uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *p
}

// hook extends the fake compositor with a seat (pointer and touch),
// pointer gestures and a tablet seat with one pen.
func (f *wlInputFake) hook(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
	u := func(i int) uint32 { return wle.Uint32(a[4*i:]) }
	set := func(p *uint32, v uint32) { f.mu.Lock(); *p = v; f.mu.Unlock() }
	switch iface {
	case "wl_registry":
		ifc, rest := str(a[4:])
		nid := wle.Uint32(rest[4:])
		s.bind(nid, ifc)
		if ifc == "wl_seat" {
			s.send(nid, 0, uint32(wayland.SeatPointer|wayland.SeatTouch))
		}
		return true
	case "wl_seat":
		switch op {
		case 0:
			s.bind(u(0), "wl_pointer")
			set(&f.pointer, u(0))
		case 2:
			s.bind(u(0), "wl_touch")
			set(&f.touch, u(0))
		}
		return true
	case "zwp_pointer_gestures_v1":
		names := map[uint16]string{0: "swipe", 1: "pinch", 3: "hold"}
		if n, ok := names[op]; ok {
			s.bind(u(0), "zwp_pointer_gesture_"+n+"_v1")
			set(map[string]*uint32{"swipe": &f.swipe, "pinch": &f.pinch, "hold": &f.hold}[n], u(0))
		}
		return true
	case "zwp_tablet_manager_v2":
		if op == 0 {
			s.bind(u(0), "zwp_tablet_seat_v2")
			set(&f.tseat, u(0))
			tool := s.newID("zwp_tablet_tool_v2")
			s.send(u(0), 1, tool)          // tool_added
			s.send(tool, 0, uint32(0x140)) // type: pen
			s.send(tool, 3, uint32(2))     // capability: pressure
			s.send(tool, 4)                // done
			set(&f.tool, tool)
		}
		return true
	}
	return false
}

func fx(v float64) int32 { return int32(wayland.FixedFrom(v)) }

func TestWaylandFakeTouchPenGestures(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	f := &wlInputFake{}
	s := newWlFake(t, wlFakeOptions{
		Globals: []wlFakeGlobal{{"wl_seat", 9}, {"zwp_pointer_gestures_v1", 3}, {"zwp_tablet_manager_v2", 1}},
		Hook:    f.hook,
	})
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	if err := a.TouchInput(); err != nil {
		t.Errorf("TouchInput on Wayland: %v", err)
	}
	w, err := a.NewWindow(Options{Title: "touch", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	ww := w.be.(*wlWindow) // client-side decorations: the fake has no decoration manager
	surf := ww.surface.ID()
	wlPump(t, a, "devices", func() bool {
		return f.get(&f.touch) != 0 && f.get(&f.pinch) != 0 && f.get(&f.hold) != 0 && f.get(&f.tool) != 0
	})
	// Surface coordinates of content point (x, y).
	m, tb := float64(ww.marginW()), float64(ww.titleH())
	sx := func(x float64) int32 { return fx(x + m) }
	sy := func(y float64) int32 { return fx(y + m + tb) }

	pumpUntil := func(what string, last func(Event) bool) []Event {
		t.Helper()
		var all []Event
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				all = append(all, e)
				if last(e) {
					return all
				}
			}
		}
		t.Fatalf("%s: timed out; events %s", what, evString(all))
		return nil
	}

	// Touch: two fingers; the first is also the pointer.
	touch := f.get(&f.touch)
	s.send(touch, 0, uint32(10), uint32(1), surf, int32(1), sx(10), sy(20)) // down
	s.send(touch, 3)
	s.send(touch, 0, uint32(11), uint32(2), surf, int32(2), sx(50), sy(60))
	s.send(touch, 2, uint32(3), int32(1), sx(15), sy(25)) // motion
	s.send(touch, 3)
	s.send(touch, 1, uint32(12), uint32(4), int32(1)) // up
	s.send(touch, 3)
	s.send(touch, 4) // cancel: finger 2 ends too
	evs := pumpUntil("touch", func(e Event) bool { te, ok := e.(TouchEvent); return ok && te.Kind == TouchCancel })
	got := evString(evs)
	want := "touch0 1 10,20; ptr0 10,20; btn1 true 10,20; touch0 2 50,60; touch1 1 15,25; ptr0 15,25; " +
		"touch2 1 15,25; btn1 false 15,25; ptr2 15,25; touch3 2 50,60; "
	if !strings.HasSuffix(got, want) {
		t.Errorf("touch events:\n got %s\nwant %s", got, want)
	}
	// A touch down is a press: the menu or list it opens grabs with its
	// serial, without which the compositor closes it at once.
	if b := a.be.(*wlBackend); b.grabSerial != 11 {
		t.Errorf("grab serial after two touches: %d, want the last down's 11", b.grabSerial)
	}

	// A touch on the title bar moves the window, as the left button does.
	s.send(touch, 0, uint32(20), uint32(5), surf, int32(3), fx(m+40), fx(m+tb/2))
	s.send(touch, 3)
	wlPump(t, a, "move", func() bool {
		for _, r := range s.requests("xdg_toplevel") {
			if r.op == 5 && wle.Uint32(r.args[4:]) == 20 { // move(seat, serial 20)
				return true
			}
		}
		return false
	})
	s.send(touch, 1, uint32(21), uint32(6), int32(3))
	s.send(touch, 3)

	// A touchpad pinch over the window.
	ptr := f.get(&f.pointer)
	s.send(ptr, 0, uint32(30), surf, sx(100), sy(80)) // enter
	s.send(ptr, 5)                                    // frame
	pinch := f.get(&f.pinch)
	s.send(pinch, 0, uint32(31), uint32(7), surf, uint32(2))
	s.send(pinch, 1, uint32(8), fx(1), fx(-2), fx(1.5), fx(10))
	s.send(pinch, 1, uint32(9), fx(0), fx(0), fx(2), fx(5))
	s.send(pinch, 2, uint32(32), uint32(10), int32(0))
	hold := f.get(&f.hold)
	s.send(hold, 0, uint32(33), uint32(11), surf, uint32(3))
	s.send(hold, 1, uint32(34), uint32(12), int32(1))
	evs = pumpUntil("gestures", func(e Event) bool { g, ok := e.(GestureEvent); return ok && g.Kind == GestureHoldEnd })
	var gs []GestureEvent
	for _, e := range evs {
		if g, ok := e.(GestureEvent); ok {
			gs = append(gs, g)
		}
	}
	if len(gs) != 6 {
		t.Fatalf("gestures %+v", gs)
	}
	if g := gs[0]; g.Kind != GesturePinchBegin || g.X != 100 || g.Y != 80 || g.Scale != 1 || g.Fingers != 2 {
		t.Errorf("pinch begin %+v", g)
	}
	if g := gs[1]; g.Kind != GesturePinchUpdate || g.Scale != 1.5 || g.Rotation != 10 || g.DX != 1 || g.DY != -2 {
		t.Errorf("pinch update %+v", g)
	}
	if g := gs[2]; g.Kind != GesturePinchUpdate || g.Scale != 2 || g.Rotation != 15 {
		t.Errorf("pinch update 2 %+v", g)
	}
	if g := gs[3]; g.Kind != GesturePinchEnd || g.Cancelled || g.Scale != 2 {
		t.Errorf("pinch end %+v", g)
	}
	if g := gs[5]; g.Kind != GestureHoldEnd || !g.Cancelled || g.Fingers != 3 {
		t.Errorf("hold end %+v", g)
	}

	// A pen: hover in, touch with pressure and tilt, lift, leave.
	tool := f.get(&f.tool)
	s.send(tool, 6, uint32(40), uint32(0), surf) // proximity_in
	s.send(tool, 10, sx(5), sy(6))               // motion
	s.send(tool, 18, uint32(13))                 // frame
	s.send(tool, 8, uint32(41))                  // down
	s.send(tool, 11, uint32(32768))              // pressure
	s.send(tool, 13, fx(30), fx(-15))            // tilt
	s.send(tool, 17, uint32(42), uint32(wayland.BtnStylus), uint32(1))
	s.send(tool, 18, uint32(14))
	s.send(tool, 9) // up
	s.send(tool, 18, uint32(15))
	s.send(tool, 7) // proximity_out
	s.send(tool, 18, uint32(16))
	evs = pumpUntil("pen", func(e Event) bool { p, ok := e.(PenEvent); return ok && p.Kind == PenLeave })
	var pens []PenEvent
	var emu []string
	for _, e := range evs {
		switch e := e.(type) {
		case PenEvent:
			pens = append(pens, e)
		case ButtonEvent:
			emu = append(emu, evString([]Event{e}))
		}
	}
	if len(pens) != 4 {
		t.Fatalf("pen events %+v", pens)
	}
	if p := pens[0]; p.Kind != PenEnter || p.X != 5 || p.Y != 6 || p.Pressure != 0 {
		t.Errorf("pen enter %+v", p)
	}
	if p := pens[1]; p.Kind != PenDown || p.Pressure < 0.49 || p.Pressure > 0.51 || p.TiltX != 30 || p.TiltY != -15 || !p.BarrelButton {
		t.Errorf("pen down %+v", p)
	}
	if p := pens[2]; p.Kind != PenUp || p.Pressure != 0 {
		t.Errorf("pen up %+v", p)
	}
	if pens[3].Kind != PenLeave {
		t.Errorf("pen leave %+v", pens[3])
	}
	// The barrel button held as the tip went down: a right click.
	if strings.Join(emu, "") != "btn2 true 5,6; btn2 false 5,6; " {
		t.Errorf("emulated buttons %q", emu)
	}

	// The pen's cursor follows the window's cursor while it hovers, set
	// with the proximity_in serial (review 2, S1).
	s.send(tool, 6, uint32(50), uint32(0), surf) // proximity_in
	s.send(tool, 10, sx(7), sy(8))
	s.send(tool, 18, uint32(17))
	pumpUntil("pen in", func(e Event) bool { p, ok := e.(PenEvent); return ok && p.Kind == PenEnter })
	w.SetCursor(CursorHidden)
	wlPump(t, a, "pen cursor", func() bool {
		for _, r := range s.requests("zwp_tablet_tool_v2") {
			if r.op == 0 && wle.Uint32(r.args) == 50 && wle.Uint32(r.args[4:]) == 0 { // set_cursor(50, null)
				return true
			}
		}
		return false
	})
	s.send(tool, 7)
	s.send(tool, 18, uint32(18))
	pumpUntil("pen out", func(e Event) bool { p, ok := e.(PenEvent); return ok && p.Kind == PenLeave })
}
