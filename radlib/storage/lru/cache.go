package lru

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"time"
)

// Cache is a bounded in-memory cache from K to V, safe for concurrent use.
//
// The zero Cache is an LRU cache of capacity 0 with default options (it
// holds nothing until Resize gives it room), the same as New(0, nil).
// Use New to choose a capacity, policy and options. A Cache must not be
// copied after first use. All methods are safe to call from any number of
// goroutines at once; none of them returns an error except GetOrLoad, and
// none blocks except while another call holds the lock (and GetOrLoad
// while it waits for a load). A Cache starts no goroutines except the one
// GetOrLoad runs a load on, which ends when the load returns.
type Cache[K comparable, V any] struct {
	mu sync.Mutex
	c  Unlocked[K, V]
	// flights holds the GetOrLoad calls in progress, by key.
	flights map[K]*flight[V]
}

// flight is one GetOrLoad load in progress.
type flight[V any] struct {
	done    chan struct{}
	waiters int
	cancel  context.CancelFunc
	stale   bool // the result must not be stored
	val     V
	err     error
}

// PanicError is the error GetOrLoad returns when load panicked: Value is
// what load passed to panic and Stack the load goroutine's stack at that
// point. The caller whose GetOrLoad started the load panics with the
// *PanicError instead of returning it.
type PanicError struct {
	Value any
	Stack []byte
}

// Error returns the panic value and the load goroutine's stack.
func (e *PanicError) Error() string {
	return fmt.Sprintf("lru: load panicked: %v\n\n%s", e.Value, e.Stack)
}

// Unwrap returns Value when it is an error, so errors.Is and errors.As
// see through to it.
func (e *PanicError) Unwrap() error {
	err, _ := e.Value.(error)
	return err
}

// ErrLoadExited is the error GetOrLoad returns when load called
// runtime.Goexit (t.FailNow in a test, for example) instead of
// returning.
var ErrLoadExited = errors.New("lru: load exited without returning")

// New returns a Cache holding at most capacity entries. A nil opt means
// all defaults (see Options).
//
// A capacity of 0 gives a cache that holds nothing (every Add is
// rejected), which is how a configured capacity of 0 disables caching.
// New panics if capacity is negative, if opt.MaxCost or opt.TTL is
// negative, if opt.MaxCost is set with a policy other than PolicyLRU, or
// if opt.Policy is not one of the Policy constants.
func New[K comparable, V any](capacity int, opt *Options[K, V]) *Cache[K, V] {
	c := &Cache[K, V]{}
	c.c.init(capacity, opt)
	return c
}

// Get returns the value for key and reports whether it was present and
// not expired. A hit counts as a use of the entry for the policy (LRU
// makes it the most recently used; ARC moves it to T2; S3-FIFO increments
// its counter). A miss changes nothing, not even ARC's ghost lists. The
// value returned is the one stored, not a copy; see "Ownership" in the
// package doc.
func (c *Cache[K, V]) Get(key K) (value V, ok bool) {
	c.mu.Lock()
	defer c.unlock()
	return c.c.get(key, true)
}

// Peek is like Get but does not count as a use: the entry's position and
// counters are unchanged.
func (c *Cache[K, V]) Peek(key K) (value V, ok bool) {
	c.mu.Lock()
	defer c.unlock()
	return c.c.get(key, false)
}

// Contains reports whether key is present and not expired, without
// counting as a use.
func (c *Cache[K, V]) Contains(key K) bool {
	c.mu.Lock()
	defer c.unlock()
	_, ok := c.c.get(key, false)
	return ok
}

// Add stores value for key with the default time to live (Options.TTL)
// and reports whether the cache now holds it.
//
// If key is present, its value is replaced (OnEvict receives the old one
// with ReasonReplaced) and the Add counts as a use, as Get does; its time
// to live restarts. Otherwise the entry is inserted as the policy says
// (LRU: most recently used; ARC: T1, or T2 with adaptation of p when key
// is in a ghost list; S3-FIFO: the small queue, or the main queue when key
// is in the ghost queue), evicting entries (ReasonEvicted) until both the
// entry count and the cost bound hold.
//
// Add returns false, storing nothing, when the capacity is 0 or the
// entry's cost is negative or more than MaxCost; OnEvict then receives
// the offered entry with ReasonRejected.
//
// The cache keeps key and value as given (not copies) until the entry
// leaves; do not modify what value points to while it is cached.
func (c *Cache[K, V]) Add(key K, value V) bool {
	c.mu.Lock()
	defer c.unlock()
	c.hook()
	return c.c.add(key, value, c.c.opt.TTL)
}

