//go:build windows

package window

import (
	"slices"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// The tests send the two messages of the end of a session to real
// windows; the session itself goes on.

const endSessionLogoff = 0x80000000

// sessionApp is an App that has polled once, with its hidden window.
func sessionApp(t *testing.T) (*App, win32.HWND) {
	t.Helper()
	grace := endSessionGrace
	endSessionGrace = 500 * time.Millisecond
	round := endSessionRound
	endSessionRound = time.Second // a busy machine takes 200 ms between two messages
	t.Cleanup(func() { endSessionGrace, endSessionRound = grace, round })
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(a.Close)
	a.SetKeepRunning(true)
	for range a.PollTimeout(0) {
	}
	var h win32.HWND
	b := a.be.(winApp).b
	b.ui.call(func() { h = b.sessionWin })
	if h == 0 {
		t.Fatal("no hidden window")
	}
	return a, h
}

// send sends a message from a thread other than the UI thread, as
// Windows does; the answer comes on the channel.
func send(h win32.HWND, msg uint32, wp, lp uintptr) <-chan uintptr {
	c := make(chan uintptr, 1)
	go func() { c <- win32.SendMessage(h, msg, wp, lp) }()
	return c
}

// The hidden window is there before the app's first one (openSession).
func TestSessionWindowFirst(t *testing.T) {
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Skip(err)
	}
	defer a.Close()
	var before win32.HWND
	b := a.be.(winApp).b
	b.ui.call(func() { before = b.sessionWin })
	if _, err := a.NewWindow(Options{Title: "session", Width: 200, Height: 100}); err != nil {
		t.Skip(err)
	}
	var after win32.HWND
	b.ui.call(func() { after = b.sessionWin })
	for range a.PollTimeout(0) {
	}
	var polled win32.HWND
	b.ui.call(func() { polled = b.sessionWin })
	if before != 0 || after == 0 || polled != after {
		t.Errorf("the hidden window is %x at first, %x after NewWindow, %x after a poll", before, after, polled)
	}
}

// answer polls until the message is answered, giving each event to f.
func answer(t *testing.T, a *App, c <-chan uintptr, f func(Event)) uintptr {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		for e := range a.PollTimeout(10 * time.Millisecond) {
			if f != nil {
				f(e)
			}
		}
		select {
		case r := <-c:
			return r
		default:
		}
	}
	t.Fatal("no answer")
	return 0
}

// wine reports whether the tests run under Wine, which only stubs the
// block reason.
func wine() bool {
	return win32.NewDLL("ntdll.dll").Proc("wine_get_version").Find() == nil
}

// blockReason reports whether h has a reason that holds up the end of
// the session. Call it on the UI thread.
func blockReason(h win32.HWND) bool {
	var buf [256]uint16
	n := uint32(len(buf))
	r, _, _ := user32session.Proc("ShutdownBlockReasonQuery").Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	return r != 0
}

// appEvents keeps the QuitEvents and CloseEvents.
func appEvents(got *[]Event) func(Event) {
	return func(e Event) {
		switch e.(type) {
		case QuitEvent, CloseEvent:
			*got = append(*got, e)
		}
	}
}

// TestWindowsEndSessionAgreed: an app that closes its window on the
// CloseEvent answers yes, and is then given grace.
func TestWindowsEndSessionAgreed(t *testing.T) {
	a, hidden := sessionApp(t)
	w, err := a.NewWindow(Options{Title: "session", Width: 200, Height: 120})
	if err != nil {
		t.Fatal(err)
	}
	wh := win32.HWND(w.Native())
	var got []Event
	r := answer(t, a, send(wh, wmQueryEndSession, 0, endSessionLogoff), func(e Event) {
		appEvents(&got)(e)
		if c, ok := e.(CloseEvent); ok {
			c.Window.Close()
		}
	})
	if r != 1 {
		t.Errorf("answer %d, want 1", r)
	}
	if want := []Event{QuitEvent{}, CloseEvent{w}}; !slices.Equal(got, want) {
		t.Errorf("events %v, want %v", got, want)
	}
	got = nil
	start := time.Now()
	answer(t, a, send(hidden, wmEndSession, 1, endSessionLogoff), appEvents(&got))
	if d := time.Since(start); d < endSessionGrace {
		t.Errorf("WM_ENDSESSION answered after %v, want the grace time", d)
	}
	if len(got) != 0 {
		t.Errorf("asked again: %v", got)
	}
}

