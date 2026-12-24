//go:build linux

package window

import (
	"encoding/binary"
	"os"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
)

// xiTestEvent builds an XI2 device event for window win, with valuator
// values in 2^-32 units, as the server would send it.
func xiTestEvent(opcode uint8, typ, dev uint16, detail, win uint32, x, y int, flags uint32, vals map[uint16]int64) []byte {
	le := binary.LittleEndian
	ev := make([]byte, 80)
	ev[0], ev[1] = x11.GenericEvent, opcode
	le.PutUint16(ev[8:], typ)
	le.PutUint16(ev[10:], dev)
	le.PutUint32(ev[16:], detail)
	le.PutUint32(ev[24:], win)
	le.PutUint32(ev[32:], uint32(x)<<16)
	le.PutUint32(ev[36:], uint32(y)<<16)
	le.PutUint32(ev[40:], uint32(x)<<16)
	le.PutUint32(ev[44:], uint32(y)<<16)
	le.PutUint16(ev[48:], 1)
	le.PutUint16(ev[50:], 1) // valuators 0 to 31
	le.PutUint16(ev[52:], dev)
	le.PutUint32(ev[56:], flags)
	ev = le.AppendUint32(ev, 0) // no buttons held
	var mask uint32
	for n := range vals {
		mask |= 1 << n
	}
	ev = le.AppendUint32(ev, mask)
	for n := uint16(0); n < 32; n++ {
		if v, ok := vals[n]; ok {
			ev = le.AppendUint32(ev, uint32(uint64(v)>>32))
			ev = le.AppendUint32(ev, uint32(v))
		}
	}
	le.PutUint32(ev[4:], uint32((len(ev)-32)/4))
	return ev
}

// TestX11ScrollE2E checks the wheel and smooth scrolling against a real X
// server (Xvfb, RADUI_E2E=1 and DISPLAY set), once with XInput 2 and once
// with core buttons 4 to 7 (RADUI_X11_NOXI2).
func TestX11ScrollE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	for _, mode := range []string{"xi2", "core"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("RADUI_X11_NOXI2", "")
			if mode == "core" {
				t.Setenv("RADUI_X11_NOXI2", "1")
			}
			x11ScrollE2E(t, mode == "xi2")
		})
	}
}