// AddTTL is like Add but the entry expires ttl after now instead of after
// Options.TTL. A ttl of zero or less means the entry does not expire.
//
// Experimental: what a ttl of zero or less means may change, so that an
// entry that has already expired is not kept for ever.
func (c *Cache[K, V]) AddTTL(key K, value V, ttl time.Duration) bool {
	c.mu.Lock()
	defer c.unlock()
	c.hook()
	return c.c.add(key, value, max(ttl, 0))
}

// Remove removes key and reports whether it was present (and not
// expired). OnEvict receives the removed entry with ReasonRemoved. For ARC
// and S3-FIFO a removed key is also dropped from the ghost lists and no
// ghost is recorded: a deliberate removal is not evidence about the
// workload.
func (c *Cache[K, V]) Remove(key K) bool {
	c.mu.Lock()
	defer c.unlock()
	c.hook()
	return c.c.removeKey(key)
}

// Len returns the number of entries in the cache, not counting expired
// ones or ARC and S3-FIFO ghost keys.
func (c *Cache[K, V]) Len() int {
	c.mu.Lock()
	defer c.unlock()
	return c.c.length()
}

// Cap returns the cache's capacity in entries.
func (c *Cache[K, V]) Cap() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.c.cap
}

// Cost returns the total cost of the entries in the cache. With no cost
// bound (MaxCost zero) it equals Len.
func (c *Cache[K, V]) Cost() int64 {
	c.mu.Lock()
	defer c.unlock()
	return c.c.totalCost()
}

// Keys returns the keys in the cache, in a new slice the caller owns. It
// does not count as a use of any entry. The order is:
//
//   - PolicyLRU: from least to most recently used, so Keys()[0] is the
//     next entry evicted.
//   - PolicyARC: T1 from least to most recently used, then T2 likewise.
//     Which list loses the next entry depends on p and on the next key
//     added, so no single eviction order exists.
//   - PolicyS3FIFO: the small queue from oldest to newest, then the main
//     queue likewise. Entries with a nonzero counter are moved, not
//     evicted, when they reach the head, so this is the queue order, not
//     the eviction order.
//
// Ghost keys are never included.
func (c *Cache[K, V]) Keys() []K {
	c.mu.Lock()
	defer c.unlock()
	return c.c.keys()
}

// Purge removes every entry, reporting each with ReasonRemoved in Keys
// order, and clears ARC's and S3-FIFO's ghost lists and ARC's target p.
// Loads in progress in GetOrLoad finish but their results are not stored.
func (c *Cache[K, V]) Purge() {
	c.mu.Lock()
	defer c.unlock()
	c.hook()
	c.c.purge()
}

// Resize sets the capacity in entries and returns how many entries it
// evicted (ReasonEvicted) to fit, in eviction order. Shrinking an ARC
// cache also trims its ghost lists and clamps p to the new capacity;
// resizing an S3-FIFO cache resizes its queues in proportion. Resize to 0
// evicts everything. Resize panics if capacity is negative.
func (c *Cache[K, V]) Resize(capacity int) (evicted int) {
	c.mu.Lock()
	defer c.unlock()
	return c.c.resize(capacity)
}

// ResizeCost sets MaxCost (zero removes the cost bound) and returns how
// many entries it evicted (ReasonEvicted) to fit. It panics if maxCost is
// negative, or positive for a policy other than PolicyLRU. Entries already
// in the cache keep the cost computed when they were added.
func (c *Cache[K, V]) ResizeCost(maxCost int64) (evicted int) {
	c.mu.Lock()
	defer c.unlock()
	return c.c.resizeCost(maxCost)
}

