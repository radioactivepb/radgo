// Package btree is a generic in-memory ordered map and set kept in a
// B-tree: lookups, inserts and deletes in O(log n), ordered iteration with
// Go iterators, nearest-key queries, positional (rank) access, and O(1)
// copy-on-write clones for snapshots.
//
// EXPERIMENTAL, WORK IN PROGRESS: this package is an API sketch. Its
// functions are unimplemented: they panic with "btree: unimplemented"
// (see Status below). Do not use it yet.
//
// Map.Update and DeleteRange, mentioned below, are not in the API yet; see
// Status.
//
// # When to use it
//
// Use a [Map] or [Set] when keys must stay sorted while they change: you
// need them in order, the key nearest a given one ("the event at or
// before time t"), a key range, the smallest or largest key, or the i-th
// key, interleaved with inserts and deletes.
//
// Do not use it when:
//
//   - you only look keys up by equality: a built-in map is faster and
//     simpler;
//   - the keys are built once and then only read: a sorted slice with
//     [slices.BinarySearch] uses less memory and is faster;
//   - you need order only once, at the end: fill a built-in map, then
//     sort its keys with [slices.Sorted]([maps.Keys](m));
//   - you only ever take the smallest item: [container/heap] is lighter;
//   - the data must survive a restart or exceed memory: use the
//     storage/kv package in this module, an on-disk store with
//     transactions.
//
// # Quick start
//
//	m := btree.NewOrdered[string, int](nil) // nil: default options
//	m.Set("carol", 3)
//	m.Set("alice", 1)
//	m.Set("bob", 2)
//
//	v, ok := m.Get("bob") // 2, true
//
//	for k, v := range m.All() { // alice 1, bob 2, carol 3
//		fmt.Println(k, v)
//	}
//
//	// Keys from "b" (inclusive) to the end: bob 2, carol 3.
//	for k, v := range m.Range(btree.Inclusive("b"), btree.Unbounded[string]()) {
//		fmt.Println(k, v)
//	}
//
//	k, _, ok := m.Floor("bz") // "bob", true: largest key <= "bz"
//
// For keys that are not numbers or strings, or for a different order,
// pass a comparator: btree.New[Point, string](comparePoints, nil).
//
// [Map] maps keys to values and [Set] holds keys. Both are ordered by a
// comparator, func(a, b K) int, that returns a negative number when a
// sorts before b, zero when they are equal and a positive number when a
// sorts after b, as [cmp.Compare] and [strings.Compare] do. [New] and
// [NewSet] take a comparator; [NewOrdered] and [NewOrderedSet] use
// [cmp.Compare] for keys of a [cmp.Ordered] type, so floating-point NaN
// keys are equal to each other and sort first. Keep maps and sets as
// pointers (*Map, *Set), as the constructors return them; a Map value
// must not be copied.
//
// # Keys and values
//
// Keys and values are stored by assignment, as in a built-in map: a
// pointer, slice or map key or value is shared with the caller, not
// copied. Never change a stored key in a way that changes how the
// comparator orders it (for example through a pointer key); the map
// would then answer wrongly. Methods that return keys and values return
// them by assignment too.
//
// When a key equal to a stored one is set or added again, the map keeps
// the key it already has and changes only the value. This matters only
// when equal keys can be told apart (a case-insensitive comparator, or
// +0 and -0); a built-in map stores the new key instead.
//
// # Errors and panics
//
// No function returns an error; nothing here can fail except by
// programmer error. These panic, each saying so in its documentation: a
// nil comparator; an [Options.Degree] out of range; [Map.Set],
// Map.Update (when it would add a key) or [Set.Add] on a zero Map or
// Set; [Map.Select] or [Set.Select] with an index out of range; and an
// Update callback that changes the map.
//
// A panic in the comparator, or in an Update callback, leaves the map
// unchanged: every method makes all its comparator and callback calls
// before it changes anything. The panic reaches the caller as usual.
//
// # Operations and cost
//
// With n keys and degree t (see [Options.Degree]):
//
//   - Get, Has, Set, Update, Delete, Floor, Ceiling, Lower, Higher, Min,
//     Max, DeleteMin, DeleteMax: O(log n) comparisons.
//   - Select, Rank and Count: O(log n); every node keeps the number of
//     keys in its subtree.
//   - DeleteRange: O(log n) comparisons and O(k log n) other work for k
//     removed keys.
//   - All, Backward, Keys, Values: O(1) to start, O(1) amortised per key.
//     Range, Ascend and Descend: O(log n) to find the first key. A step
//     after the map has changed costs O(log n) (see below).
//   - Clone: O(1). Afterwards the first write to each shared node copies
//     it, so a write costs at most O(t log n) extra until the path it
//     touches is unshared again.
//   - Len and Clear: O(1).
//
// # Iteration and mutation
//
// Iteration is live, like ranging over a built-in map, but in order and
// fully defined. The loop body may change the map it is ranging over
// (Set, Update, Delete, DeleteRange, Clear, ...). Each step yields the
// next key after the last one yielded (before it, for backward
// iterators) in the map as it is at that step, with its current value.
// So:
//
//   - every key that is in the map for the whole iteration is yielded
//     exactly once;
//   - no key is yielded twice, and keys come strictly in order;
//   - a key deleted before the iteration reaches it is not yielded;
//   - a key added ahead of the iteration (after the last yielded key in
//     its direction, and inside its range) is yielded; one added behind
//     it is not.
//
// To iterate over a fixed snapshot instead, range over a clone:
// for k, v := range m.Clone().All(). That costs O(1) up front, plus
// copies of the nodes the original writes afterwards.
//
// Iterators write nothing to the map. A step after any change re-finds
// its place by key in O(log n); steps with no change in between cost
// O(1) amortised. An iterator starts when it is first ranged over (for
// [iter.Pull], at the first call to next, not at Pull) and ends when the
// keys run out, the loop breaks, or the iter.Pull stop function is
// called. An iterator that is never finished holds no lock and no
// resource of the map; an unfinished iter.Pull iterator holds only what
// iter.Pull itself holds until stop is called. An iterator value may be
// ranged over again; each run starts afresh.
//
// # Zero values
//
// A zero Map or Set is an empty map with no comparator. Every read method
// works and reports it empty; Delete, DeleteMin, DeleteMax, DeleteRange
// and Clear do nothing and report that nothing was removed; Clone
// returns another zero Map or Set. Map.Set, Map.Update when it would add
// a key, and Set.Add panic. Use the constructors. A nil *Map or *Set is
// not usable.
//
// # Concurrency
//
// The mutating methods are Map.Set, Map.Update, Set.Add, Delete,
// DeleteRange, DeleteMin, DeleteMax and Clear; every other method,
// Clone and iteration included, is a read.
//
// A Map or Set is not safe for concurrent mutation: a mutation must not
// run at the same time as any other call on the same map. Any number of
// reads may run at the same time while no mutation does; reads write
// nothing that another read uses. With a [sync.RWMutex], take the read
// lock for reads (Clone included) and the write lock for mutations.
//
// A clone is independent of the map it was cloned from: one goroutine may
// change the original while others read or change the clone, with no
// lock between them. Comparators may be called from several goroutines
// at once and must not change state that affects ordering.
//
// # Relation to other packages
//
// The standard library's container/heap and container/list are the
// other in-memory containers; this package adds the ordered map and
// set. storage/kv keeps ordered []byte keys in on-disk copy-on-write
// B+tree pages inside transactions; this package is for in-memory keys
// of any type with no persistence. text/buffer's piece tree is a private
// persistent AVL tree indexed by byte position, not by key; nothing here
// replaces it.
//
// # Status
//
// Experimental: API sketch only; nothing is implemented, and no stub
// silently does nothing. Every Map and Set method that reads or changes
// the tree panics with "btree: unimplemented" (Set's methods call Map's);
// no function returns an error. Implemented: New, NewOrdered, NewSet,
// NewOrderedSet, Map.Len and Set.Len (always 0, since nothing can be
// added), Inclusive, Exclusive, Unbounded and the Bound methods. Tests against
// a sorted-slice model, race-tested concurrency tests and a fuzz target
// are planned; the default degree is to be confirmed by benchmarks.
// Map.Update and DeleteRange, described above, are not in the sketch's
// API yet.
package btree
