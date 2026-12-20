//go:build linux

package window

import (
	"encoding/binary"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/internal/x11"
	"git.radon.win/radon/radgo/radui/internal/x11/x11test"
)

// TestX11DropFakeLimits: a source lists 1000 types (more than it was
// asked for), one with a name over the limit. The app reads at most
// x11.MaxDndTypes of them, skips the long name, lists
// text/plain;charset=utf-8 for UTF8_STRING, answers the position only
// once the app has seen it, and asks for each name once.
func TestX11DropFakeLimits(t *testing.T) {
	const first, n = 5000, 1000
	le := binary.LittleEndian
	var typeList atomic.Uint32
	s, a, xb := x11Fake(t, x11test.Options{Handle: func(r *x11test.Request) bool {
		switch r.Major {
		case 20: // GetProperty
			if le.Uint32(r.Data[8:]) != typeList.Load() {
				return false
			}
			body := make([]byte, 24, 24+4*n)
			le.PutUint32(body[0:], x11.AtomAtom)
			le.PutUint32(body[8:], n)
			for i := range n {
				body = le.AppendUint32(body, uint32(first+i))
			}
			r.C.Reply(r.Seq, 32, body)
			return true
		case 17: // GetAtomName
			atom := le.Uint32(r.Data[4:])
			name := "type/" + strings.Repeat("x", int(atom-first)%7)
			switch atom {
			case first:
				name = "UTF8_STRING"
			case first + 1:
				name = strings.Repeat("y", x11.MaxAtomName+1)
			default:
				name += string(rune('a' + (atom-first)%26))
				name += string(rune('a' + (atom-first)/26%26))
			}
			body := make([]byte, 24, 24+len(name))
			le.PutUint16(body[0:], uint16(len(name)))
			r.C.Reply(r.Seq, 0, append(body, name...))
			return true
		}
		return false
	}})
	typeList.Store(s.Atom("XdndTypeList"))
	if !xb.dnd.ok {
		t.Fatal("XDND not set up")
	}
	w, ww := x11FakeWindow(t, a)
	as := &xb.dnd.atoms
	const src = 0x900001
	count := func(major uint8) int {
		k := 0
		for _, r := range s.Requests() {
			if r.Major == major {
				k++
			}
		}
		return k
	}
	statuses := func() []x11.DndMessage {
		var out []x11.DndMessage
		for _, r := range s.Requests() {
			if r.Major == 25 {
				if m, ok := as.Decode(r.Data[12:44]); ok && m.Kind == x11.DndStatus {
					out = append(out, m)
				}
			}
		}
		return out
	}
	names0 := count(17)
	var enter DropEvent
	x11Watchdog(t, s, func() {
		a.queue = nil
		ev := as.EnterMsg(ww.id, src, 5, []uint32{first, first + 1, first + 2, first + 3})
		ev2 := as.PositionMsg(ww.id, src, 10, 10, 0, as.ActionCopy)
		xb.dispatch([][]byte{ev[:], ev2[:]})
		xb.c.Sync()
		for _, e := range a.queue {
			if d, ok := e.(DropEvent); ok && d.Kind == DropEnter {
				enter = d
			}
		}
	})
	if len(enter.Mimes) != x11.MaxDndTypes { // one long name skipped, one alias added
		t.Errorf("%d types, want %d", len(enter.Mimes), x11.MaxDndTypes)
	}
	if enter.Mimes[0] != "UTF8_STRING" || enter.Mimes[1] != x11MimeUTF8 {
		t.Errorf("types start %q", enter.Mimes[:3])
	}
	for _, m := range enter.Mimes {
		if len(m) > x11.MaxAtomName {
			t.Errorf("a type of %d bytes", len(m))
		}
	}
	if k := count(17) - names0; k != x11.MaxDndTypes {
		t.Errorf("%d GetAtomName requests, want %d", k, x11.MaxDndTypes)
	}
	if st := statuses(); len(st) != 0 {
		t.Fatalf("status sent before the app saw the position: %+v", st)
	}

	x11Watchdog(t, s, func() {
		w.AcceptDrop("type/not-offered")
		xb.c.Sync()
	})
	if st := statuses(); len(st) != 1 || st[0].Accept {
		t.Fatalf("status after accepting a type not offered: %+v", st)
	}
	x11Watchdog(t, s, func() {
		w.AcceptDrop(x11MimeUTF8)
		xb.c.Sync()
	})
	if st := statuses(); len(st) != 2 || !st[1].Accept || st[1].Action != as.ActionCopy || st[1].From != ww.id {
		t.Fatalf("status after accepting: %+v", st)
	}

	// The next drag with the same types asks for no names again.
	names1 := count(17)
	x11Watchdog(t, s, func() {
		ev := as.EnterMsg(ww.id, src, 5, []uint32{first, first + 1, first + 2, first + 3})
		xb.dispatch([][]byte{ev[:]})
		xb.c.Sync()
	})
	if k := count(17) - names1; k != 0 {
		t.Errorf("%d GetAtomName requests for known types", k)
	}
	// A message from a source that did not enter is ignored.
	x11Watchdog(t, s, func() {
		a.queue = nil
		ev := as.PositionMsg(ww.id, src+1, 10, 10, 0, as.ActionCopy)
		xb.dispatch([][]byte{ev[:]})
	})
	if slices.ContainsFunc(a.queue, func(e Event) bool { _, ok := e.(DropEvent); return ok }) {
		t.Error("a position from another source was reported")
	}
}

