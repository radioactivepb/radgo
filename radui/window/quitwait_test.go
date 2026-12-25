package window

import (
	"testing"
	"time"
)

func TestQuitWait(t *testing.T) {
	now := time.Unix(1000, 0)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	var q quitWait
	if q.polled(now) || q.over(at(time.Hour), false) {
		t.Error("over with no quit asked")
	}
	q.ask()
	if q.over(at(time.Hour), false) {
		t.Error("over before the app has polled again")
	}
	if !q.polled(now) {
		t.Fatal("the app's next poll does not start the time")
	}
	if q.over(at(quitGrace-1), false) {
		t.Error("over before the grace time")
	}
	if q.ask(); q.polled(at(quitGrace / 2)) {
		t.Error("a second quit restarted the time")
	}
	if !q.over(at(quitGrace), false) {
		t.Error("not over at the grace time")
	}
	if q.over(at(time.Hour), false) {
		t.Error("over twice")
	}

	// A window that still shows is the app's answer, for good.
	q.ask()
	q.polled(now)
	if q.over(at(quitGrace), true) || q.over(at(time.Hour), false) {
		t.Error("over though a window showed at the grace time")
	}
	// So is one opened after the event, also when it has closed again.
	for _, polled := range []bool{false, true} {
		q.ask()
		if polled {
			q.polled(now)
		}
		q.opened()
		if q.polled(now) || q.over(at(time.Hour), false) {
			t.Error("over though a window was opened")
		}
	}
	if q.ask(); !q.polled(at(time.Hour)) || !q.over(at(time.Hour+quitGrace), false) {
		t.Error("a later quit is not waited for")
	}
}
