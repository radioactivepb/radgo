//go:build linux

package window

import (
	"encoding/binary"
	"slices"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/internal/x11/x11test"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// suspendEvents returns what evs say of w, and fails for another window.
func suspendEvents(t *testing.T, w *Window, evs []Event) (out []bool) {
	t.Helper()
	for _, e := range evs {
		if se, ok := e.(SuspendEvent); ok {
			if se.Target() != w {
				t.Errorf("SuspendEvent for another window")
			}
			out = append(out, se.Suspended)
		}
	}
	return out
}

func TestSuspendWayland(t *testing.T) {
	s := showHideWlFake(t, false)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "suspend"})
	if err != nil {
		t.Fatal(err)
	}
	showHideFrame(t, w)
	if evs := suspendEvents(t, w, slices.Collect(a.PollTimeout(0))); evs != nil || w.Suspended() {
		t.Fatalf("new window: events %v, Suspended %v", evs, w.Suspended())
	}
	serial := uint32(1)
	// configure sends a configure with states and returns the
	// SuspendEvents once the client has answered it.
	configure := func(states ...uint32) []bool {
		t.Helper()
		serial++
		s.mu.Lock()
		top, xs := s.top, s.xsurf
		s.mu.Unlock()
		s.send(top, 0, int32(0), int32(0), states)
		s.send(xs, 0, serial)
		return suspendEvents(t, w, wlPump(t, a, "configure", func() bool { return s.acked(serial) }))
	}
	expect := func(got []bool, state bool, want ...bool) {
		t.Helper()
		if !slices.Equal(got, want) || w.Suspended() != state {
			t.Errorf("events %v, Suspended %v; want %v, %v", got, w.Suspended(), want, state)
		}
	}
	expect(configure(wayland.StateSuspended), true, true)
	if w.State() != (WindowState{}) {
		t.Errorf("State = %+v, want a normal window", w.State())
	}
	expect(configure(wayland.StateSuspended), true)
	// The fake configures no popups; Suspended only needs the parent.
	if !(&Window{parent: w}).Suspended() {
		t.Error("popup of a suspended window: Suspended = false")
	}
	expect(configure(), false, false)
	expect(configure(), false)

	// Hide ends it, so nothing stays stopped when the window comes back.
	expect(configure(wayland.StateSuspended), true, true)
	w.Hide()
	expect(suspendEvents(t, w, slices.Collect(a.PollTimeout(0))), false, false)
	w.Show()
	expect(suspendEvents(t, w, slices.Collect(a.PollTimeout(0))), false)
	expect(configure(wayland.StateSuspended), true, true)

	w.Close()
	if w.Suspended() {
		t.Error("closed window: Suspended = true")
	}
}

func TestSuspendX11Fake(t *testing.T) {
	var (
		mu     sync.Mutex // the fake server answers on its own goroutine
		atom   uint32
		values []uint32
	)
	s, a, b := x11Fake(t, x11test.Options{Handle: func(r *x11test.Request) bool {
		const opGetProperty = 20
		mu.Lock()
		defer mu.Unlock()
		if r.Major != opGetProperty || atom == 0 || binary.LittleEndian.Uint32(r.Data[8:]) != atom {
			return false
		}
		body := make([]byte, 24+4*len(values))
		binary.LittleEndian.PutUint32(body[0:], uint32(x11.AtomAtom))
		binary.LittleEndian.PutUint32(body[8:], uint32(len(values)))
		for i, v := range values {
			binary.LittleEndian.PutUint32(body[24+4*i:], v)
		}
		r.C.Reply(r.Seq, 32, body)
		return true
	}})
	w, ww := x11FakeWindow(t, a)
	for range a.PollTimeout(0) {
	}
	state := func(vals ...uint32) []bool {
		t.Helper()
		mu.Lock()
		atom, values = b.atoms.netWMState, vals
		mu.Unlock()
		ev := make([]byte, 32)
		ev[0] = x11.EvPropertyNotify
		binary.LittleEndian.PutUint32(ev[4:], ww.id)
		binary.LittleEndian.PutUint32(ev[8:], b.atoms.netWMState)
		var out []bool
		x11Watchdog(t, s, func() {
			b.dispatch([][]byte{ev})
			out = suspendEvents(t, w, slices.Collect(a.PollTimeout(0)))
		})
		return out
	}
	if got := state(b.atoms.netWMStateHidden); !slices.Equal(got, []bool{true}) || !w.Suspended() {
		t.Errorf("HIDDEN: events %v, Suspended %v", got, w.Suspended())
	}
	if got := state(b.atoms.netWMStateHidden, b.atoms.netWMStateFullscreen); got != nil {
		t.Errorf("still HIDDEN: events %v", got)
	}
	if got := state(); !slices.Equal(got, []bool{false}) || w.Suspended() {
		t.Errorf("shown: events %v, Suspended %v", got, w.Suspended())
	}
}

// A window that a modal window holds back still hears of it.
func TestSuspendPassesModal(t *testing.T) {
	a := &App{}
	owner := &Window{app: a}
	owner.owned = []*Window{{app: a, owner: owner, modal: true}}
	if owner.modalBlocker() == nil {
		t.Fatal("no modal window")
	}
	if _, ok := a.admit(SuspendEvent{Window: owner, Suspended: true}); !ok {
		t.Error("SuspendEvent held back")
	}
}
