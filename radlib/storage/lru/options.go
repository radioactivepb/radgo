package lru

import (
	"strconv"
	"time"
)

// Policy chooses which entry a full cache evicts. The zero Policy is
// PolicyLRU. A cache's policy is fixed when it is created.
type Policy uint8

// Eviction policies. The zero value is PolicyLRU.
const (
	// PolicyLRU evicts the least recently used entry. Get and Add (of a
	// key already present) make an entry the most recently used; Peek and
	// Contains do not. It is the only policy that supports MaxCost.
	PolicyLRU Policy = iota

	// PolicyARC is the Adaptive Replacement Cache (Megiddo and Modha,
	// FAST 2003). It keeps resident entries seen once (T1) apart from
	// entries seen at least twice (T2), remembers the keys (not values)
	// of up to capacity recently evicted entries in two ghost lists (B1,
	// B2), and moves a target size p between T1 and T2 as ghost hits show
	// which side would have helped. It needs no tuning and a single scan
	// of new keys cannot flush T2.
	PolicyARC

	// PolicyS3FIFO is S3-FIFO (Yang et al., SOSP 2023): a small FIFO
	// queue (10% of capacity) admits new entries, a main FIFO queue holds
	// entries seen again, and a ghost FIFO queue remembers the keys of up
	// to capacity*9/10 entries evicted from the small queue. A hit only
	// increments a two-bit counter, so a hit never reorders a queue.
	PolicyS3FIFO
)

// String returns "lru", "arc", "s3fifo", or "Policy(n)" for other values.
func (p Policy) String() string {
	switch p {
	case PolicyLRU:
		return "lru"
	case PolicyARC:
		return "arc"
	case PolicyS3FIFO:
		return "s3fifo"
	}
	return "Policy(" + strconv.Itoa(int(p)) + ")"
}

// Reason says why an entry left the cache; OnEvict receives it. The zero
// Reason is never passed. More reasons may be added later, so a switch on
// Reason should have a default case.
type Reason uint8

// Reasons passed to Options.OnEvict.
const (
	// ReasonEvicted: the policy evicted the entry to make room (entry
	// count or cost), including after Resize or ResizeCost.
	ReasonEvicted Reason = iota + 1

	// ReasonExpired: the entry's time to live passed.
	ReasonExpired

	// ReasonRemoved: Remove or Purge removed the entry.
	ReasonRemoved

	// ReasonReplaced: Add or AddTTL stored a new value for the key; the
	// callback receives the old value. It runs even when the new value is
	// the same as the old one (for example the same pointer), so a
	// callback that releases resources must check for that.
	ReasonReplaced

	// ReasonRejected: Add or AddTTL did not store the entry at all,
	// because the capacity is 0, its cost is negative, or its cost alone
	// is more than MaxCost. The callback receives the entry that was
	// offered. When an Add of a key already present is rejected, the old
	// entry is removed first and reported with ReasonReplaced, so the
	// cache never keeps a value older than the caller's latest Add.
	ReasonRejected
)

// String returns "evicted", "expired", "removed", "replaced", "rejected",
// or "Reason(n)" for other values.
func (r Reason) String() string {
	switch r {
	case ReasonEvicted:
		return "evicted"
	case ReasonExpired:
		return "expired"
	case ReasonRemoved:
		return "removed"
	case ReasonReplaced:
		return "replaced"
	case ReasonRejected:
		return "rejected"
	}
	return "Reason(" + strconv.Itoa(int(r)) + ")"
}

// Options configure a Cache or Unlocked. A nil *Options and the zero
// Options mean all defaults: PolicyLRU, no cost bound, no expiry, no
// callback, time.Now. New and NewUnlocked copy the options; changing the
// struct afterwards does not change the cache.
type Options[K comparable, V any] struct {
	// Policy chooses the eviction policy. Zero means PolicyLRU.
	Policy Policy

	// MaxCost bounds the total cost of the entries, in the caller's unit
	// (typically bytes), in addition to the entry count bound. Zero means
	// no cost bound. Only PolicyLRU supports it: New panics if MaxCost is
	// set with another policy, and if it is negative. Values above
	// math.MaxInt64/2 are treated as math.MaxInt64/2, so sums cannot
	// overflow.
	MaxCost int64

	// Cost returns the cost of an entry, called once when the entry is
	// added (the cost is not recomputed later, so values must not grow in
	// place). Nil means every entry costs 1. An entry whose cost is
	// negative or larger than MaxCost is rejected (ReasonRejected). Cost
	// runs with the cache locked and must not call the cache. If it panics,
	// the entry is not added and the panic goes on in the caller of Add. Ignored
	// when MaxCost is zero.
	Cost func(key K, value V) int64

	// TTL is how long an entry added with Add lives, measured from the
	// Add. Zero means entries do not expire; AddTTL sets a different time
	// for one entry. Negative values panic in New.
	TTL time.Duration

	// Now returns the current time, for expiry. Nil means time.Now. It
	// runs with the cache locked and must not call the cache. Only the
	// monotonic order of its results matters; a clock that goes backwards
	// delays expiry and never expires an entry early.
	Now func() time.Time

	// OnEvict, if not nil, is called once for each entry that leaves the
	// cache and for each entry Add rejects; see Reason. It runs on the
	// goroutine whose call caused it, after the cache's state is
	// consistent and without the cache locked, before that call returns.
	// It may call any method of the cache. If it panics, the panic
	// reaches the caller of the method that caused it; the cache is
	// consistent, and callbacks still pending from that call are not run.
	OnEvict func(key K, value V, reason Reason)
}
