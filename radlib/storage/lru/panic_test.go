package lru

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"
	"time"
)

// waitWaiters waits until n callers wait on key's load.
func waitWaiters[K comparable, V any](t *testing.T, c *Cache[K, V], key K, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		c.mu.Lock()
		f := c.flights[key]
		got := f != nil && f.waiters == n
		c.mu.Unlock()
		if got {
			return
		}
	}
	t.Fatalf("%d waiters never joined", n)
}

// Review 1: a panic in load used to end the program on the load's
// goroutine. Now the starting caller panics with a *PanicError, the
// other waiters get it as their error, nothing is stored, and the key
// loads again afterwards.
func TestGetOrLoadPanic(t *testing.T) {
	c := New[string, int](10, nil)
	release := make(chan struct{})
	boom := errors.New("boom")
	load := func(context.Context, string) (int, error) {
		<-release
		panic(boom)
	}
	starter := make(chan any, 1)
	go func() {
		defer func() { starter <- recover() }()
		c.GetOrLoad(context.Background(), "k", load)
	}()
	waitWaiters(t, c, "k", 1)
	const others = 5
	errs := make(chan error, others)
	var wg sync.WaitGroup
	for range others {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := c.GetOrLoad(context.Background(), "k", load)
			errs <- err
		}()
	}
	waitWaiters(t, c, "k", 1+others)
	close(release)
	wg.Wait()
	close(errs)

	r := <-starter
	pe, ok := r.(*PanicError)
	if !ok {
		t.Fatalf("starting caller recovered %T %v, want *PanicError", r, r)
	}
	if pe.Value != boom || len(pe.Stack) == 0 || !errors.Is(pe, boom) {
		t.Errorf("PanicError %v, stack %d bytes", pe.Value, len(pe.Stack))
	}
	for err := range errs {
		var got *PanicError
		if !errors.As(err, &got) || got != pe {
			t.Errorf("waiter error %v, want the *PanicError", err)
		}
	}
	if _, ok := c.Get("k"); ok {
		t.Error("value stored after a panic")
	}
	v, err := c.GetOrLoad(context.Background(), "k", func(context.Context, string) (int, error) { return 3, nil })
	if v != 3 || err != nil {
		t.Errorf("after the panic: %d, %v", v, err)
	}
}

// A starting caller that stopped waiting does not panic later, and the
// remaining waiters still get the error.
func TestGetOrLoadPanicStarterGone(t *testing.T) {
	c := New[int, int](10, nil)
	release := make(chan struct{})
	load := func(context.Context, int) (int, error) {
		<-release
		panic("late")
	}
	ctx, cancel := context.WithCancel(context.Background())
	starterDone := make(chan error, 1)
	go func() {
		_, err := c.GetOrLoad(ctx, 1, load)
		starterDone <- err
	}()
	waitWaiters(t, c, 1, 1)
	waiter := make(chan error, 1)
	go func() {
		_, err := c.GetOrLoad(context.Background(), 1, load)
		waiter <- err
	}()
	waitWaiters(t, c, 1, 2)
	cancel()
	if err := <-starterDone; !errors.Is(err, context.Canceled) {
		t.Errorf("starter: %v", err)
	}
	close(release)
	var pe *PanicError
	if err := <-waiter; !errors.As(err, &pe) || pe.Value != "late" {
		t.Errorf("waiter: %v", err)
	}
}

// A load that calls runtime.Goexit releases its waiters with
// ErrLoadExited.
func TestGetOrLoadGoexit(t *testing.T) {
	c := New[int, int](10, nil)
	_, err := c.GetOrLoad(context.Background(), 1, func(context.Context, int) (int, error) {
		runtime.Goexit()
		return 0, nil
	})
	if !errors.Is(err, ErrLoadExited) {
		t.Errorf("err %v", err)
	}
	if _, ok := c.Get(1); ok {
		t.Error("value stored")
	}
}

// A panic in Cost, in Now or for a key that cannot be hashed does not leave
// the cache locked: whoever recovers, as net/http does, goes on using it.
func TestPanicLeavesCacheUsable(t *testing.T) {
	type cache = Cache[any, int]
	ctx := context.Background()
	load := func(context.Context, any) (int, error) { return 1, nil }
	slice := []byte("a slice")
	calls := map[string]func(c *cache, bad *bool){
		"Cost in Add":    func(c *cache, bad *bool) { *bad = true; c.Add("new", 1) },
		"Cost, replaced": func(c *cache, bad *bool) { *bad = true; c.Add("k", 2) },
		"Now in AddTTL":  func(c *cache, bad *bool) { *bad = true; c.AddTTL("new", 1, time.Hour) },
		"key of Get":     func(c *cache, _ *bool) { c.Get(slice) },
		"key of Peek":    func(c *cache, _ *bool) { c.Peek(slice) },
		"of Contains":    func(c *cache, _ *bool) { c.Contains(slice) },
		"of Add":         func(c *cache, _ *bool) { c.Add(slice, 1) },
		"of AddTTL":      func(c *cache, _ *bool) { c.AddTTL(slice, 1, time.Hour) },
		"of Remove":      func(c *cache, _ *bool) { c.Remove(slice) },
		"of GetOrLoad":   func(c *cache, _ *bool) { c.GetOrLoad(ctx, slice, load) },
	}
	for name, call := range calls {
		var bad bool
		cost := func(any, int) int64 {
			if bad && name != "Now in AddTTL" {
				panic("Cost")
			}
			return 1
		}
		now := func() time.Time {
			if bad {
				panic("Now")
			}
			return time.Unix(1, 0)
		}
		c := New(10, &Options[any, int]{MaxCost: 10, Cost: cost, Now: now})
		c.Add("k", 1)
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			call(c, &bad)
		}()
		bad = false
		if !c.mu.TryLock() {
			t.Errorf("%s: left the cache locked", name)
			continue
		}
		c.mu.Unlock()
		if v, ok := c.Get("k"); !ok || v != 1 || c.Len() != 1 || c.Cost() != 1 {
			t.Errorf("%s: then k is %d, %v; %d entries, cost %d", name, v, ok, c.Len(), c.Cost())
		}
		if v, err := c.GetOrLoad(ctx, "new", load); v != 1 || err != nil || c.Len() != 2 {
			t.Errorf("%s: then GetOrLoad gives %d, %v; %d entries", name, v, err, c.Len())
		}
	}
}

// Cost may end the load's goroutine, as t.FailNow does.
func TestGetOrLoadCostGoexit(t *testing.T) {
	c := New(10, &Options[int, int]{MaxCost: 10, Cost: func(k, _ int) int64 {
		if k == 1 {
			runtime.Goexit()
		}
		return 1
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, err := c.GetOrLoad(ctx, 1, func(context.Context, int) (int, error) { return 5, nil })
	if v != 5 || err != nil {
		t.Errorf("GetOrLoad = %d, %v", v, err)
	}
	if !c.Add(2, 2) || c.Len() != 1 {
		t.Error("the cache is not usable")
	}
}
