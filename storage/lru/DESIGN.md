# storage/lru design (API sketch, revision 1, 2026-12-09)

Status: implemented in `storage/lru` (Experimental, radlib #343). This
file is the design record; where the code and this file differ, the
package doc (`doc.go`) and DECISIONS.md are right.

Documentation gate: `doc.go` is the planned package documentation in
full (purpose, when to use and when not with alternatives, a
self-contained quick start, types, zero values, ownership, units,
callbacks, expiry, patents, status). Every exported identifier's godoc
states behaviour, errors, concurrency, ownership, zero value and units.
`example_test.go` has runnable examples for each main use, with the
planned output written as `// Planned output:` comments until the
implementation lets them become `// Output:`.

## 1. Purpose

Generic, bounded, in-memory caches `Cache[K comparable, V any]` for
radlib-go and radui-go: memoising parsed files, decoded images and glyph
runs, DNS and HTTP metadata, database lookups. One small, well-tested
package instead of a hand-rolled `container/list` + map in every package
(net/httpcache's `MemoryStore` is one such today; see section 12).

## 2. Scope and non-goals

In scope:

- Three eviction policies behind one type, chosen by `Options.Policy`:
  - **LRU** (default): bounded by entry count and optionally by total
    cost (bytes) from a caller-supplied `Cost` function.
  - **ARC**: Megiddo & Modha 2003, entry count only.
  - **S3-FIFO**: Yang et al. 2023, entry count only.
- `Get`, `Peek`, `Contains`, `Add`, `AddTTL`, `Remove`, `Len`, `Cap`,
  `Cost`, `Keys` (documented order), `Purge`, `Resize`, `ResizeCost`.
- One eviction callback with a reason, run outside the lock.
- Optional TTL expiry (default and per entry) with an injectable clock,
  exact and goroutine-free.
- `Cache` (safe for concurrent use) and `Unlocked` (no lock).
- `Cache.GetOrLoad` with singleflight semantics and context handling.

Non-goals (v0.1):

- **2Q** (Johnson & Shasha, VLDB 1994). Its scan resistance is what ARC
  provides without its two tuning ratios (Kin, Kout), and S3-FIFO provides
  with fewer moving parts; a third queue-based policy adds test surface
  for no new property.
- **W-TinyLFU** (Einziger, Friedman & Manes, ACM ToS 2017; Caffeine,
  theine-go). Best hit ratios on many traces, but a count-min sketch, a
  doorkeeper Bloom filter, window + segmented-LRU main and hill-climbing
  window sizing make it an M-L package by itself. It can be added later as
  `PolicyTinyLFU` (add-only) or as its own package.
- Cost-bounded ARC and S3-FIFO. The ARC paper is defined for unit-size
  pages and size-aware variants are heuristics with no reference to test
  against. S3-FIFO is naturally size-aware (libCacheSim runs it by bytes),
  so it is the first candidate to lift this (open question 3).
- Sliding expiry (Get extending the TTL), refresh-ahead, negative caching
  of load errors, hit/miss statistics (open question 5), sharding,
  lock-free reads as an API promise, persistence (that is storage/kv).
- Iterators (`iter.Seq2`) over live entries: iterating under the lock with
  caller code running is a re-entrancy trap. `Keys` returns a snapshot.

The package path is `storage/lru` (as tasked) although it also holds ARC
and S3-FIFO; LRU is the default and the name callers search for, as with
hashicorp/golang-lru.

## 3. Algorithms followed

- **LRU**: textbook; no standard. Order model-checked against a naive
  slice model (section 10).
- **ARC**: N. Megiddo, D. S. Modha, "ARC: A Self-Tuning, Low Overhead
  Replacement Cache", USENIX FAST 2003, pp. 115-130. We follow the
  pseudocode figure "ARC(c)" (cases I-IV, subroutine REPLACE(x_t, p)):
  - Case I (hit in T1 or T2): move to MRU of T2.
  - Case II (key in B1): p = min(p + delta1, c), delta1 = 1 if
    |B1| >= |B2| else floor(|B2|/|B1|); REPLACE; move to MRU of T2.
  - Case III (key in B2): p = max(p - delta2, 0), delta2 = 1 if
    |B2| >= |B1| else floor(|B1|/|B2|); REPLACE; move to MRU of T2.
  - Case IV (new key): (A) if |L1| = c: if |T1| < c delete LRU of B1 and
    REPLACE, else delete LRU of T1 (no ghost); (B) if |L1| < c and
    |L1| + |L2| >= c: if |L1| + |L2| = 2c delete LRU of B2; REPLACE.
    Insert at MRU of T1.
  - REPLACE: if |T1| >= 1 and (|T1| > p or (key in B2 and |T1| = p))
    move LRU of T1 to MRU of B1, else move LRU of T2 to MRU of B2.

  Mapping to a cache API (the paper models a request stream where every
  miss fetches the page): `Get` on a miss does nothing (it has no value to
  insert, so no ghost adaptation either); `Add` of a new key runs cases
  II-IV; `Get` hit and `Add` of a resident key run case I. These match
  hashicorp/golang-lru's mapping. The paper does not define deletion,
  expiry or a changing c; our extensions are: `Remove` and expiry delete
  the resident entry and any ghost of the key without adding a ghost;
  `Purge` empties all four lists and sets p = 0; `Resize(c')` evicts by
  REPLACE until |T1|+|T2| <= c', clamps p to c', and trims B1 then B2
  from their LRU ends until |L1| <= c' and |L1|+|L2| <= 2c'. delta uses
  floor division (p is an integer count) as hashicorp does (open
  question 2).

  Patent: US 6,996,676 B2, "System and method for implementing an
  adaptive replacement cache policy", Megiddo and Modha, assigned to IBM,
  filed 2002-11-14, granted 2006-02-07. Google Patents lists it as
  "Expired - Lifetime"; a 20-year term from filing ends 2022-11-14. (This
  is why PostgreSQL 8.0.x dropped ARC in 2005 and why hashicorp/golang-lru
  moved ARC into its own module `arc/v2`.) Patent pages could not be
  fetched from this session; the status was taken from search results
  quoting Google Patents and should be confirmed by the reviewer (open
  question 1). We implement only the 2003 algorithm, not later IBM work
  (CAR, CART, SARC). Not legal advice.
- **S3-FIFO**: J. Yang, Y. Zhang, Z. Qiu, Y. Yue, K. V. Rashmi, "FIFO
  queues are all you need for cache eviction", SOSP 2023, Algorithm 1.
  Small queue S = 10% of capacity (at least 1 when capacity >= 2), main
  queue M = the rest, ghost queue G holding up to |M| keys, per-entry
  frequency capped at 3. Insert: key in G goes to M, else to S. Evict
  from S: head with freq > 1 moves to M (freq reset), else goes to G
  (open question 4: the paper's text and libCacheSim's default
  threshold differ). Evict from M: head with freq > 0 is reinserted at
  the tail with freq - 1, else evicted. Capacity 1 uses M only.

## 4. Exported API

```go
type Policy uint8
const (PolicyLRU Policy = iota; PolicyARC; PolicyS3FIFO)
func (Policy) String() string

type Reason uint8
const (ReasonEvicted Reason = iota + 1; ReasonExpired; ReasonRemoved;
       ReasonReplaced; ReasonRejected)
func (Reason) String() string

type Options[K comparable, V any] struct {
    Policy  Policy
    MaxCost int64                       // 0: no cost bound; LRU only
    Cost    func(key K, value V) int64  // nil: every entry costs 1
    TTL     time.Duration               // 0: no expiry
    Now     func() time.Time            // nil: time.Now
    OnEvict func(key K, value V, reason Reason)
}

type Cache[K comparable, V any] struct{ ... }    // safe for concurrent use
func New[K comparable, V any](capacity int, opt *Options[K, V]) *Cache[K, V]
func (c *Cache[K, V]) Get(key K) (V, bool)
func (c *Cache[K, V]) Peek(key K) (V, bool)
func (c *Cache[K, V]) Contains(key K) bool
func (c *Cache[K, V]) Add(key K, value V) bool
func (c *Cache[K, V]) AddTTL(key K, value V, ttl time.Duration) bool
func (c *Cache[K, V]) Remove(key K) bool
func (c *Cache[K, V]) Len() int
func (c *Cache[K, V]) Cap() int
func (c *Cache[K, V]) Cost() int64
func (c *Cache[K, V]) Keys() []K
func (c *Cache[K, V]) Purge()
func (c *Cache[K, V]) Resize(capacity int) (evicted int)
func (c *Cache[K, V]) ResizeCost(maxCost int64) (evicted int)
func (c *Cache[K, V]) GetOrLoad(ctx context.Context, key K,
    load func(ctx context.Context, key K) (V, error)) (V, error)

type Unlocked[K comparable, V any] struct{ ... } // no lock
func NewUnlocked[K comparable, V any](capacity int, opt *Options[K, V]) *Unlocked[K, V]
// same methods as Cache except GetOrLoad
```

Rationale:

- **One type, policy as an option**, not `LRU`/`ARC`/`S3FIFO` types:
  callers switch policy by changing one field, the method set and docs
  exist once, and `lru.LRU` would stutter. Policy-specific knobs (S3-FIFO
  small ratio, ARC nothing) stay internal until a need is shown.
- **Naming of the two types**: the safe type takes the short name
  (`Cache`), because the easy choice should be the safe one (API.md:
  hard to misuse). The lock-free one is `Unlocked`, which says exactly
  what it lacks; golang-lru's `simplelru.LRU` and "Basic"/"Plain" say
  less. Its use case is embedding in a structure whose own mutex already
  guards cross-structure invariants (httpcache's byte total), where a
  second lock is pure overhead and invites lock-order bugs.
- **`New(capacity, opt)`**: capacity is the one required input (API.md
  constructor rule); everything else is optional with zero = default.
  Options are generic because `Cost` and `OnEvict` see K and V. No error
  return: the only invalid inputs are programmer errors (negative sizes,
  `MaxCost` with ARC/S3-FIFO, unknown policy) and panic with the reason,
  as `make` does for a negative length.
- **Add returns bool** ("the cache now holds it"), not golang-lru's
  "an eviction happened": the eviction is reported through `OnEvict`,
  and rejection is the case callers need to know about (a 70 MB value in
  a 64 MB cache).
- **One callback with a Reason** instead of `OnEvict` + `OnReject` +
  `OnExpire`: one place to release resources, and new reasons can be
  added (Reason is not an exhaustive enum; callers should have a
  default case).
- **ReasonReplaced reports the old value**, so values that own resources
  (file handles, GPU textures) can be released on overwrite.
- **`AddTTL(ttl <= 0)` means no expiry.** This is an explicit argument,
  not an options field, so the zero-means-default rule does not apply;
  `Add` is the default-TTL form.
- **`Keys` is a snapshot** with a per-policy documented order: for LRU
  it is exactly eviction order (least recently used first, as
  golang-lru); ARC and S3-FIFO have no single eviction order, so their
  list/queue order is documented as such.
- **`Resize`/`ResizeCost` return the eviction count**, matching
  golang-lru's `Resize`; the entries themselves go to `OnEvict`.
- **No `Get` prefix rule conflict**: `Get` here is the map operation, as
  in `sync.Map.Load`/`container` packages, not a getter; getters are
  `Len`, `Cap`, `Cost`.

### Zero values (decision)

The zero `Cache` and zero `Unlocked` are usable and equal to
`New(0, nil)`: PolicyLRU, capacity 0, default options. Capacity 0 means
**holds nothing** (every `Add` is rejected with `ReasonRejected`, `Get`
always misses), never "unbounded" and never "some default size". This
fails closed: a configuration value that is accidentally 0 disables
caching instead of removing the memory bound. `Resize` gives a zero cache
room, which makes `Unlocked` embeddable by value. Nil `*Cache` methods are
not part of the API.

## 5. Semantics shared by all policies

- Every method first removes expired entries (ReasonExpired), using a
  min-heap of deadlines kept only when some entry has one, so `Len`,
  `Keys` and `Get` are exact. Cost: O(log n) per expiring entry, paid once.
  The clock is read once per method call. No goroutine is started.
- `Add` of a resident key replaces the value (ReasonReplaced, old value),
  recomputes its cost, restarts its TTL and counts as a use. If the new
  cost is rejected, the old entry is still removed (reported Replaced),
  then the new one is reported Rejected: the cache never serves a value
  older than the caller's latest `Add` for that key.
- Eviction happens until both bounds hold: `Len <= Cap` and, when
  `MaxCost > 0`, `Cost <= MaxCost`. An entry whose cost alone exceeds
  `MaxCost`, or is negative, is rejected rather than flushing the cache.
- `Purge` and `Remove` report ReasonRemoved; ghosts are cleared.
- OnEvict events are queued during the operation and run after the state
  is consistent (and, for `Cache`, after unlocking), in the order the
  entries left, before the method returns.

## 6. Error model

No sentinels or typed errors are needed: lookups return `(V, bool)`,
`Add` returns bool, and invalid sizes or option combinations are
programmer errors that panic (documented on `New`, `Resize`,
`ResizeCost`). `GetOrLoad` returns either the loader's error unchanged
(callers match their own errors with `errors.Is`) or an error wrapping
`ctx.Err()` (`fmt.Errorf("lru: %w", ctx.Err())`) when the caller's
context ends first. Load errors are not cached.

## 7. Limits

The cache holds no untrusted encoded input; its limits are the bounds
the caller sets, and they are always enforced:

- Resident entries <= capacity; resident cost <= MaxCost (when set).
- Ghost keys (keys only, no values): ARC at most capacity (|B1|+|B2| <=
  c), S3-FIFO at most capacity*9/10. Callers with large keys should count
  that memory.
- `MaxCost` above math.MaxInt64/2 is clamped so sums cannot overflow.
- In-flight `GetOrLoad` calls are not bounded by the cache (one flight
  record per distinct key being loaded); the caller's concurrency bounds
  them.
- Keys chosen by an attacker: Go maps are hash-seeded per process, and
  every operation is O(1) amortised (O(log n) with TTL), so no input
  sequence is quadratic.

## 8. Concurrency

- `Cache`: all methods safe for concurrent use, one `sync.Mutex`. A
  later implementation may let S3-FIFO hits run under a read lock with an
  atomic counter; that is an optimisation, not an API promise.
- `Unlocked`: one goroutine, or under the caller's lock for every call.
- `Cost` and `Now` run under the lock and must not call the cache.
- `OnEvict` runs without the cache's lock on the calling goroutine and may
  call any method (re-entrancy allowed). A panic in it propagates to the
  caller; the cache is consistent; pending callbacks of that call are
  dropped.
- `GetOrLoad`: one load per key at a time. The loader runs on its own
  goroutine with a context that keeps the first caller's values
  (`context.WithoutCancel` + its own cancel) and is cancelled when the
  last waiter leaves. A generation counter bumped by `Add`, `Remove`,
  `Purge` (for the key) decides whether the result is stored. A panic in
  load is recovered (review 1, open question 6 settled): the starting
  caller panics with a `*PanicError` (value and stack), other waiters get
  it as their error, nothing is stored; `runtime.Goexit` gives
  `ErrLoadExited`.

## 9. Conformance plan

There is no standard. Three references:

1. **Paper pseudocode as executable models.** `model_test.go` holds
   deliberately naive models (slices, O(n) operations) transcribed from
   section 3: LRU, ARC (Figure "ARC(c)", cases I-IV verbatim, extensions
   from section 3 marked), S3-FIFO (Algorithm 1). Every random and fuzz
   sequence (section 10) runs the real cache and the model in lockstep.
2. **hashicorp/golang-lru ARC traces.** `testdata/arcref/` is a separate
   Go module (own `go.mod`, ignored by `go build ./...` because it is
   under testdata) pinning `github.com/hashicorp/golang-lru/arc/v2
   v2.0.7` (MPL-2.0). Its `main.go`, written by us, replays scripts
   (the paper's worked examples, scan/loop/zipf patterns, 200 seeded
   random scripts over 4-64 keys with capacities 1-16) and records per
   step: op, key, hit/miss, `Keys()` (T1 then T2), and `Len`, as JSON
   lines in `testdata/arc_traces.jsonl`. `go test` replays the file with
   no network. We copy no code, only record outputs. Regenerate with
   `cd testdata/arcref && go run . > ../arc_traces.jsonl`.
   Known divergences, from reading its behaviour against the paper: in
   case IV it always demotes the REPLACE victim to a ghost and trims
   ghosts by |B1| > c - p and |B2| > p, where the paper deletes the LRU
   of T1 without a ghost when |L1| = c and trims by |L1| = c and
   |L1|+|L2| = 2c. Steps where the traces differ must be listed in
   `testdata/arc_divergences.txt` with the paper clause that our result
   follows; any unlisted difference fails the test.
3. **libCacheSim S3-FIFO** (github.com/1a1a11a/libCacheSim; the
   `develop` branch is Apache-2.0, the older `master` branch GPL-3.0; we
   run it as an external program and record only miss counts and
   per-request hit/miss on our own generated request files, no code or
   upstream traces). Gated by `RADLIB_LIBCACHESIM=/path/to/cachesim`;
   recorded results are kept in `testdata/s3fifo_ref.txt` so the default
   test is hermetic. otter (Apache-2.0) is a second, Go reference for
   behaviour comparison only.

LRU needs no external reference beyond the model.

## 10. Property and fuzz plan

Properties, after every operation, for every policy, with and without
TTL and cost:

- `Len() <= Cap()`; `Cost() <= MaxCost` when set; `Len() == len(Keys())`;
  ghost sizes within section 7; ARC: 0 <= p <= c and the four list
  invariants of the paper (|T1|+|B1| <= c, |T1|+|T2|+|B1|+|B2| <= 2c, and
  when |T1|+|T2| < c then B1 and B2 are empty).
- The entry set, `Keys()` order, every `Get` result and the exact OnEvict
  sequence (key, value, reason) equal the naive model's.
- Expiry: with a fake clock, no method ever returns an entry at or after
  its deadline; every entry added leaves exactly once via OnEvict or is
  still present (conservation check).
- Concurrency (`-race`): many goroutines mixing all methods and
  `GetOrLoad` on a small key space; the loader for each key never runs
  twice concurrently; OnEvict calling back into the cache does not
  deadlock; cancelled waiters return promptly.

Fuzz target `FuzzOps(data []byte)`: the first bytes choose policy,
capacity (0-16), MaxCost and TTL; the rest decode into operations
(Add/AddTTL/Get/Peek/Contains/Remove/Purge/Resize/ResizeCost/Keys/clock
advance) over 32 keys with small costs, run against the model with the
property checks above. Seed corpus: the ARC trace scripts and the
paper's examples.

## 11. Comparison with Go packages (API ideas only; no code copied)

- **hashicorp/golang-lru v2** (MPL-2.0): `lru.Cache`, `simplelru.LRU`,
  `TwoQueueCache`, `arc/v2.ARCCache`, `expirable.LRU`. Separate types
  per policy and constructors returning errors for size <= 0. We take
  `Get/Peek/Contains/Add/Remove/Keys/Purge/Resize` names and the
  oldest-first `Keys` order; we differ in one type with a policy option,
  capacity 0 = holds nothing, callbacks outside the lock (golang-lru
  calls its evict callback under the lock in the plain LRU, a
  re-entrancy hazard), and TTL on every policy.
- **dgraph-io/ristretto**: cost-based admission (TinyLFU), async sets
  that may be dropped, `OnEvict`/`OnReject`. Our `Add` is synchronous and
  exact; `ReasonRejected` covers OnReject.
- **maypok86/otter** (Apache-2.0): S3-FIFO in v1, builder options,
  per-entry TTL with a timer wheel, high concurrency. We share the
  policy choice, not the builder style (API.md forbids functional
  options).
- **Yiling-J/theine-go** (MIT): W-TinyLFU, loading cache with
  singleflight. Informs `GetOrLoad`.
- **golang.org/x/sync/singleflight**: `Do`/`DoChan`/`Forget`. We fold it
  into the cache to get the stale-load generation check and per-caller
  context, which a separate singleflight cannot see.
- **golang/groupcache/lru**: minimal LRU with `OnEvicted`; zero `MaxEntries`
  there means unbounded, which we deliberately do not copy.

## 12. net/httpcache note (no change made)

`net/httpcache.MemoryStore` keeps its own `container/list` LRU bounded by
bytes (`MaxBytes`, entry size estimate, rejection above MaxBytes/8,
front = most recent, `Get` promotes). It could later embed
`lru.Unlocked[string, *memEntry]` under its existing mutex with
`Cost: entrySize`, `MaxCost: MaxBytes`, keeping its MaxBytes/8 check
before `Add` and adjusting cost in `UpdateMeta` by remove + add. Behaviour
would be identical for LRU. `DiskStore` (mtime LRU on files) is out of
scope. This is only a note; httpcache is not touched and must not depend
on lru while lru is experimental (API.md).

## 13. Open questions for the reviewer / Library Manager

1. ARC patent: confirm US 6,996,676 expiry (and that no live IBM patent
   covers the 2003 algorithm as specified) from the USPTO record;
   patents.google.com was not reachable from this session.
2. ARC delta: floor division (as hashicorp) or rounding? Floor keeps p an
   integer and matches the reference traces; the paper writes real
   division.
3. Should MaxCost be allowed with S3-FIFO in v0.1 (byte-sized queues as
   libCacheSim does), or stay LRU-only until a reference trace exists?
4. S3-FIFO promotion threshold from S to M: Algorithm 1 as printed
   (freq > 1) or libCacheSim's default; we propose matching whichever the
   recorded libCacheSim runs use, documented.
5. Hit/miss counters (`Stats() Stats`) now or later? Cheap but adds API
   that must be kept forever.
6. GetOrLoad panic policy: crash (proposed, honest) versus recover and
   return a `*PanicError` to all waiters.
7. Keep `Unlocked` at all? It exists for embedding under a caller's lock
   (httpcache); if the reviewer prefers one type, it can be dropped before
   implementation.
8. Third policy: S3-FIFO (proposed) versus 2Q (hashicorp has it, older,
   needs two ratios) versus deferring both.

## Pick-up notes (paused 2026-12-09 5:30 AM CST)

Josh paused large feature work, sketch/* toolkit packages included (Library Manager, 2026-12-09). Stage: API sketch only; nothing implemented. Not yet sent to the Library Manager for approval.

**Done.** First sketch (fafb590), meets the documentation gate. Independent review was started and cut off by a usage limit before a verdict.

**Next.** Restart the review (questions to press: one type with a Policy field vs separate types, per-policy semantics of Keys/Peek/Resize, ARC per the FAST'03 paper, S3-FIFO per the SOSP'23 paper, GetOrLoad races, OnEvict ordering, package name lru vs cache). Then revise and send to the Library Manager.

**Open questions.** Patent US6996676 expiry from the USPTO record (only search results seen); ARC step floor vs real division; MaxCost with S3-FIFO; stats now or later; panic in load: crash or error; keep Unlocked; S3-FIFO vs 2Q.
