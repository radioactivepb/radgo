package widget

import (
	"testing"
	"time"
)

func TestSearchFieldMovesBetweenRoots(t *testing.T) {
	var calls int
	s := NewSearchField("", func(string) { calls++ })
	s.Delay = time.Millisecond
	r, _ := newTestRoot(t, 300, 60, s)
	advance := codeClock(r)
	s.SetText("kv")
	r.SetContent(NewLabel("other"))
	advance(2 * time.Millisecond)
	if calls != 0 {
		t.Errorf("old root delivered %d searches after removal", calls)
	}
	next, _ := newTestRoot(t, 300, 60, NewLabel(""))
	tick := codeClock(next)
	next.SetContent(s)
	tick(2 * time.Millisecond)
	if calls != 1 {
		t.Errorf("got %d callbacks for one search", calls)
	}
}