// TestWindowsEndSessionRefused: an app that keeps its window answers no
// and leaves a reason; once the end is called off it is asked anew.
func TestWindowsEndSessionRefused(t *testing.T) {
	a, hidden := sessionApp(t)
	w, err := a.NewWindow(Options{Title: "session", Width: 200, Height: 120})
	if err != nil {
		t.Fatal(err)
	}
	b := a.be.(winApp).b
	for range 2 {
		time.Sleep(2 * endSessionRound) // a sign-out of its own
		var got []Event
		c := send(win32.HWND(w.Native()), wmQueryEndSession, 0, endSessionLogoff)
		if r := answer(t, a, c, appEvents(&got)); r != 0 {
			t.Errorf("answer %d, want 0", r)
		}
		if want := []Event{QuitEvent{}, CloseEvent{w}}; !slices.Equal(got, want) {
			t.Errorf("events %v, want %v", got, want)
		}
		var blocked bool
		b.ui.call(func() { blocked = blockReason(hidden) })
		if !blocked && !wine() {
			t.Error("no block reason")
		}
		// Another window of the app, asked right after: no again, and
		// the app is not asked twice.
		got = nil
		if r := answer(t, a, send(hidden, wmQueryEndSession, 0, endSessionLogoff), appEvents(&got)); r != 0 || len(got) != 0 {
			t.Errorf("second window: answer %d with events %v, want 0 and none", r, got)
		}
		answer(t, a, send(hidden, wmEndSession, 0, endSessionLogoff), nil)
		b.ui.call(func() { blocked = blockReason(hidden) })
		if blocked {
			t.Error("the block reason stayed")
		}
	}
}

// TestWindowsEndSessionNoWindow: an app with no window hears of it, and
// one that ignores it says yes and is held only for the grace time.
func TestWindowsEndSessionNoWindow(t *testing.T) {
	a, hidden := sessionApp(t)
	var got []Event
	if r := answer(t, a, send(hidden, wmQueryEndSession, 0, endSessionLogoff), appEvents(&got)); r != 1 {
		t.Errorf("answer %d, want 1", r)
	}
	if want := []Event{QuitEvent{}}; !slices.Equal(got, want) {
		t.Errorf("events %v, want %v", got, want)
	}
	start := time.Now()
	answer(t, a, send(hidden, wmEndSession, 1, endSessionLogoff), nil)
	if d := time.Since(start); d < endSessionGrace || d > 4*endSessionGrace {
		t.Errorf("WM_ENDSESSION answered after %v, want the grace time %v", d, endSessionGrace)
	}
}

// TestWindowsEndSessionForced: a forced end is answered at once and the
// events come with WM_ENDSESSION.
func TestWindowsEndSessionForced(t *testing.T) {
	a, hidden := sessionApp(t)
	const forced = uintptr(endSessionLogoff | endSessionCritical)
	var got []Event
	if r := answer(t, a, send(hidden, wmQueryEndSession, 0, forced), appEvents(&got)); r != 1 || len(got) != 0 {
		t.Errorf("answer %d with events %v, want 1 and none", r, got)
	}
	answer(t, a, send(hidden, wmEndSession, 1, forced), appEvents(&got))
	if want := []Event{QuitEvent{}}; !slices.Equal(got, want) {
		t.Errorf("events %v, want %v", got, want)
	}
}

// TestWindowsEndSessionClose: an app that closes itself on the QuitEvent
// keeps Windows waiting, so that the code after its loop runs.
func TestWindowsEndSessionClose(t *testing.T) {
	a, hidden := sessionApp(t)
	start := time.Now()
	c := send(hidden, wmQueryEndSession, 0, endSessionLogoff)
	for quit := false; !quit; {
		if time.Since(start) > 10*time.Second {
			t.Fatal("no QuitEvent")
		}
		for e := range a.PollTimeout(10 * time.Millisecond) {
			if _, ok := e.(QuitEvent); ok {
				quit = true
			}
		}
	}
	a.Close()
	closed := time.Now()
	select {
	case <-c:
		t.Error("answered before the code after App.Close had its time")
	case <-time.After(endSessionGrace / 2):
	}
	select {
	case r := <-c:
		if r != 1 {
			t.Errorf("answer %d, want 1", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("no answer %v after Close", time.Since(closed))
	}
}
