package window

import (
	"errors"
	"testing"
)

func TestKeepRunningRunning(t *testing.T) {
	a := &App{}
	if a.Running() || a.KeepRunning() {
		t.Error("running with no window")
	}
	a.SetKeepRunning(true)
	if !a.Running() || !a.KeepRunning() {
		t.Error("not running with SetKeepRunning")
	}
	a.err = errors.New("lost")
	if a.Running() {
		t.Error("running after an error")
	}
	a.err, a.closed = nil, true
	if a.Running() {
		t.Error("running after Close")
	}
	if (ReopenEvent{}).Target() != nil || (QuitEvent{}).Target() != nil {
		t.Error("app events name a window")
	}
}

// TestKeepRunningWaits checks the condition the backends' waits share:
// with no window open the wait ends at once, unless SetKeepRunning is
// on, where returning at once would make a loop over Running spin.
func TestKeepRunningWaits(t *testing.T) {
	a := &App{}
	if !a.nothingToWaitFor() {
		t.Error("waits with no window and SetKeepRunning off")
	}
	a.SetKeepRunning(true)
	if a.nothingToWaitFor() {
		t.Error("wait ends at once with SetKeepRunning on: the loop would spin")
	}
	a.SetKeepRunning(false)
	a.windows = append(a.windows, &Window{})
	if a.nothingToWaitFor() {
		t.Error("wait ends at once with a window open")
	}
}
