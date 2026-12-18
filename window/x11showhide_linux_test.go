//go:build linux

package window

import (
	"encoding/binary"
	"slices"
	"sync"
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/x11"
	"git.radon.win/radon/radui-go/v2/internal/x11/x11test"
)

// showHideX11Words returns the 32-bit words of a recorded request after
// its header word.
func showHideX11Words(r x11test.Request) []uint32 {
	var out []uint32
	for i := 4; i+4 <= len(r.Data); i += 4 {
		out = append(out, binary.LittleEndian.Uint32(r.Data[i:]))
	}
	return out
}

func showHideX11Reqs(s *x11test.Server, major uint8) []x11test.Request {
	var out []x11test.Request
	for _, r := range s.Requests() {
		if r.Major == major {
			out = append(out, r)
		}
	}
	return out
}

// TestShowHideX11Fake checks the requests of Hide, Show, Activate and
// SetKeepAbove: Hide withdraws (UnmapWindow and a synthetic
// UnmapNotify) and keeps _NET_WM_STATE, which Show sets again (with
// _NET_WM_STATE_ABOVE and FULLSCREEN asked for while hidden, without
// HIDDEN) before
// MapWindow; Activate sends _NET_ACTIVE_WINDOW with the startup ID's
// time stamp.
func TestShowHideX11Fake(t *testing.T) {
	var (
		mu        sync.Mutex // the fake server answers on its own goroutine
		stateAtom uint32
		stateVals []uint32
		srv       *x11test.Server
	)
	setState := func(atom uint32, vals []uint32) {
		mu.Lock()
		stateAtom, stateVals = atom, vals
		mu.Unlock()
	}
	s, a, b := x11Fake(t, x11test.Options{Handle: func(r *x11test.Request) bool {
		const opGetProperty = 20
		mu.Lock()
		defer mu.Unlock()
		if r.Major != opGetProperty || stateAtom == 0 || binary.LittleEndian.Uint32(r.Data[8:]) != stateAtom {
			return false
		}
		body := make([]byte, 24+4*len(stateVals))
		binary.LittleEndian.PutUint32(body[0:], uint32(x11.AtomAtom))
		binary.LittleEndian.PutUint32(body[8:], uint32(len(stateVals)))
		for i, v := range stateVals {
			binary.LittleEndian.PutUint32(body[24+4*i:], v)
		}
		r.C.Reply(r.Seq, 32, body)
		return true
	}})
	srv = s
	w, ww := x11FakeWindow(t, a)
	at := b.atoms
	vals := []uint32{at.netWMStateMaxH, at.netWMStateMaxV, at.netWMStateHidden}
	setState(at.netWMState, vals)

	const (
		opMapWindow      = 8
		opUnmapWindow    = 10
		opChangeProperty = 18
		opSendEvent      = 25
	)
	// propNotify delivers a _NET_WM_STATE PropertyNotify and returns the
	// StateEvents it queued.
	propNotify := func() []StateEvent {
		ev := make([]byte, 32)
		ev[0] = x11.EvPropertyNotify
		binary.LittleEndian.PutUint32(ev[4:], ww.id)
		binary.LittleEndian.PutUint32(ev[8:], at.netWMState)
		n := len(a.queue)
		x11Watchdog(t, srv, func() { b.dispatch([][]byte{ev}) })
		var out []StateEvent
		for _, e := range a.queue[n:] {
			if se, ok := e.(StateEvent); ok {
				out = append(out, se)
			}
		}
		return out
	}
	if evs := propNotify(); len(evs) != 1 || !evs[0].State.Maximized {
		t.Fatalf("StateEvents for a maximized window %+v", evs)
	}
	before := len(showHideX11Reqs(srv, opSendEvent))
	x11Watchdog(t, srv, func() { w.Hide(); b.c.Sync() })
	// The window manager deletes a withdrawn window's _NET_WM_STATE;
	// that is no change of state for the app.
	setState(at.netWMState, nil)
	if evs := propNotify(); len(evs) != 0 {
		t.Errorf("StateEvents while withdrawn %+v", evs)
	}
	setState(at.netWMState, vals)
	un := showHideX11Reqs(srv, opUnmapWindow)
	if len(un) != 1 || showHideX11Words(un[0])[0] != ww.id {
		t.Fatalf("UnmapWindow requests %d", len(un))
	}
	sends := showHideX11Reqs(srv, opSendEvent)[before:]
	if len(sends) != 1 {
		t.Fatalf("%d SendEvents after Hide, want 1", len(sends))
	}
	ev := sends[0].Data[12:44]
	if ev[0] != x11.EvUnmapNotify || binary.LittleEndian.Uint32(ev[4:]) != b.scr.Root || binary.LittleEndian.Uint32(ev[8:]) != ww.id {
		t.Errorf("synthetic UnmapNotify % x", ev[:12])
	}
	x11Watchdog(t, srv, func() {
		if !w.SetKeepAbove(true) {
			t.Error("SetKeepAbove = false on X11")
		}
		b.c.Sync()
	})
	if n := len(showHideX11Reqs(srv, opSendEvent)) - before; n != 1 {
		t.Errorf("SetKeepAbove on a hidden window sent %d more events", n-1)
	}

	x11Watchdog(t, srv, func() { w.SetFullscreen(true); b.c.Sync() }) // kept for Show
	if n := len(showHideX11Reqs(srv, opSendEvent)) - before; n != 1 {
		t.Errorf("SetFullscreen on a hidden window sent %d more events", n-1)
	}
	nProps := len(showHideX11Reqs(srv, opChangeProperty))
	x11Watchdog(t, srv, func() { w.Show(); b.c.Sync() })
	var state []uint32
	for _, r := range showHideX11Reqs(srv, opChangeProperty)[nProps:] {
		if wd := showHideX11Words(r); wd[0] == ww.id && wd[1] == at.netWMState {
			state = wd[5 : 5+wd[4]]
		}
	}
	if want := []uint32{at.netWMStateMaxH, at.netWMStateMaxV, at.netWMStateFullscreen, at.netWMStateAbove}; !slices.Equal(state, want) {
		t.Errorf("_NET_WM_STATE before mapping %v, want %v", state, want)
	}
	maps := showHideX11Reqs(srv, opMapWindow)
	if len(maps) != 2 || showHideX11Words(maps[1])[0] != ww.id {
		t.Errorf("%d MapWindow requests, want 2 (NewWindow and Show)", len(maps))
	}

	// Activate with a startup ID: its time; without: the last press.
	nSends := len(showHideX11Reqs(srv, opSendEvent))
	b.userTime = 777
	x11Watchdog(t, srv, func() {
		w.Activate("myapp-1-host-cmd-0_TIME4242")
		w.Activate("")
		w.SetKeepAbove(false)
		b.c.Sync()
	})
	sends = showHideX11Reqs(srv, opSendEvent)[nSends:]
	if len(sends) != 3 {
		t.Fatalf("%d SendEvents, want 3", len(sends))
	}
	for i, want := range [][]uint32{
		{at.netActiveWindow, 1, 4242, 0},
		{at.netActiveWindow, 1, 777, 0},
		{at.netWMState, 0, at.netWMStateAbove, 0},
	} {
		ev := sends[i].Data[12:44]
		got := []uint32{binary.LittleEndian.Uint32(ev[8:]), binary.LittleEndian.Uint32(ev[12:]),
			binary.LittleEndian.Uint32(ev[16:]), binary.LittleEndian.Uint32(ev[20:])}
		if ev[0] != x11.EvClientMessage || binary.LittleEndian.Uint32(ev[4:]) != ww.id || !slices.Equal(got, want) {
			t.Errorf("client message %d: code %d type/data %v, want %v", i, ev[0], got, want)
		}
	}
}

func TestShowHideStartupTime(t *testing.T) {
	for _, c := range []struct {
		id   string
		t    uint32
		okay bool
	}{
		{"app-1-host-x_TIME123", 123, true},
		{"_TIME4294967295", 4294967295, true},
		{"_TIME4294967296", 0, false},
		{"_TIME0", 0, false},
		{"_TIME", 0, false},
		{"_TIME12x", 0, false},
		{"wayland-token", 0, false},
		{"", 0, false},
	} {
		if got, ok := startupTime(c.id); got != c.t || ok != c.okay {
			t.Errorf("startupTime(%q) = %d, %v; want %d, %v", c.id, got, ok, c.t, c.okay)
		}
	}
}