func x11ScrollE2E(t *testing.T, wantXI bool) {
	t.Setenv("RADUI_BACKEND", "x11")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	xb := a.be.(*x11Backend)
	if got := xb.xi != nil; got != wantXI {
		t.Fatalf("XInput 2 in use = %v, want %v (Xvfb has XI 2.2)", got, wantXI)
	}
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	if x, err := ctl.QueryExtension("XTEST"); err != nil || !x.Present {
		t.Skip("the X server has no XTEST extension to play the user")
	}
	w, err := a.NewWindow(Options{Title: "radui x11 scroll", Width: 200, Height: 150})
	if err != nil {
		t.Fatal(err)
	}
	id := uint32(w.Native())
	var got []Event
	poll := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for e := range a.PollTimeout(20 * time.Millisecond) {
				got = append(got, e)
			}
		}
	}
	scrolls := func() []ScrollEvent {
		var ss []ScrollEvent
		for _, e := range got {
			if s, ok := e.(ScrollEvent); ok {
				ss = append(ss, s)
			}
		}
		got = got[:0]
		return ss
	}
	poll(200 * time.Millisecond)
	ctl.FakeInput(x11.EvMotionNotify, 0, 40, 30)
	ctl.Sync()
	poll(100 * time.Millisecond)
	got = got[:0]

	// Each notch of buttons 4 to 7 is one scroll: through XI2 the server
	// also sends a valuator change marked emulated, which must not count
	// twice.
	for _, btn := range []uint8{4, 5, 6, 7, 5} {
		ctl.FakeInput(x11.EvButtonPress, btn, 0, 0)
		ctl.FakeInput(x11.EvButtonRelease, btn, 0, 0)
	}
	ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	ctl.Sync()
	poll(300 * time.Millisecond)
	var clicks int
	for _, e := range got {
		if b, ok := e.(ButtonEvent); ok && b.Button == ButtonLeft && b.X == 40 && b.Y == 30 {
			clicks++
		}
	}
	if clicks != 2 {
		t.Errorf("left press and release: %d events, want 2: %#v", clicks, got)
	}
	ss := scrolls()
	want := [][2]float64{{0, -1}, {0, 1}, {-1, 0}, {1, 0}, {0, 1}}
	if len(ss) != len(want) {
		t.Fatalf("%d scroll events, want %d: %+v", len(ss), len(want), ss)
	}
	for i, s := range ss {
		if s.DX != want[i][0] || s.DY != want[i][1] || s.Precise || s.X != 40 || s.Y != 30 || s.Window != w {
			t.Errorf("scroll %d = %+v, want %v", i, s, want[i])
		}
	}
	if !wantXI {
		if xb.c.AsyncErrors != 0 {
			t.Fatalf("%d X errors, last %v", xb.c.AsyncErrors, xb.c.LastAsync)
		}
		return
	}

	// Smooth scrolling. Xvfb's devices have no scroll valuators and XTEST
	// cannot add any, so the master pointer is given a vertical scroll
	// valuator 2 (increment 15) and a horizontal one 3 (increment 10) by
	// a device-changed event, and the valuator events are handed to the
	// backend as the server would send them.
	op, dev := xb.xi.Opcode(), xb.xiPtr
	le := binary.LittleEndian
	dc := make([]byte, 32)
	dc[0], dc[1] = x11.GenericEvent, op
	le.PutUint16(dc[8:], x11.XIDeviceChanged)
	le.PutUint16(dc[10:], dev)
	le.PutUint16(dc[16:], 4)
	dc[20] = 1 // slave switch
	valuator := func(n uint16, v int32) []byte {
		c := make([]byte, 44)
		le.PutUint16(c, 2)
		le.PutUint16(c[2:], 11)
		le.PutUint16(c[6:], n)
		le.PutUint32(c[28:], uint32(v))
		return c
	}
	scroll := func(n, typ uint16, inc int32) []byte {
		c := make([]byte, 24)
		le.PutUint16(c, 3)
		le.PutUint16(c[2:], 6)
		le.PutUint16(c[6:], n)
		le.PutUint16(c[8:], typ)
		le.PutUint32(c[16:], uint32(inc))
		return c
	}
	dc = append(dc, valuator(2, 300)...)
	dc = append(dc, valuator(3, 0)...)
	dc = append(dc, scroll(2, x11.XIScrollVertical, 15)...)
	dc = append(dc, scroll(3, x11.XIScrollHorizontal, 10)...)
	le.PutUint32(dc[4:], uint32((len(dc)-32)/4))
	const unit = int64(1) << 32
	xb.dispatch([][]byte{
		dc,
		// A touchpad: half a notch down, then a notch and a half right.
		xiTestEvent(op, x11.XIMotion, dev, 0, id, 40, 30, 0, map[uint16]int64{2: 300*unit + 15*unit/2}),
		xiTestEvent(op, x11.XIMotion, dev, 0, id, 40, 30, 0, map[uint16]int64{3: 15 * unit}),
		// Its emulated button 5 must not scroll again.
		xiTestEvent(op, x11.XIButtonPress, dev, 5, id, 40, 30, x11.XIPointerEmulated, nil),
		xiTestEvent(op, x11.XIButtonRelease, dev, 5, id, 40, 30, x11.XIPointerEmulated, nil),
		// A wheel notch up, with pointer motion in the same event.
		xiTestEvent(op, x11.XIMotion, dev, 0, id, 50, 35, 0, map[uint16]int64{0: 50 * unit, 1: 35 * unit, 2: 300*unit - 15*unit/2}),
		// Another slave: new baselines from the event, then one notch.
		dc,
		xiTestEvent(op, x11.XIMotion, dev, 0, id, 50, 35, 0, map[uint16]int64{2: 315 * unit}),
		// The fingers leave, as the libinput driver says it: no change.
		xiTestEvent(op, x11.XIMotion, dev, 0, id, 50, 35, 0, map[uint16]int64{2: 315 * unit}),
	})
	poll(100 * time.Millisecond)
	var moves int
	for _, e := range got {
		if p, ok := e.(PointerEvent); ok && p.Kind == PointerMove {
			moves++
		}
	}
	if moves != 1 {
		t.Errorf("%d pointer moves, want 1 (scroll-only events are no motion): %#v", moves, got)
	}
	ss = scrolls()
	type sc struct {
		dx, dy  float64
		precise bool
	}
	wantS := []sc{{0, 0.5, true}, {1.5, 0, true}, {0, -1, false}, {0, 1, false}, {0, 0, true}}
	if len(ss) != len(wantS) {
		t.Fatalf("%d smooth scroll events, want %d: %+v", len(ss), len(wantS), ss)
	}
	for i, s := range ss {
		if (sc{s.DX, s.DY, s.Precise}) != wantS[i] {
			t.Errorf("smooth scroll %d = %+v, want %+v", i, s, wantS[i])
		}
		if s.End != (i == len(wantS)-1) {
			t.Errorf("smooth scroll %d: End %v", i, s.End)
		}
	}

	// Another client's grab (a menu of another app) had the pointer
	// while five notches were scrolled; it ends over our window with an
	// EnterNotify of mode Ungrab. The baseline must be read again then,
	// or the next notch counts six. XIQueryDevice answers as a real
	// server would, with the valuator at 375 after the unseen notches.
	queries := 0
	xb.xiQuery = func(uint16) ([]x11.DeviceInfo, error) {
		queries++
		q := slices.Clone(dc[:32])
		q = append(q, valuator(2, 375)...)
		q = append(q, scroll(2, x11.XIScrollVertical, 15)...)
		le.PutUint16(q[16:], 2)
		le.PutUint32(q[4:], uint32((len(q)-32)/4))
		d, err := x11.DecodeDeviceChanged(q)
		if err != nil {
			t.Fatal(err)
		}
		return []x11.DeviceInfo{{ID: dev, Use: x11.XIMasterPointer, DeviceClasses: d.DeviceClasses}}, nil
	}
	enter := func(mode uint8) []byte {
		ev := make([]byte, 32)
		ev[0] = x11.EvEnterNotify
		le.PutUint32(ev[8:], xb.scr.Root)
		le.PutUint32(ev[12:], id)
		le.PutUint16(ev[20:], 50)
		le.PutUint16(ev[22:], 35)
		le.PutUint16(ev[24:], 50)
		le.PutUint16(ev[26:], 35)
		ev[30], ev[31] = mode, 3 // same screen, focus
		return ev
	}
	xb.dispatch([][]byte{
		dc, // baseline 300, increment 15
		enter(2),
		xiTestEvent(op, x11.XIMotion, dev, 0, id, 50, 35, 0, map[uint16]int64{2: 390 * unit}),
	})
	poll(100 * time.Millisecond)
	if queries != 1 {
		t.Errorf("EnterNotify of mode Ungrab: %d device queries, want 1", queries)
	}
	if ss = scrolls(); len(ss) != 1 || ss[0].DX != 0 || ss[0].DY != 1 {
		t.Errorf("after another client's grab: %+v, want one notch down", ss)
	}

	// Emulated buttons are the scroll when the Scroller knows no scroll
	// valuator for the master: a master it was never told about, and one
	// whose XIQueryDevice answer has none (Xvfb's real one).
	xb.xiQuery = xb.xi.QueryDevice
	xb.dispatch([][]byte{
		xiTestEvent(op, x11.XIButtonPress, dev+100, 5, id, 50, 35, x11.XIPointerEmulated, nil),
		xiTestEvent(op, x11.XIButtonRelease, dev+100, 5, id, 50, 35, x11.XIPointerEmulated, nil),
		enter(0),
		xiTestEvent(op, x11.XIButtonPress, dev, 4, id, 50, 35, x11.XIPointerEmulated, nil),
		xiTestEvent(op, x11.XIButtonRelease, dev, 4, id, 50, 35, x11.XIPointerEmulated, nil),
	})
	poll(100 * time.Millisecond)
	ss = scrolls()
	if len(ss) != 2 || ss[0].DY != 1 || ss[1].DY != -1 || ss[0].DX != 0 || ss[1].DX != 0 || ss[0].Precise || ss[1].Precise {
		t.Errorf("emulated buttons without scroll valuators: %+v, want one notch down, one up", ss)
	}
	if xb.c.AsyncErrors != 0 {
		t.Fatalf("%d X errors, last %v", xb.c.AsyncErrors, xb.c.LastAsync)
	}
}

