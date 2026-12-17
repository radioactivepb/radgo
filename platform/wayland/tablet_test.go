//go:build unix

package wayland

import (
	"fmt"
	"slices"
	"testing"
)

func TestPointerGestures(t *testing.T) {
	c, server := pipeConn(t)
	g := &PointerGestures{}
	c.Register(&g.Proxy, g)
	g.ver = 3
	p := &Pointer{}
	c.Register(&p.Proxy, p)
	pinch, err := g.GetPinchGesture(p)
	if err != nil {
		t.Fatal(err)
	}
	if id, op, body := readRequest(t, server); id != g.ID() || op != 1 || order.Uint32(body) != pinch.ID() || order.Uint32(body[4:]) != p.ID() {
		t.Fatalf("get_pinch_gesture = id %d op %d body %v", id, op, body)
	}
	swipe, _ := g.GetSwipeGesture(p)
	readRequest(t, server)
	hold, _ := g.GetHoldGesture(p)
	if id, op, _ := readRequest(t, server); id != g.ID() || op != 3 {
		t.Fatalf("get_hold_gesture = id %d op %d", id, op)
	}
	g.ver = 1
	if h, err := g.GetHoldGesture(p); h != nil || err != nil {
		t.Errorf("v1 GetHoldGesture = %v, %v; want nil, nil", h, err)
	}

	var log []string
	add := func(f string, a ...any) { log = append(log, fmt.Sprintf(f, a...)) }
	pinch.OnBegin = func(s, tm, surf, n uint32) { add("pinch begin %d %d %d %d", s, tm, surf, n) }
	pinch.OnUpdate = func(tm uint32, dx, dy, sc, rot Fixed) {
		add("pinch update %d %v %v %v %v", tm, dx.Float(), dy.Float(), sc.Float(), rot.Float())
	}
	pinch.OnEnd = func(s, tm uint32, c int32) { add("pinch end %d %d %d", s, tm, c) }
	swipe.OnBegin = func(s, tm, surf, n uint32) { add("swipe begin %d", n) }
	swipe.OnUpdate = func(tm uint32, dx, dy Fixed) { add("swipe update %v %v", dx.Float(), dy.Float()) }
	swipe.OnEnd = func(s, tm uint32, c int32) { add("swipe end %d", c) }
	hold.OnBegin = func(s, tm, surf, n uint32) { add("hold begin %d", n) }
	hold.OnEnd = func(s, tm uint32, c int32) { add("hold end %d", c) }

	ev := func(id uint32, op uint16, build func(e *Encoder)) {
		var e Encoder
		build(&e)
		server.Write(msg(id, op, e.buf))
	}
	ev(pinch.ID(), 0, func(e *Encoder) { e.Uint(1); e.Uint(2); e.Uint(3); e.Uint(2) })
	ev(pinch.ID(), 1, func(e *Encoder) {
		e.Uint(4)
		e.Fixed(FixedFrom(1.5))
		e.Fixed(FixedFrom(-2))
		e.Fixed(FixedFrom(1.25))
		e.Fixed(FixedFrom(-10))
	})
	ev(pinch.ID(), 2, func(e *Encoder) { e.Uint(5); e.Uint(6); e.Int(1) })
	ev(swipe.ID(), 0, func(e *Encoder) { e.Uint(1); e.Uint(2); e.Uint(3); e.Uint(3) })
	ev(swipe.ID(), 1, func(e *Encoder) { e.Uint(4); e.Fixed(FixedFrom(7)); e.Fixed(FixedFrom(0.5)) })
	ev(swipe.ID(), 2, func(e *Encoder) { e.Uint(5); e.Uint(6); e.Int(0) })
	ev(hold.ID(), 0, func(e *Encoder) { e.Uint(1); e.Uint(2); e.Uint(3); e.Uint(4) })
	ev(hold.ID(), 1, func(e *Encoder) { e.Uint(5); e.Uint(6); e.Int(1) })
	ev(pinch.ID(), 1, func(e *Encoder) { e.Uint(4) }) // short: no handler, an error
	var derr error
	for len(log) < 9 && derr == nil {
		derr = c.Dispatch()
	}
	want := []string{
		"pinch begin 1 2 3 2", "pinch update 4 1.5 -2 1.25 -10", "pinch end 5 6 1",
		"swipe begin 3", "swipe update 7 0.5", "swipe end 0",
		"hold begin 4", "hold end 1",
	}
	if !slices.Equal(log, want) {
		t.Errorf("events:\n%q\nwant\n%q", log, want)
	}
	if derr == nil {
		t.Error("a short pinch update was not reported")
	}
}

