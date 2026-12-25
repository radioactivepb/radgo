// Package lru provides generic, bounded, in-memory caches.
//
// A cache maps keys of any comparable type to values of any type and holds
// at most a fixed number of entries, optionally also at most a total cost
// (such as bytes) given by a caller-supplied function. When it is full,
// adding an entry evicts another, chosen by the cache's Policy:
//
//   - PolicyLRU (the default) evicts the least recently used entry.
//   - PolicyARC is the Adaptive Replacement Cache of Megiddo and Modha
//     (USENIX FAST 2003), which balances recency against frequency by
//     itself and resists scans that would flush an LRU cache.
//   - PolicyS3FIFO is S3-FIFO (Yang et al., SOSP 2023): three FIFO
//     queues, scan resistant, and a hit only bumps a small counter instead
//     of moving the entry, which suits read-heavy concurrent use.
//
// Entries may also expire after a time to live (Options.TTL, AddTTL),
// measured with an injectable clock (Options.Now). OnEvict reports every
// entry that leaves the cache and why.
//
// # When to use it
//
// Use it to keep the results of expensive work (parsing, decoding,
// network lookups, database reads) in memory with a hard bound on how
// many there are and, optionally, on how many bytes they take.
//
// Do not use it:
//
//   - when every value must be kept: use a plain map (with sync.Mutex, or
//     sync.Map for many readers of rarely changing keys);
//   - when data must survive a restart or be shared between processes:
//     use storage/kv (an embedded key-value store on disk);
//   - for HTTP responses: net/httpcache implements RFC 9111 caching
//     (freshness, validation, Vary) as an http.RoundTripper;
//   - to deduplicate concurrent calls without keeping results: use
//     golang.org/x/sync/singleflight, or GetOrLoad with capacity 0.
//
// Which policy: start with PolicyLRU. Choose PolicyARC or PolicyS3FIFO
// when large one-off scans (a full listing, a batch job, a crawler) would
// otherwise push out the entries that are used again and again. Only
// PolicyLRU can bound total cost (bytes).
//
// # Quick start
//
//	package main
//
//	import (
//		"fmt"
//		"strings"
//		"time"
//
//		"git.radon.win/radon/radgo/radlib/storage/lru"
//	)
//
//	func main() {
//		// At most 2 entries; the least recently used one is evicted.
//		c := lru.New[string, string](2, nil)
//		c.Add("a", "apple")
//		c.Add("b", "banana")
//		c.Get("a")            // "a" is now the most recently used
//		c.Add("c", "cherry")  // evicts "b"
//		fmt.Println(c.Keys()) // [a c]: least recently used first
//		_, ok := c.Get("b")
//		fmt.Println(ok) // false
//
//		// Bound bytes as well as entries, and expire after a minute.
//		img := lru.New[string, []byte](1000, &lru.Options[string, []byte]{
//			Cost:    func(_ string, v []byte) int64 { return int64(len(v)) },
//			MaxCost: 64 << 20, // bytes
//			TTL:     time.Minute,
//		})
//		img.Add("logo", []byte(strings.Repeat("x", 100)))
//	}
//
// Cache.GetOrLoad adds loading: one call of a load function per missing
// key, however many goroutines ask for it at once. A panic in load is
// recovered: the caller that started the load panics with a *PanicError
// and the other waiting callers receive it as their error.
//
// # Ownership
//
// The cache stores keys and values as given and returns them as stored;
// it never copies what they point to. A slice, map or pointer value
// added to the cache is shared with the caller: do not modify it after
// Add, or copy it first. Keys returns a new slice the caller owns. The
// functions in Options are kept for the cache's lifetime. A cache holds
// no goroutines or system resources and needs no Close; it is released
// by the garbage collector like any value.
//
// # Units
//
// Capacity is a number of entries. MaxCost and the results of Cost are in
// whatever unit the Cost function returns (bytes in the example above).
// Times to live are time.Duration.
//
// # Types
//
// Cache is safe for concurrent use and is the type to reach for. Unlocked
// has the same methods except GetOrLoad, takes no lock, and is for use
// from one goroutine or under a lock the caller already holds (for
// example inside a store that keeps other state beside the cache).
//
// # Zero values and capacity
//
// The zero Cache and the zero Unlocked are usable: each is an LRU cache of
// capacity 0 with default options, exactly as New(0, nil). A cache of
// capacity 0 holds nothing: Add rejects every entry and Get always misses.
// This fails closed, so a capacity read from configuration as 0 disables
// caching instead of removing the bound. Resize gives a cache room later.
// A negative capacity or MaxCost is a programmer error and panics.
//
// # Eviction callbacks
//
// Options.OnEvict runs once for each entry that leaves the cache, with a
// Reason. It runs on the goroutine whose call caused it, after the cache's
// state is consistent and (for Cache) after the lock is released, before
// that call returns. It may therefore call any method of the cache,
// including ones that evict again. Callbacks from one call run in the
// order the entries left; callbacks from concurrent calls may interleave,
// and by the time a callback runs another goroutine may already have added
// the same key again. Options.Cost and Options.Now, in contrast, run while
// the cache is locked and must not call the cache.
//
// # Expiry
//
// Expiry is exact and needs no goroutine: every method first removes the
// entries whose time has passed (reporting them with ReasonExpired) and
// then does its work, so Get, Len and Keys never see an expired entry.
// An expired entry that no method call touches stays in memory until the
// next call on the cache. Get does not extend an entry's life.
//
// # Patents
//
// ARC was covered by IBM's US patent 6,996,676 (filed 14 November 2002,
// granted 7 February 2006), which has expired; patent databases list it
// as "Expired - Lifetime". This package implements only the algorithm of
// the 2003 paper. This note is not legal advice; DESIGN.md records the
// sources.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// Checked against other implementations by replaying request traces (a
// CloudPhysics block trace, the LIRS glimpse trace, two slices of
// Twitter's cache cluster 52 and the generated trace of
// reference_test.go) and counting hits:
//
//   - PolicyLRU agrees with libCacheSim 0.3.5 at every size tried, and
//     with hashicorp/golang-lru 2.0.7 request by request.
//   - PolicyARC agrees with libCacheSim's ARC at every size tried.
//     golang-lru's ARC handles the paper's case IV differently and
//     scores differently.
//   - PolicyS3FIFO agrees with libCacheSim's S3FIFOv0 on the generated
//     trace and differs from it by under 0.01 of a percentage point on
//     the others: as Algorithm 1 says, it evicts from the main queue as
//     soon as a move from the small one overfills it, and S3FIFOv0 waits
//     for the next eviction. At capacities under 20 S3FIFOv0 admits
//     nothing, so there was nothing to compare.
//
// Each policy is also checked on random and fuzzed operation sequences
// against a deliberately naive model written from its paper, with the
// extensions DESIGN.md lists for what the papers do not define.
package lru
