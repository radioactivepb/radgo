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