// TestX11DropExpiredBacklog is N22 of #76 comment 6520: a deterministic
// guard for S5 of comment 6486, which TestX11DropStalledE2E/flood
// catches only part of the time. The source-gone deadline has passed,
// and more packets than the connection's 512-packet channel holds are
// in the socket, the last an XdndPosition from the source. dropExpired
// must read them before it ends the drag.
func TestX11DropExpiredBacklog(t *testing.T) {
	// The socket buffer holds fewer packets than the flood, so it is
	// written from another goroutine; the server answers dropExpired's
	// round trip only once all of it is written, so it all comes first.
	written := make(chan struct{})
	var armed atomic.Bool
	s, a, xb := x11Fake(t, x11test.Options{Handle: func(r *x11test.Request) bool {
		if r.Major == x11test.OpGetInputFocus && armed.Load() {
			select {
			case <-written:
			case <-time.After(3 * time.Second):
			}
		}
		return false
	}})
	if !xb.dnd.ok {
		t.Fatal("XDND not set up")
	}
	_, ww := x11FakeWindow(t, a)
	cl := s.Requests()[0].C
	as := &xb.dnd.atoms
	const src, other = 0x900001, 0x900002
	var dropped, left bool
	x11Watchdog(t, s, func() {
		xb.dnd.in = x11DropIn{win: ww, src: src, entered: true, goneAt: time.Now().Add(-time.Millisecond)}
		defer func() { xb.dnd.in = x11DropIn{} }()
		armed.Store(true)
		go func() {
			defer close(written)
			for range 2000 {
				// Another source's positions: ignored, and no sign
				// that the drag's source is alive.
				m := as.PositionMsg(ww.id, other, 10, 10, 0, as.ActionCopy)
				cl.Event(0, m[:])
			}
			m := as.PositionMsg(ww.id, src, 10, 10, 0, as.ActionCopy)
			cl.Event(0, m[:])
		}()
		xb.dropExpired()
		armed.Store(false)
		dropped = xb.dnd.in.win == nil
		for e := range a.Poll() {
			if de, ok := e.(DropEvent); ok && de.Kind == DropLeave {
				left = true
			}
		}
	})
	if dropped || left {
		t.Errorf("drag ended (%v) with DropLeave (%v) although the source's position was queued", dropped, left)
	}
}

