//go:build darwin

package window

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// terminate: ends a process with exit code 0, which go test takes for a
// pass, and AppKit's own quit handler calls it. So each test here runs
// its body in a process of its own and looks at what that printed.

const quitChildEnv = "RADUI_QUIT_CHILD"

// quitChild reports whether this is the test's own process. If it is
// not, it runs the test in one and returns its output and how it ended.
func quitChild(t *testing.T) (child bool, out string, err error) {
	t.Helper()
	needE2E(t)
	if os.Getenv(quitChildEnv) == t.Name() {
		return true, "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	cmd.Env = append(os.Environ(), quitChildEnv+"="+t.Name())
	b, err := cmd.CombinedOutput()
	return false, string(b), err
}

// quitApp runs f on the main thread with a new App.
func quitApp(t *testing.T, f func(a *App)) {
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		f(a)
	})
}

// sendQuit sends this process the Apple event that the Dock menu's Quit
// and a log out send. Call it on the main thread.
func sendQuit(t *testing.T) bool {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	desc := darwin.Class("NSAppleEventDescriptor")
	me := desc.Send("descriptorWithProcessIdentifier:", int32(os.Getpid()))
	ev := desc.Send("appleEventWithEventClass:eventID:targetDescriptor:returnID:transactionID:",
		coreEventClass, quitEventID, me, -1, int32(0)) // kAutoGenerateReturnID, kAnyTransactionID
	var nserr darwin.ID
	// kAENoReply: only this thread could give the answer.
	if ev.Send("sendEventWithOptions:timeout:error:", uintptr(1), 5.0, unsafe.Pointer(&nserr)) == 0 {
		t.Error("the quit event was not sent: ", nserr.Send("localizedDescription").GoString())
		return false
	}
	return true
}

// pollQuit polls until the QuitEvent comes and returns the events of
// that poll from it on.
func pollQuit(t *testing.T, a *App) []Event {
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		evs := slices.Collect(a.PollTimeout(10 * time.Millisecond))
		for i, e := range evs {
			if _, ok := e.(QuitEvent); ok {
				return evs[i:]
			}
			if _, ok := e.(CloseEvent); ok {
				t.Error("CloseEvent before the QuitEvent")
			}
		}
	}
	t.Error("no QuitEvent")
	return nil
}

// TestQuitAppleEventE2E: with two windows the app gets a QuitEvent,
// then a CloseEvent for each, and the process lives.
func TestQuitAppleEventE2E(t *testing.T) {
	child, out, err := quitChild(t)
	if !child {
		if err != nil || !strings.Contains(out, "quit child: done") {
			t.Errorf("%v\n%s", err, out)
		}
		return
	}
	quitApp(t, func(a *App) {
		var wins []*Window
		for range 2 {
			w, err := a.NewWindow(Options{Title: "radui quit e2e", Width: 200, Height: 120})
			if err != nil {
				t.Error(err)
				return
			}
			wins = append(wins, w)
		}
		pump(a, 300*time.Millisecond)
		if !sendQuit(t) {
			return
		}
		evs := pollQuit(t, a)
		closes := findAll[CloseEvent](append(evs, pump(a, 300*time.Millisecond)...))
		if len(closes) != 2 || !slices.Contains(closes, CloseEvent{wins[0]}) || !slices.Contains(closes, CloseEvent{wins[1]}) {
			t.Errorf("CloseEvents: %v", closes)
		}
		fmt.Println("quit child: done")
	})
}

// TestQuitAppleEventNoWindowE2E: an app that keeps running with no
// window gets the QuitEvent.
func TestQuitAppleEventNoWindowE2E(t *testing.T) {
	child, out, err := quitChild(t)
	if !child {
		if err != nil || !strings.Contains(out, "quit child: done") {
			t.Errorf("%v\n%s", err, out)
		}
		return
	}
	quitApp(t, func(a *App) {
		a.SetKeepRunning(true)
		pump(a, 300*time.Millisecond)
		if !sendQuit(t) {
			return
		}
		pollQuit(t, a)
		pump(a, 300*time.Millisecond)
		fmt.Println("quit child: done")
	})
}

