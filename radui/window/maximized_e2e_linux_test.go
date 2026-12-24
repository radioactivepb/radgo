//go:build linux

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/internal/wltest"
)

// TestOpenMaximizedE2E opens a window maximized on a real compositor (#280)
// and checks that NewWindow returns with that size, that the window goes back
// to Options.Width and Height, and that a window larger than the screen opens
// no larger than the compositor's configure_bounds, where it sends one.
func TestOpenMaximizedE2E(t *testing.T) {
	needWaylandE2E(t, "headless Weston, KWin or Mutter")
	if wltest.IsSway() {
		t.Skip("sway tiles; it ignores maximize")
	}
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	run := func(w *Window, what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			w.Framebuffer().Clear(gfxWhite)
			w.Present()
			for range a.PollTimeout(50 * time.Millisecond) {
			}
			if ok() {
				return
			}
		}
		ww, wh := w.Size()
		t.Fatalf("%s: %dx%d, state %+v", what, ww, wh, w.State())
	}
	w, err := a.NewWindow(Options{Title: "maximized", Width: 420, Height: 310, Maximized: true})
	if err != nil {
		t.Fatal(err)
	}
	mw, mh := w.Size()
	if !w.State().Maximized || mw <= 420 || mh <= 310 {
		t.Errorf("opened at %dx%d, state %+v", mw, mh, w.State())
	}
	size := func(want bool, ww, wh int) func() bool {
		return func() bool {
			gw, gh := w.Size()
			return w.State().Maximized == want && gw == ww && gh == wh
		}
	}
	run(w, "still maximized", size(true, mw, mh))
	w.SetMaximized(false)
	run(w, "restored", size(false, 420, 310))
	w.SetMaximized(true)
	run(w, "maximized again", size(true, mw, mh))
	w.Hide()
	w.Show()
	run(w, "shown", size(true, mw, mh))
	w.SetMaximized(false)
	run(w, "restored after Show", size(false, 420, 310))

	big, err := a.NewWindow(Options{Title: "big", Width: 5000, Height: 4000})
	if err != nil {
		t.Fatal(err)
	}
	bw, bh := big.Size()
	p := big.be.(*wlWindow).place
	t.Logf("maximized %dx%d; asked for 5000x4000: %dx%d, bounds %dx%d", mw, mh, bw, bh, p.boundW, p.boundH)
	if p.boundW > 0 && (bw > p.boundW || bh > p.boundH) {
		t.Errorf("larger than the bounds")
	}
}

// TestSessionE2E closes an app with a remembered window and opens it again
// under a compositor with xdg-session-management-v1 (#280): the window comes
// back with the size and state it had, not with those of its Options.
func TestSessionE2E(t *testing.T) {
	needWaylandE2E(t, "a compositor with xdg-session-management-v1, such as KWin")
	id := ""
	// open runs an app that opens the window, calls do and closes it.
	open := func(do func(a *App, w *Window)) {
		t.Helper()
		a := NewApp()
		defer a.Close()
		got, err := a.OpenSession(id)
		if err == ErrNoSessions {
			t.Skip(err)
		}
		if err != nil {
			t.Fatal(err)
		}
		if id != "" && got != id {
			t.Errorf("the session was forgotten: id %q, had %q", got, id)
		}
		id = got
		w, err := a.NewWindow(Options{Title: "session", Width: 420, Height: 310, SessionName: "main"})
		if err != nil {
			t.Fatal(err)
		}
		do(a, w)
	}
	draw := func(a *App, w *Window) {
		for range 10 {
			w.Framebuffer().Clear(gfxWhite)
			w.Present()
			for range a.PollTimeout(50 * time.Millisecond) {
			}
		}
	}
	open(func(a *App, w *Window) {
		draw(a, w)
		w.SetSize(530, 370)
		draw(a, w)
	})
	open(func(a *App, w *Window) {
		if ww, wh := w.Size(); ww != 530 || wh != 370 || w.State().Maximized {
			t.Errorf("came back at %dx%d, state %+v; want 530x370", ww, wh, w.State())
		}
		w.SetMaximized(true)
		draw(a, w)
	})
	open(func(a *App, w *Window) {
		if !w.State().Maximized {
			t.Errorf("not maximized any more: state %+v", w.State())
		}
		draw(a, w)
	})
}