// TestX11DragPressGrabbedButton8 is N23 of #76 comment 6520: the core
// state carries buttons 1 to 5 only, so a press of button 1 made while
// button 8 is held must not be taken as the start of the implicit grab.
// Button 8 was pressed while a popup held the pointer, so no implicit
// grab began, and none ends at the drag's release.
func TestX11DragPressGrabbedButton8(t *testing.T) {
	s, a, xb := x11Fake(t, x11test.Options{})
	_, ww := x11FakeWindow(t, a)
	var dropped bool
	x11Watchdog(t, s, func() {
		defer func() { xb.ptrGrab = false; ww.held = ww.held[:0]; xb.dnd.out = nil }()
		xb.ptrGrab = true
		ww.held = append(ww.held, ButtonBack)
		xb.dndPress(ww, x11.InputEvent{Detail: 8, RootX: 150, RootY: 150, X: 50, Y: 50})
		xb.ptrGrab = false // the popup's grab ends while button 8 is held
		ww.held = append(ww.held, ButtonLeft)
		xb.dndPress(ww, x11.InputEvent{Detail: 1, RootX: 150, RootY: 150, X: 50, Y: 50})
		xb.dnd.out = &x11Drag{win: ww, byButton: true}
		rel := x11.InputEvent{Detail: 1, State: 0x100, RootX: 500, RootY: 500, X: 400, Y: 400}
		if !xb.dragging(ww, x11.EvButtonRelease, rel) {
			t.Fatal("release not taken by the drag")
		}
		ungrab := x11.InputEvent{Mode: 2, RootX: 500, RootY: 500, X: 400, Y: 400}
		dropped = xb.dragging(ww, x11.EvEnterNotify, ungrab)
	})
	if dropped {
		t.Error("ungrab crossing dropped, but no implicit grab began at the press of button 1")
	}
}

// TestX11DragUngrabWithPopupGrab (N17 of #47 comment 6444): a drag's
// release outside its window ends the press's implicit grab, and the
// one ungrab crossing that follows is not the app's. While a popup
// holds the app's pointer grab there is no implicit grab to end, so no
// crossing is to be dropped: a later ungrab crossing (the popup's own)
// is the app's. Nor is there one when the popup's grab was held at the
// press and ended during the drag with the button still down (N20 of
// #76 comment 6486).
func TestX11DragUngrabWithPopupGrab(t *testing.T) {
	s, a, xb := x11Fake(t, x11test.Options{})
	_, ww := x11FakeWindow(t, a)
	for _, tc := range []struct {
		name               string
		atPress, atRelease bool // the popup holds the pointer grab
		drop               bool // the ungrab crossing is the drag's
	}{
		{"no grab", false, false, true},
		{"grab held", true, true, false},
		{"grab ended during the drag", true, false, false},
	} {
		var dropped bool
		x11Watchdog(t, s, func() {
			defer func() { xb.ptrGrab = false }()
			xb.ptrGrab = tc.atPress
			xb.dndPress(ww, x11.InputEvent{Detail: 1, RootX: 150, RootY: 150, X: 50, Y: 50})
			xb.dnd.out = &x11Drag{win: ww, byButton: true}
			defer func() { xb.dnd.out = nil }()
			xb.ptrGrab = tc.atRelease
			rel := x11.InputEvent{Detail: 1, State: 0x100, RootX: 500, RootY: 500, X: 400, Y: 400}
			if !xb.dragging(ww, x11.EvButtonRelease, rel) {
				t.Fatal("release not taken by the drag")
			}
			ungrab := x11.InputEvent{Mode: 2, RootX: 500, RootY: 500, X: 400, Y: 400}
			dropped = xb.dragging(ww, x11.EvEnterNotify, ungrab)
		})
		if dropped != tc.drop {
			t.Errorf("%s: ungrab crossing dropped %v, want %v", tc.name, dropped, tc.drop)
		}
	}
}
