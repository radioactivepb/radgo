package lru

import "time"

// Unlocked is a bounded in-memory cache from K to V that takes no lock.
// Use it from one goroutine, or under a lock the caller holds for every
// call (for example a store that keeps other state consistent with the
// cache). Its methods behave as the Cache methods of the same names; it
// has no GetOrLoad, which needs waiting that only Cache provides.
//
// OnEvict runs at the end of the method that caused it, after the cache's
// state is consistent, so it may call the cache again; under a caller's
// lock it runs with that lock still held.
//
// The zero Unlocked is an LRU cache of capacity 0 with default options,
// the same as NewUnlocked(0, nil). An Unlocked may be embedded by value;
// it must not be copied after first use. No method returns an error,
// blocks or starts a goroutine; misuse from several goroutines without a
// lock is a data race.
type Unlocked[K comparable, V any] struct {
	opt   Options[K, V]
	cap   int
	cost  int64
	items map[K]*entry[K, V]
	gen   uint64 // incremented by every Add, Remove, Purge; for GetOrLoad
	// Policy state (lists, ghost lists, ARC p, S3-FIFO queues) and the
	// expiry heap are added with the implementation.
}

// entry is one resident entry.
type entry[K comparable, V any] struct {
	key      K
	value    V
	cost     int64
	deadline int64 // Unix nanoseconds; 0 means none
}

// NewUnlocked returns an Unlocked holding at most capacity entries. A nil
// opt means all defaults. It panics in the same cases as New.
//
// Not implemented yet: it panics with "lru: unimplemented".
func NewUnlocked[K comparable, V any](capacity int, opt *Options[K, V]) *Unlocked[K, V] {
	panic(unimplemented)
}

// Get returns the value for key and reports whether it was present and
// not expired, counting a hit as a use of the entry. The value is the
// stored one, not a copy. See Cache.Get.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) Get(key K) (value V, ok bool) {
	panic(unimplemented)
}

// Peek returns the value for key and reports whether it was present and
// not expired, without counting as a use.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) Peek(key K) (value V, ok bool) {
	panic(unimplemented)
}

// Contains reports whether key is present and not expired, without
// counting as a use.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) Contains(key K) bool {
	panic(unimplemented)
}

// Add stores value for key with the default time to live and reports
// whether the cache now holds it. The cache keeps key and value as given,
// not copies. See Cache.Add for replacement, eviction and rejection.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) Add(key K, value V) bool {
	panic(unimplemented)
}

// AddTTL is like Add but the entry expires ttl after now; a ttl of zero or
// less means it does not expire.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) AddTTL(key K, value V, ttl time.Duration) bool {
	panic(unimplemented)
}

// Remove removes key and reports whether it was present and not expired.
// See Cache.Remove.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) Remove(key K) bool {
	panic(unimplemented)
}

// Len returns the number of entries, not counting expired entries or
// ghost keys.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) Len() int {
	panic(unimplemented)
}

// Cap returns the capacity in entries.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) Cap() int {
	panic(unimplemented)
}

// Cost returns the total cost of the entries; with no cost bound it equals
// Len.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) Cost() int64 {
	panic(unimplemented)
}

// Keys returns the keys in a new slice, in the order Cache.Keys documents
// for the cache's policy, without counting as a use.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) Keys() []K {
	panic(unimplemented)
}

// Purge removes every entry (ReasonRemoved, in Keys order) and clears the
// policy's ghost state.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) Purge() {
	panic(unimplemented)
}

// Resize sets the capacity in entries and returns how many entries it
// evicted. It panics if capacity is negative. See Cache.Resize.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) Resize(capacity int) (evicted int) {
	panic(unimplemented)
}

// ResizeCost sets MaxCost and returns how many entries it evicted. It
// panics if maxCost is negative, or positive for a policy other than
// PolicyLRU.
//
// Not implemented yet: it panics with "lru: unimplemented".
func (c *Unlocked[K, V]) ResizeCost(maxCost int64) (evicted int) {
	panic(unimplemented)
}