// TestX11CursorE2E sets every cursor shape on a real X server and checks
// that the server took them without an error.
func TestX11CursorE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	t.Setenv("RADUI_BACKEND", "x11")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	xb := a.be.(*x11Backend)
	w, err := a.NewWindow(Options{Title: "radui x11 cursors", Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[uint32]Cursor{}
	for c := CursorDefault; int(c) < len(cursorTable); c++ {
		w.SetCursor(c)
		if err := xb.c.Sync(); err != nil {
			t.Fatal(err)
		}
		if xb.c.AsyncErrors != 0 {
			t.Fatalf("cursor %d: %d X errors, last %v", c, xb.c.AsyncErrors, xb.c.LastAsync)
		}
		id := xb.cursors[c]
		if id == 0 {
			t.Fatalf("cursor %d not made", c)
		}
		if o, dup := ids[id]; dup {
			t.Fatalf("cursors %d and %d share id %#x", o, c, id)
		}
		ids[id] = c
	}
	// Cached per connection: setting them again makes none.
	for c := CursorDefault; int(c) < len(cursorTable); c++ {
		w.SetCursor(c)
	}
	if len(xb.cursors) != len(cursorTable) {
		t.Errorf("%d cursors cached", len(xb.cursors))
	}
	xb.c.Sync()
	if xb.c.AsyncErrors != 0 {
		t.Fatalf("%d X errors, last %v", xb.c.AsyncErrors, xb.c.LastAsync)
	}
}

// TestX11CursorNoFontE2E checks that a server without the cursor font
// leaves the parent's cursor for the glyph shapes, with no X errors, and
// that the font is asked for once.
func TestX11CursorNoFontE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	t.Setenv("RADUI_BACKEND", "x11")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	xb := a.be.(*x11Backend)
	xb.cursorFontName = "radui-no-such-cursor-font"
	w, err := a.NewWindow(Options{Title: "radui x11 no cursor font", Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	for c := CursorDefault; int(c) < len(cursorTable); c++ {
		w.SetCursor(c)
		if c == CursorDefault {
			if !xb.noCursorFont {
				t.Fatal("the missing font was not noted")
			}
			xb.cursorFontName = "cursor" // asked again, the font would open
		}
	}
	if err := xb.c.Sync(); err != nil {
		t.Fatal(err)
	}
	if xb.c.AsyncErrors != 0 {
		t.Fatalf("%d X errors, last %v", xb.c.AsyncErrors, xb.c.LastAsync)
	}
	if xb.cursorFont != 0 {
		t.Errorf("cursor font %#x opened", xb.cursorFont)
	}
	for c := CursorDefault; int(c) < len(cursorTable); c++ {
		if c == CursorHidden {
			continue
		}
		if id, ok := xb.cursors[c]; !ok || id != 0 {
			t.Errorf("cursor %d: %#x %v, want the parent's (0)", c, id, ok)
		}
	}
	if xb.cursors[CursorHidden] == 0 {
		t.Error("the hidden cursor needs no font but was not made")
	}
}
