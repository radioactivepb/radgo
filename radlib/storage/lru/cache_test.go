package lru

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestZeroValues(t *testing.T) {
	var c Cache[string, int]
	var rejected []string
	if c.Add("a", 1) || c.Len() != 0 || c.Cap() != 0 {
		t.Fatal("zero Cache holds something")
	}
	if c.Resize(2) != 0 || !c.Add("a", 1) || c.Len() != 1 {
		t.Fatal("zero Cache after Resize")
	}
	u := NewUnlocked[string, int](0, &Options[string, int]{OnEvict: func(k string, _ int, r Reason) {
		rejected = append(rejected, k+" "+r.String())
	}})
	if u.Add("x", 1) || !slices.Equal(rejected, []string{"x rejected"}) {
		t.Fatalf("capacity 0: %v", rejected)
	}
	var z Unlocked[int, int]
	if _, ok := z.Get(1); ok || z.Keys() == nil || len(z.Keys()) != 0 || z.Cost() != 0 {
		t.Fatal("zero Unlocked")
	}
	z.Purge()
	z.Remove(1)
}

func TestNewPanics(t *testing.T) {
	for name, f := range map[string]func(){
		"capacity":    func() { New[int, int](-1, nil) },
		"maxCost":     func() { New[int, int](1, &Options[int, int]{MaxCost: -1}) },
		"ttl":         func() { New[int, int](1, &Options[int, int]{TTL: -1}) },
		"policy":      func() { New[int, int](1, &Options[int, int]{Policy: 7}) },
		"arc cost":    func() { New[int, int](1, &Options[int, int]{Policy: PolicyARC, MaxCost: 5}) },
		"resize":      func() { New[int, int](1, nil).Resize(-1) },
		"resizeCost":  func() { New[int, int](1, nil).ResizeCost(-1) },
		"s3fifo cost": func() { New[int, int](1, &Options[int, int]{Policy: PolicyS3FIFO}).ResizeCost(3) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
	if s := Policy(9).String() + Reason(0).String(); s != "Policy(9)Reason(0)" {
		t.Error(s)
	}
}

func TestLRUOrderAndCost(t *testing.T) {
	var ev []string
	c := New[string, string](3, &Options[string, string]{
		MaxCost: 10,
		Cost:    func(_ string, v string) int64 { return int64(len(v)) },
		OnEvict: func(k, v string, r Reason) { ev = append(ev, k+"="+v+" "+r.String()) },
	})
	c.Add("a", "1111")
	c.Add("b", "2222")
	c.Get("a")
	c.Add("c", "33") // cost 10: fits
	if !slices.Equal(c.Keys(), []string{"b", "a", "c"}) || c.Cost() != 10 {
		t.Fatalf("Keys %v Cost %d", c.Keys(), c.Cost())
	}
	c.Add("d", "4")            // cost 11: evicts b
	c.Add("c", "333333333333") // too large: old c replaced, then rejected
	want := []string{"b=2222 evicted", "c=33 replaced", "c=333333333333 rejected"}
	if !slices.Equal(ev, want) || c.Contains("c") {
		t.Fatalf("events %q, want %q", ev, want)
	}
	if n := c.ResizeCost(4); n != 1 || c.Cost() != 1 {
		t.Fatalf("ResizeCost evicted %d, cost %d", n, c.Cost())
	}
	if n := c.ResizeCost(math.MaxInt64); n != 0 || c.c.maxCost != maxCostLimit {
		t.Fatal("MaxCost not clamped")
	}
}

func TestExpiry(t *testing.T) {
	now := time.Unix(0, 0)
	var ev []string
	c := New[int, int](10, &Options[int, int]{
		TTL:     time.Second,
		Now:     func() time.Time { return now },
		OnEvict: func(k, _ int, r Reason) { ev = append(ev, fmt.Sprint(k, r)) },
	})
	c.Add(1, 1)
	c.AddTTL(2, 2, 3*time.Second)
	c.AddTTL(3, 3, 0) // never
	now = now.Add(time.Second)
	if c.Contains(1) || !c.Contains(2) || c.Len() != 2 {
		t.Fatal("entry 1 not expired at its deadline")
	}
	c.Add(2, 22) // restarts the TTL: now one second
	now = now.Add(2 * time.Second)
	if c.Contains(2) {
		t.Fatal("entry 2 kept its old deadline")
	}
	now = now.Add(-time.Hour) // a clock going back expires nothing early
	if !c.Contains(3) {
		t.Fatal("entry without TTL expired")
	}
	want := []string{"1 expired", "2 replaced", "2 expired"}
	if !slices.Equal(ev, want) {
		t.Fatalf("events %q, want %q", ev, want)
	}
}

func TestARCScanResistance(t *testing.T) {
	for _, p := range []Policy{PolicyARC, PolicyS3FIFO} {
		c := New[int, int](100, &Options[int, int]{Policy: p})
		for round := 0; round < 3; round++ {
			for i := range 50 {
				c.Add(i, i)
				c.Get(i)
			}
		}
		for i := 1000; i < 3000; i++ {
			c.Add(i, i)
		}
		hits := 0
		for i := range 50 {
			if c.Contains(i) {
				hits++
			}
		}
		if hits < 40 {
			t.Errorf("%v: %d of 50 hot keys survived a scan", p, hits)
		}
	}
	c := New[int, int](100, nil)
	for i := range 50 {
		c.Add(i, i)
	}
	for i := 1000; i < 1100; i++ {
		c.Add(i, i)
	}
	if c.Contains(0) {
		t.Error("LRU kept a key through a full scan")
	}
}

func TestOnEvictReentrant(t *testing.T) {
	var c *Cache[int, int]
	c = New[int, int](2, &Options[int, int]{OnEvict: func(k, v int, r Reason) {
		if r == ReasonEvicted && k < 100 {
			c.Add(k+100, v) // re-entrant call: must not deadlock
		}
	}})
	for i := range 5 {
		c.Add(i, i)
	}
	if c.Len() != 2 {
		t.Fatalf("Len %d", c.Len())
	}
	// A panic in OnEvict reaches the caller and leaves the cache usable.
	p := New[int, int](1, &Options[int, int]{OnEvict: func(int, int, Reason) { panic("boom") }})
	p.Add(1, 1)
	func() {
		defer func() { recover() }()
		p.Add(2, 2)
	}()
	if !slices.Equal(p.Keys(), []int{2}) {
		t.Fatalf("Keys after panic %v", p.Keys())
	}
}

func TestGetOrLoadSingleFlight(t *testing.T) {
	c := New[int, int](100, nil)
	var calls, running atomic.Int32
	release := make(chan struct{})
	load := func(ctx context.Context, k int) (int, error) {
		if running.Add(1) > 1 {
			t.Error("two loads of one key at once")
		}
		calls.Add(1)
		<-release
		running.Add(-1)
		return k * 10, nil
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := c.GetOrLoad(context.Background(), 7, load)
			if v != 70 || err != nil {
				t.Errorf("GetOrLoad = %d, %v", v, err)
			}
		}()
	}
	time.Sleep(10 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Errorf("%d loads", calls.Load())
	}
	if v, ok := c.Get(7); !ok || v != 70 {
		t.Error("loaded value not stored")
	}
}

func TestGetOrLoadErrorsAndCancel(t *testing.T) {
	c := New[string, int](10, nil)
	errLoad := errors.New("load failed")
	_, err := c.GetOrLoad(context.Background(), "k", func(context.Context, string) (int, error) { return 0, errLoad })
	if err != errLoad || c.Contains("k") {
		t.Fatalf("error: %v", err)
	}
	// A waiter whose context ends returns at once; the load is cancelled
	// when nobody waits.
	ctx, cancel := context.WithCancel(context.Background())
	cancelled := make(chan struct{})
	go func() {
		time.Sleep(5 * time.Millisecond)
		cancel()
	}()
	_, err = c.GetOrLoad(ctx, "slow", func(lctx context.Context, _ string) (int, error) {
		<-lctx.Done()
		close(cancelled)
		return 1, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait: %v", err)
	}
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("load context not cancelled")
	}
	time.Sleep(5 * time.Millisecond)
	if c.Contains("slow") {
		t.Error("abandoned load was stored")
	}
	// An Add during the load wins: the load's result is returned but not
	// stored.
	started := make(chan struct{})
	finish := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		v, err := c.GetOrLoad(context.Background(), "x", func(context.Context, string) (int, error) {
			close(started)
			<-finish
			return 1, nil
		})
		if v != 1 || err != nil {
			t.Errorf("GetOrLoad = %d, %v", v, err)
		}
	}()
	<-started
	c.Add("x", 2)
	close(finish)
	<-done
	time.Sleep(5 * time.Millisecond)
	if v, _ := c.Get("x"); v != 2 {
		t.Errorf("stale load overwrote a newer Add: %d", v)
	}
	// Context values reach the load.
	type keyT struct{}
	vctx := context.WithValue(context.Background(), keyT{}, 42)
	v, _ := c.GetOrLoad(vctx, "val", func(lctx context.Context, _ string) (int, error) {
		return lctx.Value(keyT{}).(int), nil
	})
	if v != 42 {
		t.Errorf("context value %d", v)
	}
}

