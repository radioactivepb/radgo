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
	opt     Options[K, V]
	cap     int
	maxCost int64
	cost    int64
	nodes   map[K]*entry[K, V] // resident entries and ghost keys
	lists   [numLists]list[K, V]
	p       float64 // ARC's target size of T1
	expiry  expiryHeap[K, V]
	seq     uint64        // deadlines set so far
	pending []event[K, V] // OnEvict calls not yet made

	// onChange, if set, is called with a key that Add or Remove changed,
	// or with all set for Purge; Cache uses it for GetOrLoad.
	onChange func(key K, all bool)
}

// event is one OnEvict call to make.
type event[K comparable, V any] struct {
	key    K
	value  V
	reason Reason
}

// NewUnlocked returns an Unlocked holding at most capacity entries. A nil
// opt means all defaults. It panics in the same cases as New.
func NewUnlocked[K comparable, V any](capacity int, opt *Options[K, V]) *Unlocked[K, V] {
	c := &Unlocked[K, V]{}
	c.init(capacity, opt)
	return c
}

// Get returns the value for key and reports whether it was present and
// not expired, counting a hit as a use of the entry. The value is the
// stored one, not a copy. See Cache.Get.
func (c *Unlocked[K, V]) Get(key K) (value V, ok bool) {
	value, ok = c.get(key, true)
	c.flush()
	return value, ok
}

// Peek returns the value for key and reports whether it was present and
// not expired, without counting as a use.
func (c *Unlocked[K, V]) Peek(key K) (value V, ok bool) {
	value, ok = c.get(key, false)
	c.flush()
	return value, ok
}

// Contains reports whether key is present and not expired, without
// counting as a use.
func (c *Unlocked[K, V]) Contains(key K) bool {
	_, ok := c.get(key, false)
	c.flush()
	return ok
}

// Add stores value for key with the default time to live and reports
// whether the cache now holds it. The cache keeps key and value as given,
// not copies. See Cache.Add for replacement, eviction and rejection.
func (c *Unlocked[K, V]) Add(key K, value V) bool {
	ok := c.add(key, value, c.opt.TTL)
	c.flush()
	return ok
}

// AddTTL is like Add but the entry expires ttl after now; a ttl of zero or
// less means it does not expire.
//
// Experimental: what a ttl of zero or less means may change, so that an
// entry that has already expired is not kept for ever.
func (c *Unlocked[K, V]) AddTTL(key K, value V, ttl time.Duration) bool {
	ok := c.add(key, value, max(ttl, 0))
	c.flush()
	return ok
}

// Remove removes key and reports whether it was present and not expired.
// See Cache.Remove.
func (c *Unlocked[K, V]) Remove(key K) bool {
	ok := c.removeKey(key)
	c.flush()
	return ok
}

// Len returns the number of entries, not counting expired entries or
// ghost keys.
func (c *Unlocked[K, V]) Len() int {
	n := c.length()
	c.flush()
	return n
}

// Cap returns the capacity in entries.
func (c *Unlocked[K, V]) Cap() int {
	return c.cap
}

// Cost returns the total cost of the entries; with no cost bound it equals
// Len.
func (c *Unlocked[K, V]) Cost() int64 {
	n := c.totalCost()
	c.flush()
	return n
}

// Keys returns the keys in a new slice, in the order Cache.Keys documents
// for the cache's policy, without counting as a use.
func (c *Unlocked[K, V]) Keys() []K {
	keys := c.keys()
	c.flush()
	return keys
}

// Purge removes every entry (ReasonRemoved, in Keys order) and clears the
// policy's ghost state.
func (c *Unlocked[K, V]) Purge() {
	c.purge()
	c.flush()
}

// Resize sets the capacity in entries and returns how many entries it
// evicted. It panics if capacity is negative. See Cache.Resize.
func (c *Unlocked[K, V]) Resize(capacity int) (evicted int) {
	evicted = c.resize(capacity)
	c.flush()
	return evicted
}

// ResizeCost sets MaxCost and returns how many entries it evicted. It
// panics if maxCost is negative, or positive for a policy other than
// PolicyLRU.
func (c *Unlocked[K, V]) ResizeCost(maxCost int64) (evicted int) {
	evicted = c.resizeCost(maxCost)
	c.flush()
	return evicted
}
