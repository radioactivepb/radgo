package geom

import (
	"container/heap"
	"fmt"
	"math"
	"slices"
)

// ConvexHull returns the convex hull of pts as a counter-clockwise ring
// starting at the lowest (then leftmost) point, without collinear points
// on its edges. Fewer than three distinct non-collinear points give the
// distinct extreme points (0, 1 or 2 of them). Non-finite points are
// skipped. It uses Andrew's monotone chain with the exact [Orient]
// predicate, so the result is the exact hull of the input; O(n log n)
// time, O(n) extra memory. It does not keep or modify pts.
func ConvexHull(pts []Point) Ring {
	ps := make([]Point, 0, len(pts))
	for _, p := range pts {
		if p.IsFinite() {
			ps = append(ps, p)
		}
	}
	slices.SortFunc(ps, func(a, b Point) int {
		if c := cmpF(a.Y, b.Y); c != 0 {
			return c
		}
		return cmpF(a.X, b.X)
	})
	ps = slices.Compact(ps)
	if len(ps) <= 2 {
		if len(ps) == 0 {
			return nil
		}
		return Ring(ps)
	}
	// Monotone chain over the (y, x) order: the right chain from the
	// lowest point up, then the left chain back down. Both turn
	// counter-clockwise.
	hull := make(Ring, 0, len(ps)+1)
	for _, p := range ps {
		for len(hull) >= 2 && Orient(hull[len(hull)-2], hull[len(hull)-1], p) != CounterClockwise {
			hull = hull[:len(hull)-1]
		}
		hull = append(hull, p)
	}
	lower := len(hull) + 1
	for i := len(ps) - 2; i >= 0; i-- {
		p := ps[i]
		for len(hull) >= lower && Orient(hull[len(hull)-2], hull[len(hull)-1], p) != CounterClockwise {
			hull = hull[:len(hull)-1]
		}
		hull = append(hull, p)
	}
	hull = hull[:len(hull)-1] // the last point is the first again
	return hull
}