// GetOrLoad returns the value for key, calling load to produce it on a
// miss and adding the result (as Add does) when load succeeds.
//
// Concurrent calls for the same key share one call of load: the first
// starts it on a new goroutine, and every caller waits for its result.
// Each caller stops waiting when its own ctx is done and then returns an
// error wrapping ctx.Err(); the load goes on while any caller still
// waits. The ctx passed to load carries the values of the first caller's
// ctx and is cancelled once every waiting caller has stopped waiting.
//
// When load returns an error, every waiting caller receives that error
// unchanged and nothing is stored; the next GetOrLoad tries again. If
// Remove, Purge, or an Add of the same key happens while the load runs,
// the waiting callers still receive the loaded value but it is not stored,
// so a stale load never overwrites newer data.
//
// A panic in load is recovered on the load's goroutine, so it neither
// ends the program nor leaves callers waiting. Nothing is stored. The
// caller whose GetOrLoad started the load panics with a *PanicError
// (holding the value and the load's stack), as if load had run on its
// own goroutine; every other waiting caller receives the *PanicError as
// its error. If the starting caller had already stopped waiting, no one
// panics. A load that calls runtime.Goexit gives ErrLoadExited.
//
// The value returned is the one load produced (and, if stored, the one
// the cache keeps), shared by every caller of that load, not copied.
//
// OnEvict calls caused by storing the loaded value (evictions, or
// ReasonRejected when the cache cannot hold it) run on the load's
// goroutine after the waiting callers are released; a panic there, or in
// Options.Cost or Options.Now while the value is stored, ends the program.
//
// Load runs without the cache locked and may call the cache, except
// GetOrLoad for the same key, which would wait for itself until ctx is
// done.
func (c *Cache[K, V]) GetOrLoad(ctx context.Context, key K, load func(ctx context.Context, key K) (V, error)) (V, error) {
	v, f, started, err := c.join(ctx, key, load)
	if f == nil {
		return v, err
	}

	select {
	case <-f.done:
		return f.result(started)
	case <-ctx.Done():
	}
	c.mu.Lock()
	select {
	case <-f.done:
		c.mu.Unlock()
		return f.result(started)
	default:
	}
	f.waiters--
	if f.waiters == 0 {
		// Nobody waits any more: cancel the load, and let the next
		// GetOrLoad start a fresh one rather than join a cancelled one.
		f.cancel()
		f.stale = true
		if c.flights[key] == f {
			delete(c.flights, key)
		}
	}
	c.mu.Unlock()
	return v, fmt.Errorf("lru: %w", ctx.Err())
}

// join is the first part of GetOrLoad: it returns the value for key, or an
// error if ctx has ended, or else the flight to wait for, which it started
// if there was none.
func (c *Cache[K, V]) join(ctx context.Context, key K, load func(context.Context, K) (V, error)) (v V, f *flight[V], started bool, err error) {
	c.mu.Lock()
	defer c.unlock()
	if v, ok := c.c.get(key, true); ok {
		return v, nil, false, nil
	}
	if err := ctx.Err(); err != nil {
		return v, nil, false, fmt.Errorf("lru: %w", err)
	}
	f = c.flights[key]
	started = f == nil
	if started {
		lctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		f = &flight[V]{done: make(chan struct{}), cancel: cancel}
		if c.flights == nil {
			c.flights = make(map[K]*flight[V])
		}
		c.flights[key] = f
		go c.load(lctx, key, f, load)
	}
	f.waiters++
	return v, f, started, nil
}

// result is a finished flight's result for one caller: the starting
// caller re-panics a load's panic.
func (f *flight[V]) result(started bool) (V, error) {
	if pe, ok := f.err.(*PanicError); ok && started {
		panic(pe)
	}
	return f.val, f.err
}

// load runs one GetOrLoad load on its own goroutine. The waiters are
// released whatever load does: return, panic or runtime.Goexit.
func (c *Cache[K, V]) load(ctx context.Context, key K, f *flight[V], load func(context.Context, K) (V, error)) {
	var v V
	err := ErrLoadExited
	defer func() { c.finish(key, f, v, err) }()
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = &PanicError{Value: r, Stack: debug.Stack()}
			}
		}()
		v, err = load(ctx, key)
	}()
}

// finish stores a load's result and releases its waiters.
func (c *Cache[K, V]) finish(key K, f *flight[V], v V, err error) {
	c.mu.Lock()
	defer func() { // also after a runtime.Goexit in the caller's Cost or Now
		ev := c.c.takePending()
		close(f.done)
		c.mu.Unlock()
		f.cancel()
		runEvents(c.c.opt.OnEvict, ev)
	}()
	if c.flights[key] == f {
		delete(c.flights, key)
	}
	f.val, f.err = v, err
	if err == nil && !f.stale {
		c.hook()
		c.c.add(key, v, c.c.opt.TTL)
	}
}

// unlock releases the lock and then makes the OnEvict calls the locked
// operation queued. It is deferred, since that operation may panic: in the
// caller's Cost or Now, or for a key that cannot be hashed (a slice in an
// interface). Whoever recovers finds the cache usable, without
// the entry.
func (c *Cache[K, V]) unlock() {
	ev := c.c.takePending()
	c.mu.Unlock()
	runEvents(c.c.opt.OnEvict, ev)
}

// hook makes Add, Remove and Purge mark loads in progress as stale.
func (c *Cache[K, V]) hook() {
	if c.c.onChange == nil {
		c.c.onChange = c.changed
	}
}

func (c *Cache[K, V]) changed(key K, all bool) {
	if all {
		for _, f := range c.flights {
			f.stale = true
		}
		return
	}
	if f := c.flights[key]; f != nil {
		f.stale = true
	}
}
