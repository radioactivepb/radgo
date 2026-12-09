package btree

// Degree limits for [Options.Degree]. The degree is a count of keys per
// node, not bytes.
const (
	// DefaultDegree is the degree used when Options.Degree is zero: every
	// node but the root holds 31 to 63 keys and has up to 64 children.
	DefaultDegree = 32

	// MinDegree is the smallest accepted degree (a 2-3-4 tree).
	MinDegree = 2

	// MaxDegree is the largest accepted degree.
	MaxDegree = 1024
)

// Options configures a Map or Set. A nil *Options means all defaults. The
// constructors copy the options; changing the struct later has no effect.
// The zero Options is all defaults.
type Options struct {
	// Degree is the B-tree's minimum degree t (the textbook definition):
	// every node but the root holds t-1 to 2t-1 keys, and an
	// inner node has one more child than keys. Larger degrees mean
	// shallower trees and fewer allocations; smaller degrees make the
	// copies after Clone, and shifts inside a node, cheaper. Zero means
	// DefaultDegree. Values from MinDegree to MaxDegree are accepted; the
	// constructors panic on any other non-zero value.
	Degree int
}

// degree returns the effective degree for opt, panicking on an invalid
// value.
func (opt *Options) degree() int {
	if opt == nil || opt.Degree == 0 {
		return DefaultDegree
	}
	if opt.Degree < MinDegree || opt.Degree > MaxDegree {
		panic("btree: Options.Degree out of range")
	}
	return opt.Degree
}

// boundKind says whether a Bound is open, inclusive or exclusive.
type boundKind uint8

const (
	unbounded boundKind = iota
	inclusive
	exclusive
)

// Bound is one end of a key range for [Map.Range], [Map.Count] and their
// Set counterparts. Make one with [Inclusive], [Exclusive] or
// [Unbounded]. The zero Bound is unbounded. A Bound is a plain value:
// copy it freely and use it from any goroutine. It holds its key by
// assignment.
type Bound[K any] struct {
	key  K
	kind boundKind
}

// Inclusive returns a bound that includes key.
func Inclusive[K any](key K) Bound[K] { return Bound[K]{key: key, kind: inclusive} }

// Exclusive returns a bound that excludes key.
func Exclusive[K any](key K) Bound[K] { return Bound[K]{key: key, kind: exclusive} }

// Unbounded returns an open bound: the range extends to the first key
// (as a lower bound) or the last key (as an upper bound). It is the same
// as the zero Bound.
func Unbounded[K any]() Bound[K] { return Bound[K]{} }

// Key returns the bound's key and true, or the zero K and false for an
// unbounded Bound.
func (b Bound[K]) Key() (K, bool) { return b.key, b.kind != unbounded }

// IsInclusive reports whether the bound includes its key. It is false for
// exclusive and unbounded bounds.
func (b Bound[K]) IsInclusive() bool { return b.kind == inclusive }

// IsUnbounded reports whether the bound is open.
func (b Bound[K]) IsUnbounded() bool { return b.kind == unbounded }

const unimplemented = "btree: unimplemented"
