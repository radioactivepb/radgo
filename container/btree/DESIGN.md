# storage/btree: design sketch

Status (2026-12-09): stage 1 sketch. Stub API builds; nothing is
implemented. Branch `sketch/btree`.

## Purpose

A generic in-memory ordered map and set: O(log n) lookups and updates,
ordered iteration with Go 1.23 iterators, nearest-key queries
(floor/ceiling), positional access (select/rank), and O(1) copy-on-write
clones so a writer can hand consistent snapshots to readers. Typical
users: interval and timeline indexes, editor decoration/marker tables,
schedulers (DeleteMin), LRU/TTL indexes, sorted views in UI lists,
percentiles.

## Scope

- `Map[K, V]` with a caller comparator `func(a, b K) int`, and `Set[K]`
  (a `Map[K, struct{}]`, so zero bytes per value).
- Constructors for `cmp.Ordered` keys using `cmp.Compare`.
- Get/Has/Set/Delete/Len/Clear, Min/Max/DeleteMin/DeleteMax,
  Floor/Ceiling/Lower/Higher.
- Iterators: All, Backward, Keys, Values, Range/RangeBackward with
  inclusive, exclusive or open bounds, Ascend/Descend from a pivot.
- Rank operations: Select(i), Rank(k), Count(lo, hi), from subtree
  counts kept in every node.
- Lazy copy-on-write Clone.
- Defined semantics for mutation during iteration (snapshot).

## Non-goals

- Persistence, transactions, byte-string keys on disk: that is
  storage/kv.
- Concurrent mutation (no internal locks). Callers lock, or use one
  writer plus clones for readers.
- Duplicate keys (multimap). Callers use a composite key, or a slice
  value.
- Node free lists / pooling (google/btree `FreeList`): the GC handles
  nodes; revisit only if benchmarks show allocation dominates.
- A stateful cursor type. Nearest-key queries plus `iter.Pull` on the
  iterators cover it (see open questions).
- Bulk load and set algebra (union/intersection) in v0.1; see open
  questions.

## Standard

None. A B-tree as in Cormen, Leiserson, Rivest, Stein, *Introduction to
Algorithms*, 3rd ed., ch. 18 (minimum degree t, proactive split on the
way down, merge/borrow on delete), with order-statistic augmentation as
in ch. 14.1 applied to B-tree nodes.

## Package documentation

`doc.go` is the planned package documentation in full (purpose, when
to use it and when not, quick start, keys and values, errors and
panics, cost, iteration and mutation, zero values, concurrency). It and
the godoc on each identifier are written to be read alone, with no
other package or this file needed; `example_test.go` gives each main
use with its expected output in a comment.

## Exported API