func TestTabletSeat(t *testing.T) {
	c, server := pipeConn(t)
	mgr := &TabletManager{}
	c.Register(&mgr.Proxy, mgr)
	mgr.ver = 1
	seat := &Seat{}
	c.Register(&seat.Proxy, seat)
	ts, err := mgr.GetTabletSeat(seat)
	if err != nil {
		t.Fatal(err)
	}
	if id, op, body := readRequest(t, server); id != mgr.ID() || op != 0 || order.Uint32(body) != ts.ID() || order.Uint32(body[4:]) != seat.ID() {
		t.Fatalf("get_tablet_seat = id %d op %d body %v", id, op, body)
	}
	var log []string
	add := func(f string, a ...any) { log = append(log, fmt.Sprintf(f, a...)) }
	var tool *TabletTool
	var tab *Tablet
	ts.OnTabletAdded = func(t *Tablet) {
		tab = t
		t.OnDone = func() { add("tablet %q %x:%x", t.Name, t.VID, t.PID) }
	}
	ts.OnToolAdded = func(t *TabletTool) {
		tool = t
		t.OnCapability = func(c uint32) { add("cap %d", c) }
		t.OnDone = func() { add("tool %#x", t.Type) }
		t.OnProximityIn = func(s, tb, surf uint32) { add("in %d %v %d", s, tb == tab.ID(), surf) }
		t.OnDown = func(s uint32) { add("down %d", s) }
		t.OnMotion = func(x, y Fixed) { add("motion %v %v", x.Float(), y.Float()) }
		t.OnPressure = func(p uint32) { add("pressure %d", p) }
		t.OnTilt = func(x, y Fixed) { add("tilt %v %v", x.Float(), y.Float()) }
		t.OnButton = func(s, b, st uint32) { add("button %#x %d", b, st) }
		t.OnFrame = func(tm uint32) { add("frame %d", tm) }
		t.OnUp = func() { add("up") }
		t.OnProximityOut = func() { add("out") }
		t.OnRemoved = func() { add("removed") }
	}
	ev := func(id uint32, op uint16, build func(e *Encoder)) {
		var e Encoder
		if build != nil {
			build(&e)
		}
		server.Write(msg(id, op, e.buf))
	}
	const tabID, toolID, padID uint32 = 0xff000001, 0xff000002, 0xff000003
	ev(ts.ID(), 0, func(e *Encoder) { e.Uint(tabID) })
	ev(tabID, 0, func(e *Encoder) { e.String("Pen Tablet") })
	ev(tabID, 1, func(e *Encoder) { e.Uint(0x56a); e.Uint(0x33) })
	ev(tabID, 3, nil)
	ev(ts.ID(), 1, func(e *Encoder) { e.Uint(toolID) })
	ev(toolID, 0, func(e *Encoder) { e.Uint(ToolPen) })
	ev(toolID, 3, func(e *Encoder) { e.Uint(ToolCapPressure) })
	ev(toolID, 4, nil)
	ev(ts.ID(), 2, func(e *Encoder) { e.Uint(padID) })
	ev(padID, 0, func(e *Encoder) { e.Uint(0xff000004) }) // a group: dropped after destroy
	ev(toolID, 6, func(e *Encoder) { e.Uint(9); e.Uint(tabID); e.Uint(42) })
	ev(toolID, 10, func(e *Encoder) { e.Fixed(FixedFrom(3.5)); e.Fixed(FixedFrom(4)) })
	ev(toolID, 8, func(e *Encoder) { e.Uint(10) })
	ev(toolID, 11, func(e *Encoder) { e.Uint(32768) })
	ev(toolID, 13, func(e *Encoder) { e.Fixed(FixedFrom(-30)); e.Fixed(FixedFrom(15)) })
	ev(toolID, 17, func(e *Encoder) { e.Uint(11); e.Uint(BtnStylus); e.Uint(1) })
	ev(toolID, 18, func(e *Encoder) { e.Uint(777) })
	ev(toolID, 9, nil)
	ev(toolID, 7, nil)
	ev(toolID, 5, nil)
	for len(log) < 13 {
		if err := c.Dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		`tablet "Pen Tablet" 56a:33`, "cap 2", "tool 0x140",
		"in 9 true 42", "motion 3.5 4", "down 10", "pressure 32768", "tilt -30 15",
		"button 0x14b 1", "frame 777", "up", "out", "removed",
	}
	if !slices.Equal(log[:len(want)], want) {
		t.Errorf("events:\n%q\nwant\n%q", log, want)
	}
	if tool == nil || tool.Type != ToolPen {
		t.Fatal("tool not announced")
	}
	// The pad was destroyed: get_tablet_seat, then pad destroy (op 1).
	if id, op, _ := readRequest(t, server); id != padID || op != 1 {
		t.Errorf("pad: request id %#x op %d, want destroy of %#x", id, op, padID)
	}
	if c.Lookup(padID) != nil {
		t.Error("destroyed pad still registered")
	}
	// A tablet seat may not announce an id already in use.
	ev(ts.ID(), 1, func(e *Encoder) { e.Uint(toolID) })
	if err := c.Dispatch(); err == nil {
		t.Error("a reused new_id was accepted")
	}
}
