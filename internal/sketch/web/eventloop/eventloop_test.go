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
	if got := TaskSource(0).String(); got != "microtask" {
		t.Errorf("zero String = %q", got)
	}
}

func TestDefaultsAreCopies(t *testing.T) {
	h := DefaultHigh()
	h[0] = SourceIdle
	if DefaultHigh()[0] != SourceUserInteraction {
		t.Error("DefaultHigh returned shared state")
	}
}

func pick(p *PriorityPolicy, qs ...QueueState) TaskSource { return qs[p.Pick(qs)].Source }

func TestPriorityPolicy(t *testing.T) {
	var p PriorityPolicy
	ms := time.Millisecond
	// setTimeout(0) is not stuck behind a burst of network tasks.
	if got := pick(&p, QueueState{Source: SourceNetworking, Runnable: 100, Wait: 1 * ms},
		QueueState{Source: SourceTimer, Runnable: 1, Wait: 2 * ms}); got != SourceTimer {
		t.Errorf("oldest-first: picked %v, want timer", got)
	}
	// High beats normal unless the normal queue is starved.
	in := QueueState{Source: SourceUserInteraction, Runnable: 1}
	net := QueueState{Source: SourceNetworking, Runnable: 1, Wait: 50 * ms}
	if got := pick(&p, in, net); got != SourceUserInteraction {
		t.Errorf("picked %v, want user interaction", got)
	}
	net.Wait = 200 * ms
	if got := pick(&p, in, net); got != SourceNetworking {
		t.Errorf("starved: picked %v, want networking", got)
	}
	p.NoStarvationGuard = true
	if got := pick(&p, in, net); got != SourceUserInteraction {
		t.Errorf("guard off: picked %v, want user interaction", got)
	}
	// Idle only when nothing else; never via the guard.
	idle := QueueState{Source: SourceIdle, Runnable: 1, Wait: time.Hour}
	if got := pick(&PriorityPolicy{}, idle, QueueState{Source: SourceTimer, Runnable: 1}); got != SourceTimer {
		t.Errorf("picked %v, want timer over idle", got)
	}
	if got := pick(&PriorityPolicy{}, idle); got != SourceIdle {
		t.Errorf("picked %v, want idle", got)
	}
	// Rendering ranks after input.
	if got := pick(&PriorityPolicy{}, QueueState{Source: SourceRendering, Runnable: 1}, in); got != SourceUserInteraction {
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
	if c.Pending() != 2 {
		t.Errorf("Pending = %d after stop, want 2", c.Pending())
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

func TestVirtualClockConcurrent(t *testing.T) {
	c := NewVirtualClock(time.Unix(0, 0))
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			c.AfterFunc(time.Duration(i)*time.Microsecond, func() {})()
		}
		close(done)
	}()
	for i := 0; i < 100; i++ {
		c.Advance(time.Microsecond)
	}
	<-done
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

func TestParseGoroutineID(t *testing.T) {
	for _, bad := range []string{"", "goroutine", "goroutine x [running]", "goroutine 0 [running]", "thread 5 [running]", "goroutine  [running]"} {
		if _, ok := parseGoroutineID([]byte(bad)); ok {
			t.Errorf("parsed %q", bad)
		}
	}
	if id, ok := parseGoroutineID([]byte("goroutine 42 [running]:\n")); !ok || id != 42 {
		t.Errorf("got %d, %v", id, ok)
	}
}

func TestTurnFlag(t *testing.T) {
	var f turnFlag
	f.enter("Step")
	defer func() {
		if recover() == nil {
			t.Error("re-entry did not panic")
		}
		f.leave()
		f.enter("Run") // usable again after leave
		f.leave()
	}()
	f.enter("Step")
}

// TestVirtualClockNestedAdvance is the regression test for #272: an
// Advance called from a callback must not be undone by the outer one.
func TestVirtualClockNestedAdvance(t *testing.T) {
	t0 := time.Unix(1000, 0)
	c := NewVirtualClock(t0)
	c.AfterFunc(5*time.Second, func() { c.Advance(100 * time.Second) })
	c.Advance(10 * time.Second)
	if got := c.Now().Sub(t0); got != 105*time.Second {
		t.Fatalf("Now = t0+%v, want t0+105s", got)
	}
}
