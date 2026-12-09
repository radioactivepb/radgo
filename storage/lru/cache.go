package lru

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// unimplemented is the panic value of the stubs in this sketch that have
// no error result.
const unimplemented = "lru: unimplemented"

// errUnimplemented is returned by the stubs that have an error result. It
// wraps errors.ErrUnsupported.
var errUnimplemented = fmt.Errorf("lru: not implemented: %w", errors.ErrUnsupported)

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
	gen     uint64 // cache generation when the load started
	val     V
	err     error
}

// New returns a Cache holding at most capacity entries. A nil opt means
// all defaults (see Options).
//
// A capacity of 0 gives a cache that holds nothing (every Add is
// rejected), which is how a configured capacity of 0 disables caching.
// New panics if capacity is negative, if opt.MaxCost or opt.TTL is
// negative, if opt.MaxCost is set with a policy other than PolicyLRU, or
// if opt.Policy is not one of the Policy constants.
//
// Not implemented yet: it panics with "lru: unimplemented".
func New[K comparable, V any](capacity int, opt *Options[K, V]) *Cache[K, V] {
	panic(unimplemented)
}

// Get returns the value for key and reports whether it was present and
// not expired. A hit counts as a use of the entry for the policy (LRU
// makes it the most recently used; ARC moves it to T2; S3-FIFO increments
// its counter). A miss changes nothing, not even ARC's ghost lists. The
// value returned is the one stored, not a copy; see "Ownership" in the
// package doc.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) Get(key K) (value V, ok bool) {
	panic(unimplemented)
}

// Peek is like Get but does not count as a use: the entry's position and
// counters are unchanged.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) Peek(key K) (value V, ok bool) {
	panic(unimplemented)
}

// Contains reports whether key is present and not expired, without
// counting as a use.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) Contains(key K) bool {
	panic(unimplemented)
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
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) Add(key K, value V) bool {
	panic(unimplemented)
}

// AddTTL is like Add but the entry expires ttl after now instead of after
// Options.TTL. A ttl of zero or less means the entry does not expire.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) AddTTL(key K, value V, ttl time.Duration) bool {
	panic(unimplemented)
}

// Remove removes key and reports whether it was present (and not
// expired). OnEvict receives the removed entry with ReasonRemoved. For ARC
// and S3-FIFO a removed key is also dropped from the ghost lists and no
// ghost is recorded: a deliberate removal is not evidence about the
// workload.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) Remove(key K) bool {
	panic(unimplemented)
}

// Len returns the number of entries in the cache, not counting expired
// ones or ARC and S3-FIFO ghost keys.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) Len() int {
	panic(unimplemented)
}

// Cap returns the cache's capacity in entries.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) Cap() int {
	panic(unimplemented)
}

// Cost returns the total cost of the entries in the cache. With no cost
// bound (MaxCost zero) it equals Len.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) Cost() int64 {
	panic(unimplemented)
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
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) Keys() []K {
	panic(unimplemented)
}

// Purge removes every entry, reporting each with ReasonRemoved in Keys
// order, and clears ARC's and S3-FIFO's ghost lists and ARC's target p.
// Loads in progress in GetOrLoad finish but their results are not stored.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) Purge() {
	panic(unimplemented)
}

// Resize sets the capacity in entries and returns how many entries it
// evicted (ReasonEvicted) to fit, in eviction order. Shrinking an ARC
// cache also trims its ghost lists and clamps p to the new capacity;
// resizing an S3-FIFO cache resizes its queues in proportion. Resize to 0
// evicts everything. Resize panics if capacity is negative.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) Resize(capacity int) (evicted int) {
	panic(unimplemented)
}

// ResizeCost sets MaxCost (zero removes the cost bound) and returns how
// many entries it evicted (ReasonEvicted) to fit. It panics if maxCost is
// negative, or positive for a policy other than PolicyLRU. Entries already
// in the cache keep the cost computed when they were added.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Cache[K, V]) ResizeCost(maxCost int64) (evicted int) {
	panic(unimplemented)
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
// so a stale load never overwrites newer data. Load must not panic: a
// panic in load is not recovered and ends the program, as any panic on
// its own goroutine does.
//
// The value returned is the one load produced (and, if stored, the one
// the cache keeps), shared by every caller of that load, not copied.
//
// Load runs without the cache locked and may call the cache, except
// GetOrLoad for the same key, which would wait for itself until ctx is
// done.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (c *Cache[K, V]) GetOrLoad(ctx context.Context, key K, load func(ctx context.Context, key K) (V, error)) (V, error) {
	var zero V
	return zero, errUnimplemented
}
