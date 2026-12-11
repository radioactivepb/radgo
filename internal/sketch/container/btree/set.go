package btree

import (
	"cmp"
	"iter"
)

// Set is an ordered set of keys of type K, kept in a B-tree. Make one
// with [NewSet] or [NewOrderedSet]. It is a [Map] with no values and
// costs no memory per key beyond the key.
//
// The zero Set is empty and has no comparator: its read methods work and
// report no keys, and Add panics. A Set must not be copied after first
// use; use [Set.Clone].
//
// A Set is not safe for concurrent mutation; any number of goroutines may
// read it while none mutates it. Iteration, mutation during iteration and
// clones follow the same rules as Map.
type Set[K any] struct {
	m Map[K, struct{}]
}

// NewSet returns an empty Set ordered by compare, with the same contract
// as for [New]. opt may be nil for defaults. NewSet panics if compare is
// nil or opt.Degree is out of range.
func NewSet[K any](compare func(a, b K) int, opt *Options) *Set[K] {
	if compare == nil {
		panic("btree: nil comparator")
	}
	return &Set[K]{m: Map[K, struct{}]{cmp: compare, degree: opt.degree()}}
}

// NewOrderedSet returns an empty Set ordered by [cmp.Compare]. opt may be
// nil for defaults; NewOrderedSet panics if opt.Degree is out of range.
func NewOrderedSet[K cmp.Ordered](opt *Options) *Set[K] {
	return NewSet[K](cmp.Compare[K], opt)
}

// Len returns the number of keys in s.
func (s *Set[K]) Len() int { return s.m.Len() }

// Has reports whether key is in s.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Has(key K) bool { return s.m.Has(key) }

// Add adds key to s and reports whether it was added; it returns false,
// and keeps the key already stored, if an equivalent key was in s. Add
// stores key by assignment and is a mutation. It panics on a zero Set
// (one not made with NewSet or NewOrderedSet).
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Add(key K) bool {
	_, replaced := s.m.Set(key, struct{}{})
	return !replaced
}

// Delete removes key from s and reports whether it was there. It is a
// mutation.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Delete(key K) bool {
	_, ok := s.m.Delete(key)
	return ok
}

// Clear removes every key from s in O(1) without affecting clones. It
// is a mutation.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Clear() { s.m.Clear() }

// Min returns the smallest key in s, or false if s is empty.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Min() (K, bool) {
	k, _, ok := s.m.Min()
	return k, ok
}

// Max returns the largest key in s, or false if s is empty.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Max() (K, bool) {
	k, _, ok := s.m.Max()
	return k, ok
}

// DeleteMin removes and returns the smallest key in s, or returns false
// if s is empty. It is a mutation.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) DeleteMin() (K, bool) {
	k, _, ok := s.m.DeleteMin()
	return k, ok
}

// DeleteMax removes and returns the largest key in s, or returns false if
// s is empty. It is a mutation.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) DeleteMax() (K, bool) {
	k, _, ok := s.m.DeleteMax()
	return k, ok
}

// Floor returns the largest key less than or equal to key, or false if
// there is none.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Floor(key K) (K, bool) {
	k, _, ok := s.m.Floor(key)
	return k, ok
}

// Ceiling returns the smallest key greater than or equal to key, or false
// if there is none.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Ceiling(key K) (K, bool) {
	k, _, ok := s.m.Ceiling(key)
	return k, ok
}

// Lower returns the largest key strictly less than key, or false if there
// is none.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Lower(key K) (K, bool) {
	k, _, ok := s.m.Lower(key)
	return k, ok
}

// Higher returns the smallest key strictly greater than key, or false if
// there is none.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Higher(key K) (K, bool) {
	k, _, ok := s.m.Higher(key)
	return k, ok
}

// Select returns the key at index i in ascending order (0 is the
// smallest). It panics if i is negative or not less than s.Len().
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Select(i int) K {
	k, _ := s.m.Select(i)
	return k
}

// Rank returns the number of keys in s that are less than key, whether or
// not key is in s.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Rank(key K) int { return s.m.Rank(key) }

// Count returns the number of keys from lo to hi. It is zero when lo is
// above hi.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Count(lo, hi Bound[K]) int { return s.m.Count(lo, hi) }

// All returns an iterator over the keys of s in ascending order. The
// iteration sees s as it was when it started; see the package
// documentation. It may run from several goroutines at once while none
// mutates s, and may be ranged over more than once.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) All() iter.Seq[K] { return s.m.Keys() }

// Backward returns an iterator over the keys of s in descending order,
// with the same rules as All.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Backward() iter.Seq[K] { return keysOf(s.m.Backward()) }

// Range returns an iterator over the keys from lo to hi in ascending
// order, with the same rules as All. It yields nothing when lo is above
// hi.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Range(lo, hi Bound[K]) iter.Seq[K] { return keysOf(s.m.Range(lo, hi)) }

// RangeBackward is Range in descending order.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) RangeBackward(lo, hi Bound[K]) iter.Seq[K] {
	return keysOf(s.m.RangeBackward(lo, hi))
}

// Ascend returns an iterator over the keys greater than or equal to pivot
// in ascending order.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Ascend(pivot K) iter.Seq[K] { return keysOf(s.m.Ascend(pivot)) }

// Descend returns an iterator over the keys less than or equal to pivot
// in descending order.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Descend(pivot K) iter.Seq[K] { return keysOf(s.m.Descend(pivot)) }

// Clone returns a copy of s in O(1). The copy and s share storage until
// either changes, and neither ever sees the other's changes. Clone counts
// as a mutation of s: do not call it while another goroutine reads s.
// Afterwards s and the clone may be used from different goroutines
// independently.
//
// Not implemented yet: it panics with "btree: unimplemented".
func (s *Set[K]) Clone() *Set[K] { panic(unimplemented) }

// keysOf drops the values from a key-value iterator.
func keysOf[K, V any](seq iter.Seq2[K, V]) iter.Seq[K] {
	return func(yield func(K) bool) {
		for k := range seq {
			if !yield(k) {
				return
			}
		}
	}
}
