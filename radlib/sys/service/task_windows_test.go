package service

import (
	"os"
	"testing"
	"time"
)

// TestWatchTaskEvents signals the events of this very process, as Stop and
// Reload do from another, and checks that the watching always ends.
func TestWatchTaskEvents(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	key := taskEventKey(append([]string{exe}, os.Args[1:]...))
	got := func(what string, c <-chan struct{}) {
		t.Helper()
		select {
		case <-c:
		case <-time.After(10 * time.Second):
			t.Fatalf("no %s request arrived", what)
		}
	}
	finish := func(done func()) {
		t.Helper()
		ended := make(chan struct{})
		go func() { done(); close(ended) }()
		got("end of done", ended)
		if eventExists(stopEventName(key)) {
			t.Error("the stop event outlived done")
		}
	}
	for _, reload := range []bool{false, true} {
		stop, reloads, done := watchTaskEvents(reload)
		if stop == nil {
			t.Fatal("no events")
		}
		if ok := signalEvent(reloadEventName(key)); ok != reload {
			t.Errorf("reload event exists: %v, want %v", ok, reload)
		}
		if reload {
			got("reload", reloads)
		}
		if !signalEvent(stopEventName(key)) {
			t.Fatal("no stop event")
		}
		got("stop", stop)
		// The events stay until done, for a second Stop or Reload.
		if !signalEvent(stopEventName(key)) || signalEvent(reloadEventName(key)) != reload {
			t.Error("the events went away before done")
		}
		finish(done)

		// A stop nobody takes, as after Ctrl+C or once main has returned.
		_, _, done = watchTaskEvents(reload)
		signalEvent(stopEventName(key))
		signalEvent(reloadEventName(key))
		time.Sleep(50 * time.Millisecond)
		finish(done)

		// No request at all.
		_, _, done = watchTaskEvents(reload)
		finish(done)
	}
}
