package btree

import (
	"cmp"
	"iter"
	"sync/atomic"
)

// Map is an ordered map from keys of type K to values of type V, kept in
// a B-tree. Make one with [New] or [NewOrdered].
//
// The zero Map is empty and has no comparator: its read methods work and
// report no keys, and Set panics. A Map must not be copied after first
// use; use [Map.Clone].
//
// A Map is not safe for concurrent mutation; any number of goroutines may
// read it while none mutates it. See the package documentation for
// iteration while mutating and for clones.
type Map[K, V any] struct {
	cmp    func(a, b K) int
	degree int
	root   *node[K, V]
	length int
	// owner marks the nodes this map may change in place. Clone, and a
	// change made while an iteration is in progress, give the map a new
	// owner, so nodes shared with a clone or an iterator are copied before
	// they are written.
	owner *owner
	// active counts iterations in progress; pinned is set when one starts
	// and cleared when a change gives the map a new owner. Both are
	// atomic because concurrent readers may iterate.
	active atomic.Int32
	pinned atomic.Bool
}

// owner is a copy-on-write ownership token; only its address matters.
type owner struct{ _ byte }

// node is a B-tree node. keys and vals have the same length; an inner
// node has len(keys)+1 children. count is the number of keys in the
// subtree.
type node[K, V any] struct {
	keys     []K
	vals     []V
	children []*node[K, V]
	count    int
	owner    *owner
}

// New returns an empty Map ordered by compare, which must define a strict
// weak order: it returns a negative number when a sorts before b, zero
// when they are equivalent and a positive number when a sorts after b,
// consistently for the life of the map. Equivalent keys are the same key.
// If compare is inconsistent, results are unspecified, but every method
// still returns and memory stays safe.
//
// opt may be nil for defaults. New panics if compare is nil or
// opt.Degree is out of range.
func New[K, V any](compare func(a, b K) int, opt *Options) *Map[K, V] {
	if compare == nil {
		panic("btree: nil comparator")
	}
	return &Map[K, V]{cmp: compare, degree: opt.degree()}
}

// NewOrdered returns an empty Map ordered by [cmp.Compare]. opt may be
// nil for defaults; NewOrdered panics if opt.Degree is out of range.
func NewOrdered[K cmp.Ordered, V any](opt *Options) *Map[K, V] {
	return New[K, V](cmp.Compare[K], opt)
}

// Len returns the number of keys in m; 0 for a zero Map.
func (m *Map[K, V]) Len() int { return m.length }

// Get returns the value for key and true, or the zero V and false if key
// is not in m. The value is returned by assignment (a pointer or slice
// value is shared with the map). Get is a read.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Get(key K) (V, bool) { panic(unimplemented) }

// Has reports whether key is in m.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Has(key K) bool { panic(unimplemented) }

// Set sets the value for key. If key was already in m it returns the
// value it replaced and true, and keeps the key already stored (which
// matters only when equivalent keys are distinguishable); otherwise it
// returns the zero V and false. key and value are stored by assignment;
// see the package documentation on keys that must not change. Set is a
// mutation. It panics on a zero Map (one not made with New or
// NewOrdered).
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Set(key K, value V) (old V, replaced bool) { panic(unimplemented) }

// Delete removes key from m. It returns the removed value and true, or
// the zero V and false if key was not in m. Delete is a mutation; on a
// zero Map it returns false.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Delete(key K) (old V, deleted bool) { panic(unimplemented) }

// Clear removes every key from m in O(1). Nodes shared with clones are
// left to them, so Clear never affects a clone. Clear is a mutation.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Clear() { panic(unimplemented) }

// Min returns the smallest key in m and its value, or false if m is
// empty.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Min() (K, V, bool) { panic(unimplemented) }

// Max returns the largest key in m and its value, or false if m is
// empty.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Max() (K, V, bool) { panic(unimplemented) }

// DeleteMin removes the smallest key from m and returns it with its
// value, or returns false if m is empty. DeleteMin is a mutation.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) DeleteMin() (K, V, bool) { panic(unimplemented) }

// DeleteMax removes the largest key from m and returns it with its
// value, or returns false if m is empty. DeleteMax is a mutation.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) DeleteMax() (K, V, bool) { panic(unimplemented) }

// Floor returns the largest key less than or equal to key, with its
// value, or false if there is none.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Floor(key K) (K, V, bool) { panic(unimplemented) }

// Ceiling returns the smallest key greater than or equal to key, with
// its value, or false if there is none.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Ceiling(key K) (K, V, bool) { panic(unimplemented) }

// Lower returns the largest key strictly less than key, with its value,
// or false if there is none.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Lower(key K) (K, V, bool) { panic(unimplemented) }

// Higher returns the smallest key strictly greater than key, with its
// value, or false if there is none.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Higher(key K) (K, V, bool) { panic(unimplemented) }

// Select returns the key at index i in ascending order (0 is the
// smallest) and its value. It panics if i is negative or not less than
// m.Len(). It costs O(log n) whatever i is.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Select(i int) (K, V) { panic(unimplemented) }

// Rank returns the number of keys in m that are less than key, whether
// or not key is in m. When key is in m it is the key's index for Select.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Rank(key K) int { panic(unimplemented) }

// Count returns the number of keys from lo to hi. It is zero when lo is
// above hi.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Count(lo, hi Bound[K]) int { panic(unimplemented) }

// All returns an iterator over the keys and values of m in ascending key
// order. The iteration sees m as it was when it started; see the package
// documentation. Keys and values are yielded by assignment. The
// iterator may be ranged over more than once, each time from the current
// state of m, and from several goroutines at once while none mutates m.
// Breaking out of the loop early is fine and releases the iteration.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) All() iter.Seq2[K, V] { panic(unimplemented) }

// Backward returns an iterator over the keys and values of m in
// descending key order, with the same rules as All.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Backward() iter.Seq2[K, V] { panic(unimplemented) }

// Keys returns an iterator over the keys of m in ascending order, with
// the same rules as All.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Keys() iter.Seq[K] { panic(unimplemented) }

// Values returns an iterator over the values of m in ascending key order,
// with the same rules as All.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Values() iter.Seq[V] { panic(unimplemented) }

// Range returns an iterator over the keys from lo to hi and their values,
// in ascending order, with the same rules as All. It yields nothing when
// lo is above hi.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Range(lo, hi Bound[K]) iter.Seq2[K, V] { panic(unimplemented) }

// RangeBackward is Range in descending order: it starts at hi and ends at
// lo.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) RangeBackward(lo, hi Bound[K]) iter.Seq2[K, V] { panic(unimplemented) }

// Ascend returns an iterator over the keys greater than or equal to
// pivot and their values, in ascending order. It is
// Range(Inclusive(pivot), Unbounded[K]()).
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Ascend(pivot K) iter.Seq2[K, V] { panic(unimplemented) }

// Descend returns an iterator over the keys less than or equal to pivot
// and their values, in descending order. It is
// RangeBackward(Unbounded[K](), Inclusive(pivot)).
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Descend(pivot K) iter.Seq2[K, V] { panic(unimplemented) }

// Clone returns a copy of m in O(1). The copy and m share their nodes
// until either is changed; then the changed nodes are copied, so neither
// sees the other's changes. Values are copied as by assignment: a pointer
// or slice value is shared, not deep-copied.
//
// Clone counts as a mutation of m: do not call it while another goroutine
// reads m. Afterwards m and the clone may be used from different
// goroutines independently.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (m *Map[K, V]) Clone() *Map[K, V] { panic(unimplemented) }
