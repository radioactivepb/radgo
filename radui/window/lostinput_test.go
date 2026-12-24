package window

import (
	"testing"

	"git.radon.win/radon/radgo/radui/internal/lostkey"
)

func TestLoseKeys(t *testing.T) {
	a := &App{queue: []Event{
		KeyEvent{Key: KeyA}, // the user's, still queued
		KeyEvent{Key: KeySpace},
		TextEvent{Text: "x"},
		KeyEvent{Key: KeyB, Pressed: true},
	}}
	a.loseKeys(1)
	for i, want := range []bool{false, true, false, false} {
		if got := lostkey.Is(a.queue[i]); got != want {
			t.Errorf("%+v: made up %v, want %v", a.queue[i], got, want)
		}
	}
}
