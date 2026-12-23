package cron

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// cronFakeClock is a Clock that moves only when Advance is called.
type cronFakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters map[*cronWaiter]bool
	sleeps  int           // Sleep calls so far
	changed chan struct{} // closed and replaced on every Sleep call
}

type cronWaiter struct {
	until time.Time
	ch    chan struct{}
}

func newCronFakeClock(now time.Time) *cronFakeClock {
	return &cronFakeClock{now: now, waiters: map[*cronWaiter]bool{}, changed: make(chan struct{})}
}

func (c *cronFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *cronFakeClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	if d <= 0 {
		c.mu.Unlock()
		return ctx.Err()
	}
	w := &cronWaiter{until: c.now.Add(d), ch: make(chan struct{})}
	c.waiters[w] = true
	c.sleeps++
	close(c.changed)
	c.changed = make(chan struct{})
	c.mu.Unlock()
	select {
	case <-w.ch:
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.waiters, w)
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *cronFakeClock) sleepCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sleeps
}

// waitSleeps waits until Sleep has been called at least n times.
func (c *cronFakeClock) waitSleeps(t *testing.T, n int) {
	t.Helper()
	for {
		c.mu.Lock()
		if c.sleeps >= n {
			c.mu.Unlock()
			return
		}
		ch := c.changed
		c.mu.Unlock()
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Fatalf("scheduler did not sleep again (sleeps %d, want %d)", c.sleepCount(), n)
		}
	}
}

// step moves the clock by d and waits until the scheduler has handled
// the new time and gone back to sleep.
func (c *cronFakeClock) step(t *testing.T, d time.Duration) {
	t.Helper()
	n := c.sleepCount()
	c.mu.Lock()
	c.now = c.now.Add(d)
	for w := range c.waiters {
		if !w.until.After(c.now) {
			close(w.ch)
			delete(c.waiters, w)
		}
	}
	c.mu.Unlock()
	c.waitSleeps(t, n+1)
}

// cronStart runs s in the background and returns a function that stops
// it and returns Run's error.
func cronStart(t *testing.T, s *Scheduler, clk *cronFakeClock) func() error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	n := clk.sleepCount()
	go func() { done <- s.Run(ctx) }()
	clk.waitSleeps(t, n+1)
	return func() error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("Run did not return")
			return nil
		}
	}
}

func cronRecv(t *testing.T, ch <-chan time.Time) time.Time {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("job did not run")
		return time.Time{}
	}
}

// cronIdle waits until no run of any job is in progress. OnError is
// called on the run's goroutine before the run ends, so a test that
// moves the clock as soon as OnError has reported must wait for this, or
// the next run can find the last one still going and be dropped by
// OverlapSkip (#52).
func cronIdle(t *testing.T, s *Scheduler) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		busy := false
		for _, e := range s.Entries() {
			busy = busy || e.Running > 0
		}
		if !busy {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a run did not end")
		}
		time.Sleep(time.Millisecond)
	}
}

func cronNone(t *testing.T, ch <-chan time.Time) {
	t.Helper()
	select {
	case v := <-ch:
		t.Fatalf("unexpected run for %s", v)
	default:
	}
}

var cronT0 = time.Date(2026, 12, 18, 10, 0, 30, 0, time.UTC)

func cronAt(h, m int) time.Time { return time.Date(2026, 12, 18, h, m, 0, 0, time.UTC) }

