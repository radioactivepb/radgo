package widget

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/window"
)

// issue261Run is the case of issue #261 on app: two windows with a Root
// each in one RunWith. Window A closes (the user clicks its close
// button) while its Root has work pending, set up by pend. The loop
// must then sleep, where it used to spin on the closed Root's Deadline
// of 0 until the app ended; a function posted to the closed Root from
// another goroutine must still run, and what it starts must not make
// the loop spin either.
func issue261Run(t testing.TB, app *window.App, pend func(ra *Root, wa *window.Window)) {
	t.Helper()
	wa, err := app.NewWindow(window.Options{Title: "A", Width: 120, Height: 80})
	if err != nil {
		t.Fatal(err)
	}
	wb, err := app.NewWindow(window.Options{Title: "B", Width: 120, Height: 80})
	if err != nil {
		t.Fatal(err)
	}
	th := testTheme(t, Light)
	ra, rb := NewRoot(wa, th), NewRoot(wb, th)
	ra.SetContent(NewLabel("a"))
	rb.SetContent(NewLabel("b"))
	fired := false // a timer of A's still waiting when A closes: dropped
	ra.After(150*time.Millisecond, func() { fired = true })
	pend(ra, wa)

	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	ticks, closedAt := 0, 0
	posted := make(chan struct{})
	// The user clicks A's close button 20 ms in; a worker reports back
	// to A's Root after that, not knowing the window is gone.
	time.AfterFunc(20*time.Millisecond, func() { app.Post(window.CloseEvent{Window: wa}) })
	time.AfterFunc(300*time.Millisecond, func() {
		ra.Post(func() {
			ra.After(time.Millisecond, func() { fired = true })
			ra.Animate(func(time.Time) bool { fired = true; return true })
			ra.Invalidate()
			close(posted)
		})
	})
	err = RunWith(ctx, app, &RunOptions{NoAccess: true, OnTick: func() {
		ticks++
		if wa.Closed() && closedAt == 0 {
			closedAt = ticks
		}
	}}, ra, rb)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("RunWith = %v, want the context's deadline (window B stays open)", err)
	}
	if !wa.Closed() || wb.Closed() {
		t.Fatalf("closed: A %v, B %v; want true, false", wa.Closed(), wb.Closed())
	}
	// B has nothing to do, so the turns after the close are the few
	// that events and the posted function cause. Spinning made over a
	// million a second.
	if after := ticks - closedAt; after > 200 {
		t.Errorf("the loop spins after one of two windows closed: %d turns in under 0.8 s", after)
	}
	if d := ra.Deadline(); d != -1 {
		t.Errorf("closed Root's Deadline = %v, want -1", d)
	}
	select {
	case <-posted:
	default:
		t.Error("a function posted to the closed Root did not run")
	}
	if fired {
		t.Error("a timer or animation of the closed Root ran")
	}
	if len(ra.timers) != 0 || len(ra.anims) != 0 {
		t.Errorf("closed Root keeps %d timers and %d animations", len(ra.timers), len(ra.anims))
	}
}

// issue261Pending are the kinds of pending work the issue names.
var issue261Pending = []struct {
	name string
	pend func(ra *Root, wa *window.Window)
}{
	{"timer", func(ra *Root, _ *window.Window) { ra.After(250*time.Millisecond, func() {}) }},
	{"caret", func(ra *Root, wa *window.Window) {
		f := NewTextField("")
		ra.SetContent(f)
		ra.Handle(window.FocusEvent{Window: wa, Focused: true})
		ra.SetFocus(f) // its caret blinks: a timer and repaints
	}},
	{"animation", func(ra *Root, _ *window.Window) { ra.Animate(func(time.Time) bool { return true }) }},
}

// TestIssue261ClosedRootE2E runs the case with real windows: on the
// desktop of Windows and macOS with RADUI_E2E=1, on Linux on an X server
// or compositor, a private Xvfb started with -noreset, and
//
//	RADUI_E2E=1 RADUI_BACKEND=x11 DISPLAY=:N go test -run Issue261 ./widget
//
// The same case runs in every go test on Linux against the fake X
// server (issue261_linux_test.go).
func TestIssue261ClosedRootE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY (or WAYLAND_DISPLAY)")
	}
	for _, c := range issue261Pending {
		t.Run(c.name, func(t *testing.T) {
			onMain(t, func(t testing.TB) {
				app := window.NewApp()
				if app.Err() != nil {
					t.Skip(app.Err())
				}
				defer app.Close()
				issue261Run(t, app, c.pend)
			})
		})
	}
}

// TestIssue261ClosedHostStep checks Step(nil) and Deadline on a Root
// whose host is not a window: such a host has no closed state, so the
// frame runs as before.
func TestIssue261ClosedHostStep(t *testing.T) {
	r, _ := newTestRoot(t, 80, 40, NewLabel("x"))
	ran := false
	r.After(0, func() { ran = true })
	if d := r.Deadline(); d != 0 {
		t.Fatalf("Deadline = %v, want 0 (work pending)", d)
	}
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	if !ran {
		t.Error("the timer of an offscreen Root did not run")
	}
}