func TestConcurrent(t *testing.T) {
	n := 2000
	if testing.Short() {
		n = 300
	}
	for _, p := range []Policy{PolicyLRU, PolicyARC, PolicyS3FIFO} {
		var c *Cache[int, int]
		c = New[int, int](16, &Options[int, int]{Policy: p, TTL: time.Millisecond,
			OnEvict: func(k, _ int, r Reason) {
				if r == ReasonEvicted && k%7 == 0 {
					c.Contains(k)
				}
			}})
		var wg sync.WaitGroup
		for g := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range n {
					k := (i*31 + g) % 40
					switch i % 9 {
					case 0, 1:
						c.Add(k, i)
					case 2:
						c.Get(k)
					case 3:
						c.Remove(k)
					case 4:
						ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
						c.GetOrLoad(ctx, k, func(context.Context, int) (int, error) { return k, nil })
						cancel()
					case 5:
						c.Keys()
					case 6:
						c.Resize(8 + i%16)
					case 7:
						if i%100 == 7 {
							c.Purge()
						}
					case 8:
						c.Len()
					}
				}
			}()
		}
		wg.Wait()
		if c.Len() > c.Cap() {
			t.Errorf("%v: Len %d > Cap %d", p, c.Len(), c.Cap())
		}
	}
}