func TestSchedulerRuns(t *testing.T) {
	clk := newCronFakeClock(cronT0)
	s := New(&Options{Clock: clk})
	runs := make(chan time.Time, 10)
	err := s.Add("tick", cronParse(t, "*/5 * * * *", time.UTC), func(ctx context.Context, at time.Time) error {
		runs <- at
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	stop := cronStart(t, s, clk)
	if e := s.Entries(); len(e) != 1 || !e[0].Next.Equal(cronAt(10, 5)) {
		t.Fatalf("Entries = %+v", e)
	}
	clk.step(t, 4*time.Minute) // 10:04:30
	cronNone(t, runs)
	clk.step(t, 30*time.Second) // 10:05:00
	if got := cronRecv(t, runs); !got.Equal(cronAt(10, 5)) {
		t.Errorf("run at %s, want 10:05", got)
	}
	cronIdle(t, s)
	clk.step(t, 5*time.Minute)
	if got := cronRecv(t, runs); !got.Equal(cronAt(10, 10)) {
		t.Errorf("run at %s, want 10:10", got)
	}
	if e := s.Entries(); !e[0].Last.Equal(cronAt(10, 10)) || !e[0].Next.Equal(cronAt(10, 15)) {
		t.Errorf("Entries = %+v", e)
	}
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Errorf("Run = %v, want context.Canceled", err)
	}
}

func TestSchedulerOverlap(t *testing.T) {
	for _, c := range []struct {
		name    string
		overlap Overlap
		want    int // runs of the job's second and third due times
		skips   int
	}{
		{"skip", OverlapSkip, 0, 2},
		{"queue", OverlapQueue, 1, 1},
		{"allow", OverlapAllow, 2, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			clk := newCronFakeClock(cronT0)
			var mu sync.Mutex
			var skipped []time.Time
			s := New(&Options{Clock: clk, OnSkip: func(name string, at time.Time) {
				mu.Lock()
				skipped = append(skipped, at)
				mu.Unlock()
			}})
			started := make(chan time.Time, 10)
			release := make(chan struct{})
			first := true
			s.Add("slow", cronParse(t, "* * * * *", time.UTC), func(ctx context.Context, at time.Time) error {
				started <- at
				mu.Lock()
				wait := first
				first = false
				mu.Unlock()
				if wait {
					<-release
				}
				return nil
			}, &JobOptions{Overlap: c.overlap})
			stop := cronStart(t, s, clk)
			clk.step(t, 30*time.Second) // 10:01
			cronRecv(t, started)
			clk.step(t, time.Minute) // 10:02, first run still going
			clk.step(t, time.Minute) // 10:03
			if c.overlap == OverlapAllow {
				cronRecv(t, started)
				cronRecv(t, started)
			}
			if e := s.Entries(); c.overlap != OverlapAllow && e[0].Running != 1 {
				t.Errorf("Running = %d, want 1", e[0].Running)
			}
			close(release)
			if c.overlap == OverlapQueue {
				if got := cronRecv(t, started); !got.Equal(cronAt(10, 2)) {
					t.Errorf("queued run for %s, want 10:02", got)
				}
			}
			stop()
			cronNone(t, started)
			mu.Lock()
			defer mu.Unlock()
			if len(skipped) != c.skips {
				t.Errorf("skipped %v, want %d", skipped, c.skips)
			}
		})
	}
}

func TestSchedulerCatchUp(t *testing.T) {
	for _, c := range []struct {
		name    string
		policy  CatchUp
		want    []time.Time
		skipped int
	}{
		{"once", CatchUpOnce, []time.Time{cronAt(15, 0)}, 0},
		{"skip", CatchUpSkip, nil, 1},
		{"all", CatchUpAll, []time.Time{cronAt(11, 0), cronAt(12, 0), cronAt(13, 0), cronAt(14, 0), cronAt(15, 0)}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			clk := newCronFakeClock(cronT0)
			skips := make(chan time.Time, 10)
			s := New(&Options{Clock: clk, OnSkip: func(_ string, at time.Time) { skips <- at }})
			runs := make(chan time.Time, 10)
			s.Add("hourly", cronParse(t, "@hourly", time.UTC), func(ctx context.Context, at time.Time) error {
				runs <- at
				return nil
			}, &JobOptions{CatchUp: c.policy})
			stop := cronStart(t, s, clk)
			// The machine sleeps from 10:00:30 to 15:20:30.
			clk.step(t, 5*time.Hour+20*time.Minute)
			for _, w := range c.want {
				if got := cronRecv(t, runs); !got.Equal(w) {
					t.Errorf("run for %s, want %s", got, w)
				}
			}
			stop()
			cronNone(t, runs)
			if len(skips) != c.skipped {
				t.Errorf("%d skips, want %d", len(skips), c.skipped)
			}
			if e := s.Entries(); !e[0].Next.Equal(cronAt(16, 0)) {
				t.Errorf("Next = %s, want 16:00", e[0].Next)
			}
		})
	}
}