// TestQuitIgnoredE2E: an app with no window that ignores the QuitEvent
// and keeps polling is ended after quitGrace, also while its poll
// sleeps.
func TestQuitIgnoredE2E(t *testing.T) {
	child, out, err := quitChild(t)
	if !child {
		if err != nil || !strings.Contains(out, "quit child: asked") || strings.Contains(out, "quit child: left the loop") {
			t.Errorf("%v\n%s", err, out)
		}
		return
	}
	quitGrace = 300 * time.Millisecond
	quitApp(t, func(a *App) {
		a.SetKeepRunning(true)
		pump(a, 300*time.Millisecond)
		if !sendQuit(t) {
			return
		}
		pollQuit(t, a)
		fmt.Println("quit child: asked")
		// Longer than the parent waits: only the grace time's timer
		// ends this poll soon enough.
		for end := time.Now().Add(time.Minute); time.Now().Before(end); {
			for range a.PollTimeout(time.Minute) {
			}
		}
		fmt.Println("quit child: left the loop")
	})
}

// TestQuitAnsweredE2E: an app that opens a window after the QuitEvent,
// to ask the user, is not ended, also once that window has closed.
func TestQuitAnsweredE2E(t *testing.T) {
	child, out, err := quitChild(t)
	if !child {
		if err != nil || !strings.Contains(out, "quit child: done") {
			t.Errorf("%v\n%s", err, out)
		}
		return
	}
	quitGrace = 300 * time.Millisecond
	quitApp(t, func(a *App) {
		a.SetKeepRunning(true)
		pump(a, 300*time.Millisecond)
		if !sendQuit(t) {
			return
		}
		pollQuit(t, a)
		w, err := a.NewWindow(Options{Title: "radui quit e2e", Width: 200, Height: 120})
		if err != nil {
			t.Error(err)
			return
		}
		pump(a, time.Second)
		w.Close()
		pump(a, 600*time.Millisecond)
		fmt.Println("quit child: done")
	})
}

// TestQuitHiddenE2E: an app that hides its window on the CloseEvent, as
// one with a tray icon does, and ignores the QuitEvent is ended too.
func TestQuitHiddenE2E(t *testing.T) {
	child, out, err := quitChild(t)
	if !child {
		if err != nil || !strings.Contains(out, "quit child: hidden") || strings.Contains(out, "quit child: left the loop") {
			t.Errorf("%v\n%s", err, out)
		}
		return
	}
	quitGrace = 300 * time.Millisecond
	quitApp(t, func(a *App) {
		a.SetKeepRunning(true)
		w, err := a.NewWindow(Options{Title: "radui quit e2e", Width: 200, Height: 120})
		if err != nil {
			t.Error(err)
			return
		}
		pump(a, 300*time.Millisecond)
		if !sendQuit(t) {
			return
		}
		pollQuit(t, a)
		w.Hide()
		fmt.Println("quit child: hidden")
		pump(a, 5*time.Second)
		fmt.Println("quit child: left the loop")
	})
}

// TestQuitAfterCloseE2E: once the App is closed the event ends the
// process again, as AppKit's own handler does.
func TestQuitAfterCloseE2E(t *testing.T) {
	child, out, err := quitChild(t)
	if !child {
		if err != nil || !strings.Contains(out, "quit child: closed") || strings.Contains(out, "quit child: still here") {
			t.Errorf("%v\n%s", err, out)
		}
		return
	}
	quitApp(t, func(a *App) {
		pump(a, 300*time.Millisecond)
		a.Close()
		fmt.Println("quit child: closed")
		if !sendQuit(t) {
			return
		}
		// Apple events are handled by NSApp's event loop.
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		app := darwin.Class("NSApplication").Send("sharedApplication")
		until := darwin.Class("NSDate").Send("dateWithTimeIntervalSinceNow:", 2.0)
		app.Send("nextEventMatchingMask:untilDate:inMode:dequeue:",
			^uintptr(0), until, darwin.String("kCFRunLoopDefaultMode"), true)
		fmt.Println("quit child: still here")
	})
}
