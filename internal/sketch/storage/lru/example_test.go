package lru_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/sketch/storage/lru"
)

// The examples have no Output lines while the package is a sketch; they
// show intended use and must compile.

func Example() {
	c := lru.New[string, int](2, nil)
	c.Add("a", 1)
	c.Add("b", 2)
	c.Get("a")    // a is now the most recently used
	c.Add("c", 3) // evicts b
	fmt.Println(c.Keys())
	// Planned output: [a c]
}

func ExampleNew_cost() {
	// At most 10000 entries and 64 MiB of values, whichever binds first.
	c := lru.New[string, []byte](10000, &lru.Options[string, []byte]{
		Cost:    func(_ string, v []byte) int64 { return int64(len(v)) },
		MaxCost: 64 << 20,
		OnEvict: func(k string, _ []byte, r lru.Reason) {
			fmt.Println("dropped", k, r)
		},
	})
	if !c.Add("huge", make([]byte, 65<<20)) {
		fmt.Println("too large to cache")
	}
	// Planned output:
	// dropped huge rejected
	// too large to cache
}

func ExampleNew_arc() {
	c := lru.New[int, string](100, &lru.Options[int, string]{Policy: lru.PolicyARC})
	for i := range 50 {
		c.Add(i, "hot")
		c.Get(i) // seen twice: moves to T2
	}
	for i := 1000; i < 2000; i++ {
		c.Add(i, "scan") // a scan fills T1 but cannot flush T2
	}
	_, ok := c.Get(7)
	fmt.Println(ok)
	// Planned output: true
}

func ExampleOptions_ttl() {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	c := lru.New[string, string](10, &lru.Options[string, string]{
		TTL: time.Minute,
		Now: func() time.Time { return now },
	})
	c.Add("k", "v")
	now = now.Add(2 * time.Minute)
	_, ok := c.Get("k")
	fmt.Println(ok, c.Len())
	// Planned output: false 0
}

func ExampleCache_GetOrLoad() {
	c := lru.New[string, string](100, nil)
	var calls int
	var mu sync.Mutex
	load := func(ctx context.Context, k string) (string, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return strings.ToUpper(k), nil
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.GetOrLoad(context.Background(), "x", load)
		}()
	}
	wg.Wait()
	fmt.Println(calls)
	// Planned output: 1
}

func ExampleUnlocked() {
	// A store with its own lock keeps an Unlocked beside other state.
	type store struct {
		mu    sync.Mutex
		cache lru.Unlocked[string, []byte]
		bytes int64
	}
	s := &store{}
	s.mu.Lock()
	s.cache.Resize(100) // the zero Unlocked holds nothing until resized
	s.cache.Add("k", []byte("v"))
	s.mu.Unlock()
}