func TestSchedulerCatchUpSkipWithinGrace(t *testing.T) {
	clk := newCronFakeClock(cronT0)
	s := New(&Options{Clock: clk})
	runs := make(chan time.Time, 10)
	s.Add("hourly", cronParse(t, "@hourly", time.UTC), func(ctx context.Context, at time.Time) error {
		runs <- at
		return nil
	}, &JobOptions{CatchUp: CatchUpSkip, Grace: 10 * time.Minute})
	stop := cronStart(t, s, clk)
	clk.step(t, 59*time.Minute+30*time.Second+5*time.Minute) // 11:05, late but within grace
	if got := cronRecv(t, runs); !got.Equal(cronAt(11, 0)) {
		t.Errorf("run for %s, want 11:00", got)
	}
	stop()
}

func TestSchedulerCatchUpAllLimit(t *testing.T) {
	clk := newCronFakeClock(cronT0)
	s := New(&Options{Clock: clk})
	runs := make(chan time.Time, 10)
	s.Add("m", cronParse(t, "* * * * *", time.UTC), func(ctx context.Context, at time.Time) error {
		runs <- at
		return nil
	}, &JobOptions{CatchUp: CatchUpAll, MaxCatchUp: 3})
	stop := cronStart(t, s, clk)
	clk.step(t, 10*time.Minute) // 10:10:30: ten missed, the last three kept
	for _, w := range []time.Time{cronAt(10, 8), cronAt(10, 9), cronAt(10, 10)} {
		if got := cronRecv(t, runs); !got.Equal(w) {
			t.Errorf("run for %s, want %s", got, w)
		}
	}
	stop()
	cronNone(t, runs)
}

func TestSchedulerLast(t *testing.T) {
	// The app last ran its daily job three days ago; it runs once at
	// start for today's midnight, then waits for tomorrow.
	clk := newCronFakeClock(cronT0)
	s := New(&Options{Clock: clk})
	runs := make(chan time.Time, 10)
	last := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	s.Add("backup", cronParse(t, "@daily", time.UTC), func(ctx context.Context, at time.Time) error {
		runs <- at
		return nil
	}, &JobOptions{Last: last})
	if e := s.Entries(); !e[0].Last.Equal(last) || !e[0].Next.Equal(last.AddDate(0, 0, 1)) {
		t.Fatalf("Entries = %+v", e)
	}
	stop := cronStart(t, s, clk)
	if got := cronRecv(t, runs); !got.Equal(time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("catch-up run for %s", got)
	}
	stop()
	cronNone(t, runs)
	if e := s.Entries(); !e[0].Next.Equal(time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("Next = %s", e[0].Next)
	}
}

func TestSchedulerDST(t *testing.T) {
	// A 02:30 job in New York on the night the clock skips 02:00-03:00
	// runs at 03:00 EDT; the scheduler never sees a wall clock, only
	// instants.
	ny := cronLoc(t, "America/New_York")
	clk := newCronFakeClock(time.Date(2026, 3, 8, 1, 0, 0, 0, ny))
	s := New(&Options{Clock: clk})
	runs := make(chan time.Time, 10)
	s.Add("nightly", cronParse(t, "30 2 * * *", ny), func(ctx context.Context, at time.Time) error {
		runs <- at
		return nil
	}, nil)
	stop := cronStart(t, s, clk)
	clk.step(t, 59*time.Minute) // 01:59 EST
	cronNone(t, runs)
	clk.step(t, time.Minute) // 03:00 EDT
	if got := cronRecv(t, runs); !got.Equal(time.Date(2026, 3, 8, 7, 0, 0, 0, time.UTC)) {
		t.Errorf("run for %s", got)
	}
	stop()
}