func cmpF(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// SimplifyOptions configures [SimplifyDP] and [SimplifyVW]. A nil
// *SimplifyOptions means all defaults.
type SimplifyOptions struct {
	// Closed treats the input as a ring: the closing segment is
	// simplified too and the result keeps at least 3 points (or the
	// input unchanged if it has fewer). When false the first and last
	// points are always kept.
	Closed bool

	// Limits bounds the work on untrusted input: MaxVertices and MaxWork
	// (distance or area evaluations) apply.
	Limits
}

// SimplifyDP returns pts simplified by the Douglas–Peucker algorithm:
// points are dropped while every dropped point stays within tol (in
// coordinate units) of the segment of the simplified chain that replaces
// it. Kept points are input points, unchanged and in order. The result is
// a new slice; pts is not modified.
//
// For a ring (Closed) the first point and the point farthest from it are
// kept and the two chains between them simplified.
//
// It is O(n log n) on typical input and O(n²) in the worst case, which
// MaxWork bounds. It does not prevent the result from crossing itself.
//
// Errors: [ErrNonFinite] (in an [*InputError]) for a non-finite point,
// [ErrNonFinite] or [ErrInvalid] for a non-finite or negative tol,
// [ErrTooLarge] over the limits.
func SimplifyDP(pts []Point, tol float64, opt *SimplifyOptions) ([]Point, error) {
	const op = "SimplifyDP"
	var o SimplifyOptions
	if opt != nil {
		o = *opt
	}
	if err := checkTol(op, "tolerance", tol); err != nil {
		return nil, err
	}
	if err := checkPoints(op, pts, o.Limits); err != nil {
		return nil, err
	}
	n := len(pts)
	if n <= 2 || (o.Closed && n <= 3) {
		return slices.Clone(pts), nil
	}
	keep := make([]bool, n)
	work := o.maxWork()
	var used int64
	// dp marks the points to keep between i and j (indices into pts,
	// j may be n meaning pts[0] again for a ring).
	at := func(i int) Point { return pts[i%n] }
	dp := func(i, j int) error {
		stack := [][2]int{{i, j}}
		for len(stack) > 0 {
			s := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			seg := Segment{at(s[0]), at(s[1])}
			best, bi := -1.0, -1
			for k := s[0] + 1; k < s[1]; k++ {
				if d := seg.Dist(pts[k]); d > best {
					best, bi = d, k
				}
			}
			used += int64(s[1] - s[0])
			if used > work {
				return fmt.Errorf("geom: %s: more than %d steps: %w", op, work, ErrTooLarge)
			}
			if bi >= 0 && best > tol {
				keep[bi] = true
				stack = append(stack, [2]int{s[0], bi}, [2]int{bi, s[1]})
			}
		}
		return nil
	}
	keep[0] = true
	if o.Closed {
		far, fd := 0, -1.0
		for k := 1; k < n; k++ {
			if d := pts[0].Dist(pts[k]); d > fd {
				far, fd = k, d
			}
		}
		if far == 0 {
			// Every point equals pts[0].
			return []Point{pts[0], pts[1], pts[2]}, nil
		}
		keep[far] = true
		if err := dp(0, far); err != nil {
			return nil, err
		}
		if err := dp(far, n); err != nil {
			return nil, err
		}
	} else {
		keep[n-1] = true
		if err := dp(0, n-1); err != nil {
			return nil, err
		}
	}
	out := make([]Point, 0, n)
	for k, p := range pts {
		if keep[k] {
			out = append(out, p)
		}
	}
	if o.Closed && len(out) < 3 {
		// Keep the point farthest from the chord as the third.
		out = thirdPoint(pts, keep, out)
	}
	return out, nil
}

// thirdPoint adds to the two kept points of a ring the dropped point
// farthest from the segment between them, keeping input order.
func thirdPoint(pts []Point, keep []bool, out []Point) []Point {
	seg := Segment{out[0], out[1]}
	bi, best := -1, -1.0
	for k, p := range pts {
		if !keep[k] {
			if d := seg.Dist(p); d > best {
				bi, best = k, d
			}
		}
	}
	keep[bi] = true
	out = out[:0]
	for k, p := range pts {
		if keep[k] {
			out = append(out, p)
		}
	}
	return out
}

// SimplifyVW returns pts simplified by the Visvalingam–Whyatt algorithm:
// the point forming the smallest triangle with its current neighbours is
// dropped repeatedly, while that triangle's area is below minArea (in
// coordinate units squared). Kept points are input points in order; the
// first and last points of an open chain are always kept, and a ring
// keeps at least 3 points. O(n log n) with a heap.
//
// Errors are as for [SimplifyDP].
func SimplifyVW(pts []Point, minArea float64, opt *SimplifyOptions) ([]Point, error) {
	const op = "SimplifyVW"
	var o SimplifyOptions
	if opt != nil {
		o = *opt
	}
	if err := checkTol(op, "minimum area", minArea); err != nil {
		return nil, err
	}
	if err := checkPoints(op, pts, o.Limits); err != nil {
		return nil, err
	}
	n := len(pts)
	if n <= 2 || (o.Closed && n <= 3) {
		return slices.Clone(pts), nil
	}
	prev, next := make([]int, n), make([]int, n)
	for i := range n {
		prev[i], next[i] = i-1, i+1
	}
	if o.Closed {
		prev[0], next[n-1] = n-1, 0
	}
	area := func(i int) float64 {
		if prev[i] < 0 || next[i] >= n {
			return math.Inf(1)
		}
		a, b, c := pts[prev[i]], pts[i], pts[next[i]]
		return math.Abs(b.Sub(a).Cross(c.Sub(a))) / 2
	}
	h := &vwHeap{pos: make([]int, n)}
	for i := range n {
		h.items = append(h.items, vwItem{i, area(i)})
		h.pos[i] = i
	}
	heap.Init(h)
	left := n
	minLeft := 2
	if o.Closed {
		minLeft = 3
	}
	work := o.maxWork()
	var used int64
	for left > minLeft && h.Len() > 0 {
		top := h.items[0]
		if !(top.area < minArea) {
			break
		}
		heap.Pop(h)
		i := top.idx
		p, q := prev[i], next[i]
		if p >= 0 {
			next[p] = q
		}
		if q < n {
			prev[q] = p
		}
		left--
		for _, j := range [2]int{p, q} {
			if j >= 0 && j < n && h.pos[j] >= 0 {
				h.items[h.pos[j]].area = area(j)
				heap.Fix(h, h.pos[j])
			}
		}
		used += 3 + 2*int64(bitsLen(n))
		if used > work {
			return nil, fmt.Errorf("geom: %s: more than %d steps: %w", op, work, ErrTooLarge)
		}
	}
	out := make([]Point, 0, left)
	for i := range n {
		if h.pos[i] >= 0 {
			out = append(out, pts[i])
		}
	}
	return out, nil
}

func bitsLen(n int) int {
	b := 0
	for ; n > 0; n >>= 1 {
		b++
	}
	return b
}

type vwItem struct {
	idx  int
	area float64
}

// vwHeap is a min-heap of points by area, ties broken by index so the
// result does not depend on heap internals. pos[i] is the heap slot of
// point i, or -1 once it is removed.
type vwHeap struct {
	items []vwItem
	pos   []int
}

func (h *vwHeap) Len() int { return len(h.items) }
func (h *vwHeap) Less(i, j int) bool {
	a, b := h.items[i], h.items[j]
	if a.area != b.area {
		return a.area < b.area
	}
	return a.idx < b.idx
}
func (h *vwHeap) Swap(i, j int) {
	h.items[i], h.items[j] = h.items[j], h.items[i]
	h.pos[h.items[i].idx] = i
	h.pos[h.items[j].idx] = j
}
func (h *vwHeap) Push(x any) {
	it := x.(vwItem)
	h.pos[it.idx] = len(h.items)
	h.items = append(h.items, it)
}
func (h *vwHeap) Pop() any {
	it := h.items[len(h.items)-1]
	h.items = h.items[:len(h.items)-1]
	h.pos[it.idx] = -1
	return it
}
