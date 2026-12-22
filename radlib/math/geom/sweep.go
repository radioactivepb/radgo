package geom

import (
	"fmt"
	"slices"
)

// Helpers shared by the sweep-line algorithms (Validate, the boolean
// engine). Every decision here is exact: it uses only Orient and
// comparisons of coordinates.

// budget counts elementary steps against Limits.MaxWork.
type budget struct {
	op   string
	left int64
	max  int64
}

func newBudget(op string, lim Limits) *budget {
	m := lim.maxWork()
	return &budget{op: op, left: m, max: m}
}

// spend takes n steps from the budget and reports ErrTooLarge once it
// runs out.
func (b *budget) spend(n int) error {
	b.left -= int64(n)
	if b.left < 0 {
		return fmt.Errorf("geom: %s: more than %d steps: %w", b.op, b.max, ErrTooLarge)
	}
	return nil
}

// exactCost is what one math/big evaluation of an orientation counts
// against MaxWork: about its time in ordinary steps.
const exactCost = 64

// nodeCost is what a look at one R-tree node (up to 16 boxes) counts
// against MaxWork.
const nodeCost = 2

// matchCost is what one exact test of a segment against a segment or a
// hot pixel, or one ring found by a search, counts against MaxWork.
const matchCost = 2

// moveBatch is how many entries of a sweep's sorted edge list are moved
// in the time of one ordinary step.
const moveBatch = 32

// orient is [Orient] for finite points, with a math/big evaluation
// charged to the budget. Once the budget has run out it returns
// Collinear without evaluating, so a caller must spend (0 is enough)
// before it uses the results of a run of calls.
func (b *budget) orient(p, q, r Point) Orientation {
	if d, ok := crossFast(r, p, r, q); ok {
		return orientOf(d)
	}
	if b.left < 0 {
		return Collinear
	}
	b.left -= exactCost
	return orientOf(crossExact(r, p, r, q))
}

// lexLess orders points by x, then y: the order in which the sweep line
// meets them. It is the order of a vertical sweep line turned a tiny bit
// clockwise, so vertical segments need no special case.
func lexLess(a, b Point) bool {
	return a.X < b.X || (a.X == b.X && a.Y < b.Y)
}

func lexCmp(a, b Point) int {
	switch {
	case lexLess(a, b):
		return -1
	case lexLess(b, a):
		return 1
	}
	return 0
}

// upperHalf reports whether direction q−p (q ≠ p) has an angle in
// [0, π): it points up, or exactly right.
func upperHalf(p, q Point) bool {
	return q.Y > p.Y || (q.Y == p.Y && q.X > p.X)
}

// angleCmp compares the directions q1−p and q2−p (both non-zero) by
// angle in [0, 2π), counter-clockwise from the positive x axis. It
// returns 0 only when the directions are the same.
func (w *budget) angleCmp(p, q1, q2 Point) int {
	h1, h2 := upperHalf(p, q1), upperHalf(p, q2)
	if h1 != h2 {
		if h1 {
			return -1
		}
		return 1
	}
	switch w.orient(p, q1, q2) {
	case CounterClockwise:
		return -1
	case Clockwise:
		return 1
	}
	return 0
}

// sameDir reports whether q1−p and q2−p (both non-zero) point the same
// way.
func (w *budget) sameDir(p, q1, q2 Point) bool {
	return upperHalf(p, q1) == upperHalf(p, q2) && w.orient(p, q1, q2) == Collinear
}

// properCross reports whether segments ab and cd cross at a single point
// inside both (not at an end point of either).
func (w *budget) properCross(a, b, c, d Point) bool {
	if a == c || a == d || b == c || b == d {
		return false
	}
	o1, o2 := w.orient(a, b, c), w.orient(a, b, d)
	if o1 == Collinear || o2 == Collinear || o1 == o2 {
		return false
	}
	o3, o4 := w.orient(c, d, a), w.orient(c, d, b)
	return o3 != Collinear && o4 != Collinear && o3 != o4
}

// sortByAngle sorts the targets of half-edges leaving p
// counter-clockwise from the positive x axis.
func sortByAngle[E any](w *budget, p Point, es []E, target func(E) Point) {
	slices.SortStableFunc(es, func(x, y E) int { return w.angleCmp(p, target(x), target(y)) })
}
