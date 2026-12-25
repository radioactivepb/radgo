package a11y_test

import (
	"context"
	"os"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/platform/darwin"
	"git.radon.win/radon/radgo/radui/window"
)

type activeEvent struct {
	who int
	on  bool
}

func (activeEvent) Target() *window.Window { return nil }

// OnActive is called while the app waits for events and asks the adapter
// nothing, when macOS says that VoiceOver or Switch Control started or
// stopped (#550). The test stands in for the system: it changes what the
// adapters read and sends the workspace's key-value notifications, from
// another thread, as the app's loop waits.
func TestOnActiveWhileIdleE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	t.Setenv("RADUI_A11Y", "")
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		var running atomic.Bool
		open := func(who int) *a11y.Adapter {
			ad, err := a11y.Open(context.Background(), &a11y.Options{
				Native:   func(uint32) uintptr { return 0 },
				OnActive: func(on bool) { app.Post(activeEvent{who, on}) },
			})
			if err != nil {
				t.Error(err)
				return nil
			}
			a11y.SetRunning(ad, running.Load)
			return ad
		}
		change := func(key string, on bool) {
			go func() {
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
				time.Sleep(200 * time.Millisecond) // the app is waiting by now
				pool := darwin.PoolPush()
				defer darwin.PoolPop(pool)
				ws := darwin.Class("NSWorkspace").Send("sharedWorkspace")
				ws.Send("willChangeValueForKey:", darwin.String(key))
				running.Store(on)
				ws.Send("didChangeValueForKey:", darwin.String(key))
			}()
		}
		// heard waits for events from want adapters and returns them.
		heard := func(want int) (got []activeEvent) {
			for end := time.Now().Add(5 * time.Second); len(got) < want && time.Now().Before(end); {
				for e := range app.PollTimeout(time.Until(end)) {
					if a, ok := e.(activeEvent); ok {
						got = append(got, a)
					}
				}
			}
			slices.SortFunc(got, func(a, b activeEvent) int { return a.who - b.who })
			return got
		}
		check := func(what string, want ...activeEvent) {
			t.Helper()
			if got := heard(len(want)); !slices.Equal(got, want) {
				t.Errorf("%s: OnActive calls %v, want %v", what, got, want)
			}
		}

		// Closed before its first poll: nothing is observed or called.
		if ad := open(0); ad != nil {
			ad.Close()
		}
		one, two := open(1), open(2)
		if one == nil || two == nil {
			return
		}
		defer two.Close()
		pump(app, 200*time.Millisecond) // the first poll starts observing
		change("voiceOverEnabled", true)
		check("VoiceOver starts", activeEvent{1, true}, activeEvent{2, true})
		change("voiceOverEnabled", false)
		check("VoiceOver stops", activeEvent{1, false}, activeEvent{2, false})
		one.Close()
		change("switchControlEnabled", true)
		check("Switch Control starts, one adapter closed", activeEvent{2, true})
	})
}

// An adapter opened on another goroutine while VoiceOver runs hears of it
// at the first poll.
func TestOnActiveAtFirstPollE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	t.Setenv("RADUI_A11Y", "1")
	var calls atomic.Int32
	ad, err := a11y.Open(context.Background(), &a11y.Options{
		Native:   func(uint32) uintptr { return 0 },
		OnActive: func(on bool) { calls.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		defer ad.Close()
		pump(app, 300*time.Millisecond)
		if n := calls.Load(); n != 1 {
			t.Errorf("OnActive was called %d times, want once", n)
		}
	})
}