```go
const DefaultDegree = 32; const MinDegree = 2; const MaxDegree = 1024

type Options struct{ Degree int } // zero = DefaultDegree

type Bound[K any] struct{ /* unexported */ }   // zero = unbounded
func Inclusive[K any](key K) Bound[K]
func Exclusive[K any](key K) Bound[K]
func Unbounded[K any]() Bound[K]
func (Bound[K]) Key() (K, bool)
func (Bound[K]) IsInclusive() bool
func (Bound[K]) IsUnbounded() bool

type Map[K, V any] struct{ /* unexported */ }
func New[K, V any](compare func(a, b K) int, opt *Options) *Map[K, V]
func NewOrdered[K cmp.Ordered, V any](opt *Options) *Map[K, V]
func (m *Map[K, V]) Len() int
func (m *Map[K, V]) Get(key K) (V, bool)
func (m *Map[K, V]) Has(key K) bool
func (m *Map[K, V]) Set(key K, value V) (old V, replaced bool)
func (m *Map[K, V]) Delete(key K) (old V, deleted bool)
func (m *Map[K, V]) Clear()
func (m *Map[K, V]) Min() (K, V, bool)       // Max same
func (m *Map[K, V]) DeleteMin() (K, V, bool) // DeleteMax same
func (m *Map[K, V]) Floor(key K) (K, V, bool) // Ceiling, Lower, Higher same
func (m *Map[K, V]) Select(i int) (K, V)     // panics out of range
func (m *Map[K, V]) Rank(key K) int
func (m *Map[K, V]) Count(lo, hi Bound[K]) int
func (m *Map[K, V]) All() iter.Seq2[K, V]
func (m *Map[K, V]) Backward() iter.Seq2[K, V]
func (m *Map[K, V]) Keys() iter.Seq[K]
func (m *Map[K, V]) Values() iter.Seq[V]
func (m *Map[K, V]) Range(lo, hi Bound[K]) iter.Seq2[K, V]
func (m *Map[K, V]) RangeBackward(lo, hi Bound[K]) iter.Seq2[K, V]
func (m *Map[K, V]) Ascend(pivot K) iter.Seq2[K, V]  // keys >= pivot, up
func (m *Map[K, V]) Descend(pivot K) iter.Seq2[K, V] // keys <= pivot, down
func (m *Map[K, V]) Clone() *Map[K, V]

type Set[K any] struct{ /* unexported */ }
func NewSet[K any](compare func(a, b K) int, opt *Options) *Set[K]
func NewOrderedSet[K cmp.Ordered](opt *Options) *Set[K]
// Len, Has, Add(k) bool, Delete(k) bool, Clear, Min, Max, DeleteMin,
// DeleteMax, Floor, Ceiling, Lower, Higher (all (K, bool)), Select(i) K,
// Rank, Count, All/Backward/Range/RangeBackward/Ascend/Descend
// (iter.Seq[K]), Clone.
```

### Rationale

- **Names.** `btree.Map`, `btree.Set` (no stutter). API.md's "no
  `Get`" rule is about property getters; `Get(key)`/`Set(key, v)` on a
  keyed container is the common idiom (`kv.Bucket.Get`, google/btree
  `Get`, tidwall `Map.Get`/`Set`).
  `Delete` matches `kv.Bucket.Delete` and the `maps`/`delete` builtin.
  `All`/`Backward`/`Keys`/`Values` match `maps.All`, `slices.Backward`,
  `maps.Keys`, `maps.Values`. `Clone` matches `maps.Clone` and
  google/btree. text/buffer's word "Snapshot" means an immutable
  version type; Clone here returns a mutable, independent map, so it
  keeps the different name.
- **Set returns (old, replaced).** One descent answers "was it there"
  and gives the old value back (needed for refcounts, size accounting).
  `Delete` returns the removed value for the same reason.
- **Bounds as a value type** rather than eight method variants
  (google/btree has AscendRange, AscendGreaterOrEqual, AscendLessThan,
  Descend...). The zero `Bound` is unbounded, so `Bound[K]{}` works
  where type inference cannot help. `Ascend`/`Descend` stay as the two
  common shorthands (pivot inclusive, matching google/btree's
  AscendGreaterOrEqual/DescendLessOrEqual).
- **Nearest-key queries** return (K, V, bool), not an iterator, because
  "the one key at or before t" is the common use (timelines, interval
  starts).
- **Select panics out of range** (API.md: out-of-range index is a
  programmer error, as with slices). `Rank` never panics: it counts keys
  `< key` whether or not present.
