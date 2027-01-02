//go:build windows

package launcher

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// TestWindowsButtonMadeAgain: a TaskbarButtonCreated message, sent or
// posted, makes the Entry send the count and the progress again, and
// none does after Close. The test sends the message itself, to a hidden
// window.
func TestWindowsButtonMadeAgain(t *testing.T) {
	created, err := win32.RegisterWindowMessage("TaskbarButtonCreated")
	if err != nil {
		t.Fatal(err)
	}
	w, err := winshell.Start(0, func(uint32, uintptr, uintptr) (uintptr, bool) { return 0, false })
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e, err := New(ctx, &Options{Window: uintptr(w.HWND())})
	if err != nil {
		t.Skipf("no task bar: %v", err)
	}
	defer e.Close()
	tb := e.be.(*taskbar)
	if tb.button == nil || len(tb.button.hooks) != 2 {
		t.Fatalf("the window is not watched: %+v", tb.button)
	}
	redrawn := make(chan state, 10)
	tb.do(func() error {
		tb.redrawn = func(err error) {
			if err != nil {
				t.Logf("redraw: %v", err)
			}
			redrawn <- tb.shown
		}
		return nil
	})
	// A window without a button may refuse the two; the test is about
	// what is sent again, so it stands in for them then.
	if err := e.SetCount(3); err != nil {
		t.Logf("SetCount: %v", err)
		tb.do(func() error { tb.shown.count = 3; return nil })
	}
	if err := e.SetProgress(0.5); err != nil {
		t.Logf("SetProgress: %v", err)
		tb.do(func() error { tb.shown.progress = 0.5; return nil })
	}

	for _, how := range []struct {
		name string
		send func()
	}{
		{"sent", func() { win32.SendMessage(w.HWND(), created, 0, 0) }},
		{"posted", func() { win32.PostMessage(w.HWND(), created, 0, 0) }},
	} {
		how.send()
		select {
		case got := <-redrawn:
			if want := (state{count: 3, progress: 0.5}); got != want {
				t.Errorf("%s: sent again %+v, want %+v", how.name, got, want)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("%s: nothing was sent again", how.name)
		}
	}

	if err := e.Close(); err != nil {
		t.Logf("Close: %v", err)
	}
	buttons.Lock()
	left := len(buttons.watched)
	buttons.Unlock()
	if left != 0 {
		t.Errorf("%d windows still watched after Close", left)
	}
	win32.SendMessage(w.HWND(), created, 0, 0)
	select {
	case got := <-redrawn:
		t.Errorf("sent again after Close: %+v", got)
	case <-time.After(200 * time.Millisecond):
	}
}