func TestSchedulerError(t *testing.T) {
	clk := newCronFakeClock(cronT0)
	errs := make(chan error, 10)
	s := New(&Options{Clock: clk, OnError: func(name string, at time.Time, err error) {
		if name != "bad" || !at.Equal(cronAt(10, 1)) {
			t.Errorf("OnError(%q, %s)", name, at)
		}
		errs <- err
	}})
	boom := errors.New("boom")
	s.Add("bad", cronParse(t, "* * * * *", time.UTC), func(ctx context.Context, at time.Time) error {
		return boom
	}, nil)
	stop := cronStart(t, s, clk)
	clk.step(t, 30*time.Second)
	select {
	case err := <-errs:
		if !errors.Is(err, boom) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no error")
	}
	stop()
}

func TestSchedulerPanic(t *testing.T) {
	clk := newCronFakeClock(cronT0)
	errs := make(chan error, 10)
	s := New(&Options{Clock: clk, OnError: func(_ string, _ time.Time, err error) { errs <- err }})
	runs := make(chan time.Time, 10)
	s.Add("p", cronParse(t, "* * * * *", time.UTC), func(ctx context.Context, at time.Time) error {
		runs <- at
		if at.Minute() == 1 {
			panic("oops")
		}
		return nil
	}, nil)
	stop := cronStart(t, s, clk)
	clk.step(t, 30*time.Second)
	cronRecv(t, runs)
	select {
	case err := <-errs:
		var pe *PanicError
		if !errors.As(err, &pe) || pe.Value != "oops" || len(pe.Stack) == 0 {
			t.Errorf("err = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no error")
	}
	cronIdle(t, s)
	clk.step(t, time.Minute) // the scheduler is still running jobs
	if got := cronRecv(t, runs); !got.Equal(cronAt(10, 2)) {
		t.Errorf("run for %s", got)
	}
	stop()
}

func TestSchedulerRemoveAndShutdown(t *testing.T) {
	clk := newCronFakeClock(cronT0)
	s := New(&Options{Clock: clk})
	started := make(chan time.Time, 10)
	cancelled := make(chan struct{}, 10)
	job := func(ctx context.Context, at time.Time) error {
		started <- at
		<-ctx.Done()
		cancelled <- struct{}{}
		return ctx.Err()
	}
	s.Add("a", cronParse(t, "* * * * *", time.UTC), job, nil)
	s.Add("b", cronParse(t, "* * * * *", time.UTC), job, nil)
	if err := s.Add("a", cronParse(t, "@daily", time.UTC), job, nil); !errors.Is(err, ErrExists) {
		t.Errorf("duplicate Add = %v, want ErrExists", err)
	}
	stop := cronStart(t, s, clk)
	if err := s.Run(context.Background()); !errors.Is(err, ErrRunning) {
		t.Errorf("second Run = %v, want ErrRunning", err)
	}
	clk.step(t, 30*time.Second)
	cronRecv(t, started)
	cronRecv(t, started)
	if !s.Remove("a") {
		t.Error("Remove(a) = false")
	}
	if s.Remove("a") {
		t.Error("second Remove(a) = true")
	}
	select {
	case <-cancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("removed job's context not cancelled")
	}
	if e := s.Entries(); len(e) != 1 || e[0].Name != "b" {
		t.Errorf("Entries = %+v", e)
	}
	// Run cancels b and waits for it before returning.
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Errorf("Run = %v", err)
	}
	select {
	case <-cancelled:
	default:
		t.Error("Run returned before the job did")
	}
	if e := s.Entries(); e[0].Running != 0 {
		t.Errorf("Running = %d after Run", e[0].Running)
	}
}