- **Constructors**: `New(compare, opt)` puts the required comparator
  first and options last (API.md `New(required, opt *Options)`).
  `NewOrdered` needs no comparator. One `Map` type for both, rather
  than a separate `OrderedMap[K cmp.Ordered]`, so callers and helper
  functions see one type; the cost is an indirect call per comparison
  (google/btree's `BTreeG` and tidwall/btree make the same trade).

### Subtree counts (rank operations): always on

Every node stores `count`, the number of keys in its subtree.

- Memory: one `int` per node, i.e. 8 bytes per 31 to 63 keys at the
  default degree: under 0.3 bytes per key.
- Time: an insert or delete changes `count` on each node of its root
  path, log_t(n) nodes (3 to 4 for a million keys at t=32). Those nodes
  were just visited on the way down, so they are in cache; the update is
  one add each on the way back up. A replace (`Set` of an existing key)
  or a delete of an absent key leaves counts unchanged; the recursive
  descent returns whether the size changed, and counts are adjusted only
  then, so no second pass is needed. Splits and merges recompute the
  count of the two nodes involved from their children (O(t)), which
  they already touch.
- With copy-on-write the root path is copied before writing anyway, so
  counts add no extra copies.
- In return: `Select`, `Rank` and `Count(lo, hi)` in O(log n) instead
  of O(n), and `Range` could later report its size cheaply.

Expected overhead on insert/delete is a few percent; the benchmark plan
measures it against a count-free build tag variant used only in the
benchmark. If it exceeds about 10% the reviewer may prefer an
`Options.NoRank` flag (see open questions); the default stays on
because a zero option must mean the more capable map and adding it later
would be awkward for maps already in use.

### Copy-on-write Clone

As in google/btree: each map holds an ownership token (`*owner`); a node
records the token of the map that created it. A write descends the root
path and, at each node whose token is not the map's, copies the node
(keys, values, child pointers; children stay shared) and stamps it with
the map's token. `Clone` gives both the original and the copy fresh
tokens, so every existing node becomes shared and immutable; O(1).
Values are copied by assignment (no deep copy).

### Mutation during iteration: snapshot semantics

Choices considered:

1. Undefined (kv.Cursor, google/btree "do not modify"): cheapest, but
   the natural `for k := range m.All() { if f(k) { m.Delete(k) } }`
   silently skips or repeats keys.
2. Panic on detected modification (Java `ConcurrentModificationException`):
   needs a version check per step and turns a common pattern into a
   crash.
3. Snapshot: the iteration sees the map as of its start.

Chosen: 3, built on the copy-on-write machinery at near-zero cost when
unused. Each iterator, on start, increments an atomic `active` counter
and sets an atomic `pinned` flag; on finish (including `break`, a panic
in the loop body, or the `iter.Pull` stop function) it decrements
`active` in a defer. Every mutating method checks: if `active > 0 &&
pinned`, give the map a new owner token (exactly as Clone does for
itself) and clear `pinned`. The iterator keeps walking the old nodes,
which the map now treats as shared and copies before writing. So:

- no mutation during iteration: two atomic ops per iteration, nothing
  else;
- mutations during iteration: at most one token swap per iteration
  start, then the usual copy-on-write cost for the paths written, which
  ends once those paths are owned again;
- concurrent readers iterating remain race-free (only atomics are
  written by readers).

An abandoned `iter.Pull` iterator (stop never called) keeps `active`
above zero: still correct, but every later iteration-plus-write pays a
token swap. Documented.

### Zero value

A zero `Map` has a nil comparator. An empty tree needs no comparisons,
so every read method works on it and reports it empty; methods that add
keys (`Set`, `Set.Add`) panic with "btree: Map not created with New"
(planned message). Making the zero map fully usable would need the
comparator chosen at first use: a type switch on built-in kinds misses
named types (`type ID int`), and reflection costs on every call and is
not generic-clean. API.md allows "use New" for this case. A nil `*Map`
is not usable. A Map must not be copied by value (it holds atomics; vet's
copylocks check reports copies).

### Error model

No errors are returned: nothing here reads untrusted input or can fail
at runtime except by programmer error. Panics, each named in the doc
comment: nil comparator, `Options.Degree` out of range (non-zero and
outside 2..1024), adding to a zero Map/Set, `Select` index out of range.
No sentinel errors.

### Limits

No untrusted input is decoded, so no `DefaultMax…` limits. Size is
bounded by memory; `Len` is an `int`. Height is at most
log_t((n+1)/2)+1, so recursion depth is about 6 for 10^9 keys at t=32
(no depth limit needed). Degree is capped at 1024 so a node's slices
stay under a few tens of KB for small keys. An inconsistent comparator
can misplace keys but cannot cause a loop or out-of-bounds access:
every descent is bounded by the height and every in-node search by the
node's length.

### Concurrency

Not safe for concurrent mutation. Concurrent reads (including
iteration) are safe when no goroutine mutates: reads write only the two
atomics. `Clone` counts as a mutation of its receiver; afterwards the
original and the clone are fully independent (no shared mutable state;
shared nodes are immutable to both), so one goroutine can mutate the
original while others read the clone. Comparators may be called
concurrently.

### Implementation notes (for stage 2)

- Node layout: parallel `keys []K` and `vals []V` slices (searching
  touches only keys; `Set` uses `V = struct{}` with no storage), and
  `children []*node`. Slices allocated at full capacity 2t-1 on
  creation to avoid regrowth.
- In-node search: binary search with the comparator; linear scan for
  t ≤ 8 if benchmarks favour it.
- Insert with proactive splitting (single pass down); delete with
  CLRS's proactive borrow/merge so it is also single-pass.
- An unexported `check()` (as `storage/kv` has `check.go`) verifies all
  invariants; tests call it after every operation.

## Conformance plan

No standard and no external suite. Correctness comes from:

1. **Model-based tests** against a reference model: a sorted `[]entry`
   kept with `slices.BinarySearchFunc` and `slices.Insert/Delete`.
   Random operation sequences (all mutating ops, all queries) over small
   key spaces (to force replacements and misses) and large ones, for
   degrees 2, 3, 4, 8, 32 and 1024, checking every return value against
   the model.
2. **Invariant checker** after every operation in tests: keys strictly
   increasing within nodes and across subtrees (via the comparator);
   every non-root node holds t-1..2t-1 keys; inner nodes have
   len(keys)+1 children; all leaves at the same depth; `count` equals
   the real subtree size; `Len` equals root count; `len(keys) ==
   len(vals)`; nodes owned by the map are reachable only from that map
   (checked by walking all live clones).
3. **Iteration order** compared with `sort.Slice` /
   `slices.SortFunc` of the inserted keys for every iterator and range,
   with every combination of bound kinds, including empty and inverted
   ranges, and early `break` (yield returning false must stop at once).
4. **Snapshot semantics**: mutate inside each iterator kind and check
   the yielded sequence equals the model at iteration start; nested
   iterations; `iter.Pull` with and without stop.
5. **Clone isolation**: clone, then mutate both sides independently,
   comparing each with its own model; chains and trees of clones.
6. **Comparator abuse**: a randomly inconsistent comparator must not
   hang or panic (timeout-guarded test).

Nothing vendored; no testdata licence needed. The README Testing row
will read: "Random operation sequences against a sorted-slice model at
degrees 2 to 1024 with the invariant checker (fill, order, subtree
counts, ownership) after every step; every iterator and range checked
against sort order; mutation during iteration and clone isolation;
fuzzed."

## Fuzz plan

`FuzzMap(data []byte)`: the first byte picks the degree (2..9, or 32);
the rest is an op stream (op byte + 1 to 2 key bytes, value = op index),
capped at 4096 ops. Ops: Set, Delete, Get, Floor/Ceiling/Lower/Higher,
DeleteMin/Max, Select/Rank/Count, Range with random bounds, Clear,
Clone (up to 8 live clones, each with its own model), switch the active
map among the clones, and "mutate during iteration" (start an iterator,
apply the next k ops mid-loop, verify the yielded keys against the
model at start). Each op is checked against the model and the invariant
checker runs after each. `FuzzSet` the same over `Set[uint16]`. Seed
corpus: a few hand-written streams that hit splits, root collapse and
merges at degree 2.

## Benchmarks (plan)

- `Set` (random, sequential), `Get` (hit, miss), `Delete`, `All` per
  key, `Range` of 100 keys, `Floor`, `Select`, `Clone`+first write, for
  n = 10^3, 10^5, 10^6, keys `int` and `string`, degrees 8, 16, 32, 64.
- Against `map[K]V` + `slices.Sort` of keys (the usual alternative):
  insert-all then iterate in order, and interleaved insert/ordered
  read.
- google/btree (`BTreeG`, degree 32) and tidwall/btree numbers run on
  the same machine in a scratch module outside the repo and recorded in
  this file as notes only; no dependency is added.
- The default degree (32) is confirmed or changed from these numbers
  before the package leaves experimental.

## Comparison with well-known Go packages (API ideas only)

- **google/btree** (`BTreeG[T]`, Apache-2.0): items are whole values
  with a `LessFunc`; map use needs a key/value item type. Callback
  iteration (`Ascend*`/`Descend*` x range/greater/less: 8 methods);
  `ReplaceOrInsert`; lazy COW `Clone`; `FreeList`; no rank; mutation
  during iteration undefined. We take: degree semantics, COW token
  design, Clone name. We differ: Map/Set split, Go iterators, `Bound`
  values, rank, snapshot iteration.
- **tidwall/btree** (`Map[K ordered, V]`, `BTreeG[T]`, MIT):
  ordered-key Map with zero value usable (ordered constraint only),
  `GetAt`/`DeleteAt` rank ops, `Copy` (COW), optional internal locking,
  bulk `Load`, hint-based search paths. We take: rank ops on by default,
  Map type with separate keys/values. We differ: comparator-based
  general Map, no internal locks, no hints.
- **emirpasic/gods treemap** (red-black, `interface{}` era): Floor/
  Ceiling naming (Java `NavigableMap`), which we follow, including
  Lower/Higher.
- **Java `TreeMap`/`NavigableMap`**: floor/ceiling/lower/higher,
  sub-map views with inclusive flags (our `Bound`).

## Open questions for the reviewer / Library Manager

1. Package name `btree` names the implementation; alternatives
   `ordered` (`ordered.Map`) or `sorted`. `btree` matches google and
   tidwall and leaves room for other structures; keep?
2. Rank always on (recommended) vs an `Options.NoRank` flag if the
   benchmark shows >10% insert/delete cost.
3. Snapshot iteration semantics (recommended) vs documenting it as
   undefined like `kv.Cursor`. Snapshot costs two atomics per iteration.
4. `DefaultDegree = 32` pending benchmarks; should the default depend
   on key size (tidwall varies node size)?
5. Add in a later step: `Update(key, func(old V, ok bool) (V, bool))`
   upsert in one descent; `DeleteRange(lo, hi)`; bulk `Load` from sorted
   input in O(n); `Union`/`Intersect` for sets; a read-only `View` type
   for clones handed to readers.
6. Should a stateful `Cursor` (as `kv.Cursor`: First/Last/Seek/Next/Prev)
   be added for callers who need to step back and forth, or is
   `iter.Pull` plus Floor/Higher enough?
7. `Select` panics out of range; `(K, V, bool)` would be friendlier but
   breaks the slice-index convention API.md describes. Confirm.

## Pick-up notes (paused 2026-12-09 5:30 AM CST)

Josh paused large feature work, sketch/* toolkit packages included (Library Manager, 2026-12-09). Stage: API sketch only; nothing implemented. Not yet sent to the Library Manager for approval.

**Done.** First sketch (edfe41a), meets the documentation gate. Independent review was started and cut off by a usage limit before a verdict.

**Next.** Restart the review (press on: snapshot semantics during iteration and its atomics cost, Clone as a mutation of the source, panics vs errors per API.md, always-on rank, naming). Then revise and send to the Library Manager.

**Open questions.** Package name btree vs ordered/sorted; Options.NoRank if rank costs >10%; snapshot vs undefined mutation during iteration; DefaultDegree 32; later Update/DeleteRange/bulk Load/set ops/View; Cursor type; Select panic vs (K, V, bool).

## Pick-up notes (paused 2026-12-09 5:50 AM CST)

Josh paused new toolkit packages and asked to save tokens. The builder was stopped mid-revision; its uncommitted work is committed as is (builds, vets). The full list of review findings to finish is in the foreman session; the revision applies the latest review (see the findings section above if present).
