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