func TestSchedulerAddWhileRunning(t *testing.T) {
	clk := newCronFakeClock(cronT0)
	s := New(&Options{Clock: clk})
	stop := cronStart(t, s, clk)
	runs := make(chan time.Time, 10)
	n := clk.sleepCount()
	s.Add("late", cronParse(t, "*/10 * * * * *", time.UTC), func(ctx context.Context, at time.Time) error {
		runs <- at
		return nil
	}, nil)
	clk.waitSleeps(t, n+1) // Add woke the scheduler, which now waits for 10:00:40
	clk.step(t, 10*time.Second)
	if got := cronRecv(t, runs); !got.Equal(cronT0.Add(10 * time.Second)) {
		t.Errorf("run for %s", got)
	}
	stop()
}

// Missed runs found while a run is going follow Overlap as a batch, and
// the queue never holds more than MaxCatchUp.
func TestSchedulerCatchUpAllOverlap(t *testing.T) {
	for _, c := range []struct {
		name    string
		overlap Overlap
		want    []time.Time // runs after the first one returns
		skips   int
	}{
		// 10:02 is due while 10:01 runs, then 10:09-10:11 are missed.
		{"skip", OverlapSkip, nil, 4},
		// 10:02 waits; of 10:09-10:11 only two fit under MaxCatchUp 3.
		{"queue", OverlapQueue, []time.Time{cronAt(10, 2), cronAt(10, 9), cronAt(10, 10)}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			clk := newCronFakeClock(cronT0)
			var mu sync.Mutex
			skips := 0
			s := New(&Options{Clock: clk, OnSkip: func(string, time.Time) {
				mu.Lock()
				skips++
				mu.Unlock()
			}})
			started := make(chan time.Time, 10)
			release := make(chan struct{})
			s.Add("m", cronParse(t, "* * * * *", time.UTC), func(ctx context.Context, at time.Time) error {
				started <- at
				if at.Equal(cronAt(10, 1)) {
					<-release
				}
				return nil
			}, &JobOptions{CatchUp: CatchUpAll, MaxCatchUp: 3, Overlap: c.overlap})
			stop := cronStart(t, s, clk)
			clk.step(t, 30*time.Second) // 10:01
			cronRecv(t, started)
			clk.step(t, time.Minute)   // 10:02, 10:01 still going
			clk.step(t, 9*time.Minute) // 10:11, 10:03-10:11 missed
			cronNone(t, started)
			close(release)
			for _, w := range c.want {
				if got := cronRecv(t, started); !got.Equal(w) {
					t.Errorf("run for %s, want %s", got, w)
				}
			}
			stop()
			cronNone(t, started)
			mu.Lock()
			defer mu.Unlock()
			if skips != c.skips {
				t.Errorf("%d skips, want %d", skips, c.skips)
			}
		})
	}
}

// A queued run does not start once the scheduler is shutting down or the
// job has been removed.
func TestSchedulerQueueDroppedOnStop(t *testing.T) {
	for _, remove := range []bool{false, true} {
		clk := newCronFakeClock(cronT0)
		s := New(&Options{Clock: clk})
		started := make(chan time.Time, 10)
		s.Add("m", cronParse(t, "* * * * *", time.UTC), func(ctx context.Context, at time.Time) error {
			started <- at
			<-ctx.Done()
			return nil
		}, &JobOptions{Overlap: OverlapQueue})
		stop := cronStart(t, s, clk)
		clk.step(t, 30*time.Second) // 10:01
		cronRecv(t, started)
		clk.step(t, time.Minute) // 10:02 queued
		if remove {
			s.Remove("m")
		}
		stop()
		cronNone(t, started)
	}
}
