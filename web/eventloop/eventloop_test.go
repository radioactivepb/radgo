package eventloop

import (
	"testing"
	"time"
)

func TestTaskSourceString(t *testing.T) {
	for s := TaskSource(1); s < numSources; s++ {
		if !s.Valid() || sourceNames[s] == "" {
			t.Errorf("source %d has no name", s)
		}
	}
	if TaskSource(0).Valid() || numSources.Valid() {
		t.Error("invalid sources reported valid")
	}
	if got := SourceDOMManipulation.String(); got != "DOM manipulation" {
		t.Errorf("String = %q", got)
	}
	if len(DefaultOrder) != int(numSources)-1 {
		t.Errorf("DefaultOrder has %d sources, want %d", len(DefaultOrder), numSources-1)
	}
}

func TestPriorityPolicy(t *testing.T) {
	var p PriorityPolicy
	qs := []QueueState{
		{Source: SourceNetworking, Runnable: 1},
		{Source: SourceTimer, Runnable: 1},
		{Source: SourceIdle, Runnable: 1, Wait: time.Second},
	}
	if got := qs[p.Pick(qs)].Source; got != SourceNetworking {
		t.Errorf("picked %v, want networking", got)
	}
	qs[1].Wait = 200 * time.Millisecond
	if got := qs[p.Pick(qs)].Source; got != SourceTimer {
		t.Errorf("starved queue: picked %v, want timer", got)
	}
	p.MaxWait = -1
	if got := qs[p.Pick(qs)].Source; got != SourceNetworking {
		t.Errorf("guard off: picked %v, want networking", got)
	}
	qs = append(qs, QueueState{Source: SourceUserInteraction, Runnable: 1})
	if got := qs[p.Pick(qs)].Source; got != SourceUserInteraction {
		t.Errorf("picked %v, want user interaction", got)
	}
}

func TestVirtualClockOrder(t *testing.T) {
	c := NewVirtualClock(time.Unix(0, 0))
	var got []int
	c.AfterFunc(10*time.Millisecond, func() { got = append(got, 2) })
	c.AfterFunc(5*time.Millisecond, func() {
		got = append(got, 1)
		c.AfterFunc(5*time.Millisecond, func() { got = append(got, 3) }) // same deadline, later
	})
	stop := c.AfterFunc(7*time.Millisecond, func() { got = append(got, 99) })
	if !stop() || stop() {
		t.Error("stop should succeed once")
	}
	c.Advance(20 * time.Millisecond)
	if len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Errorf("order = %v, want [1 2 3]", got)
	}
	if want := time.Unix(0, 0).Add(20 * time.Millisecond); !c.Now().Equal(want) {
		t.Errorf("Now = %v, want %v", c.Now(), want)
	}
	if _, ok := c.Next(); ok {
		t.Error("Next reports a pending callback")
	}
}

func TestOwnerCheck(t *testing.T) {
	ownerCheck(true, goroutineID(), "Step") // same goroutine: no panic
	done := make(chan any)
	owner := goroutineID()
	go func() {
		defer func() { done <- recover() }()
		ownerCheck(true, owner, "Step")
	}()
	if v := <-done; v == nil {
		t.Error("no panic from another goroutine")
	}
}
