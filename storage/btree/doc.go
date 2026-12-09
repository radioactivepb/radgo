// Package btree is a generic in-memory ordered map and set kept in a
// B-tree: lookups, inserts and deletes in O(log n), ordered iteration with
// Go iterators, nearest-key queries, positional (rank) access, and O(1)
// copy-on-write clones for snapshots.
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
// keys are equal to each other and sort first.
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
// # Errors and panics
//
// No function returns an error; nothing here can fail except by
// programmer error. These panic, each saying so in its documentation:
// a nil comparator, an [Options.Degree] out of range, adding a key to a
// zero Map or Set, and [Map.Select] or [Set.Select] with an index out of
// range.
//
// # Operations and cost
//
// With n keys and degree t (see [Options.Degree]):
//
//   - Get, Has, Set, Delete, Floor, Ceiling, Lower, Higher, Min, Max,
//     DeleteMin, DeleteMax: O(log n) comparisons.
//   - Select, Rank and Count: O(log n); every node keeps the number of
//     keys in its subtree.
//   - All, Backward, Keys, Values: O(1) to start, O(1) amortised per key.
//     Range, Ascend and Descend: O(log n) to find the first key.
//   - Clone: O(1). Afterwards the first write to each shared node copies
//     it, so a write costs at most O(t log n) extra until the path it
//     touches is unshared again.
//   - Len and Clear: O(1).
//
// # Iteration and mutation
//
// An iterator walks the map as it was when the iteration started: the
// loop body may Set, Delete or Clear the map it is ranging over, and the
// loop still sees every key that was present at the start, once, in
// order, with the value it had then, and none of the keys added after.
// If nothing is changed during the iteration this costs nothing beyond
// the walk; the first change while an iteration is in progress makes the
// map copy the nodes it writes from then on (as after Clone), until the
// written paths are its own again. Iterators started with [iter.Pull]
// count as in progress until their stop function is called.
//
// # Zero values
//
// A zero Map or Set is an empty map with no comparator: every read
// method works and reports it empty, and every method that adds a key
// panics. Use the constructors. A nil *Map or *Set is not usable.
//
// # Concurrency
//
// The mutating methods are Set, Add, Delete, Clear, DeleteMin, DeleteMax
// and Clone; every other method is a read.
//
// A Map or Set is not safe for concurrent mutation. Any number of
// goroutines may call its read methods (including iterating) at the same
// time as long as none mutates it; reads never change the tree. Clone
// counts as a mutation of the map it is called on; the clone it returns
// is independent of the original, so a writer goroutine can keep
// changing the original while other goroutines read a clone. Comparators
// may be called from several goroutines at once and must not change
// state that affects ordering.
//
// # Relation to other packages
//
// storage/kv keeps ordered []byte keys in on-disk copy-on-write B+tree
// pages inside transactions; this package is for in-memory keys of any
// type with no persistence. text/buffer's piece tree is a private
// persistent AVL tree indexed by byte position, not by key; nothing here
// replaces it.
//
// # Status
//
// Experimental: API sketch only; nothing is implemented. Every method
// that does real work panics with "btree: unimplemented". Tests against
// a sorted-slice model and a fuzz target are planned.
package btree
