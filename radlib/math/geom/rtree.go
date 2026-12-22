package geom

import (
	"cmp"
	"container/heap"
	"iter"
	"math"
	"slices"
)

// R-tree node capacity. 16 entries per node is a common choice for
// in-memory trees: wide enough to keep the tree shallow, small enough
// that scanning a node is cheap.
const (
	rtreeMax = 16
	rtreeMin = 6 // about 40% of rtreeMax, as recommended for the R*-tree split
)

// RTree is a spatial index: it stores values of type T, each with a
// bounding [Rect], and finds those whose boxes overlap a query rectangle
// or lie nearest a point. Use it for hit testing ("what is under the
// cursor"), culling ("what is in the viewport") and nearest-object
// queries over many shapes, such as the entities of a CAD drawing.
//
// It is an R-tree with R*-tree node splitting (Beckmann et al., 1990),
// built one entry at a time with [RTree.Insert] or all at once, faster
// and better packed, with [NewRTree] (Sort-Tile-Recursive bulk loading).
// Queries take O(log n) plus the number of results on typical data.
//
// The tree stores boxes, not shapes: a query returns every value whose
// box matches, and the caller tests its exact geometry if it needs to.
//
// The zero value is an empty tree ready to use. An RTree must not be
// copied after first use. Methods that only read (Len, Bounds, Search,
// Nearest, All) may run concurrently with each other; Insert and Delete
// need exclusive access, and the tree must not be changed while one of
// its iterators is running.
type RTree[T any] struct {
	root *rnode[T]
	size int
}

// RTreeEntry is a value and its bounding box, as given to [NewRTree].
type RTreeEntry[T any] struct {
	Box   Rect
	Value T
}

type rentry[T any] struct {
	box   Rect
	child *rnode[T] // nil in a leaf
	value T
}

type rnode[T any] struct {
	leaf    bool
	entries []rentry[T]
}

func (n *rnode[T]) bounds() Rect {
	r := EmptyRect
	for i := range n.entries {
		r = r.Union(n.entries[i].box)
	}
	return r
}

// validBox reports whether b can be stored: finite and not empty.
func validBox(b Rect) bool { return b.IsFinite() && !b.IsEmpty() }

// NewRTree returns a tree holding entries, built by Sort-Tile-Recursive
// bulk loading, which is faster than inserting them one by one and gives
// better queries. Entries whose Box is empty or not finite are skipped
// (as [RTree.Insert] skips them). It does not keep entries.
func NewRTree[T any](entries []RTreeEntry[T]) *RTree[T] {
	es := make([]rentry[T], 0, len(entries))
	for _, e := range entries {
		if validBox(e.Box) {
			es = append(es, rentry[T]{box: e.Box, value: e.Value})
		}
	}
	t := &RTree[T]{size: len(es)}
	if len(es) == 0 {
		return t
	}
	leaf := true
	for {
		nodes := strPack(es, leaf)
		if len(nodes) == 1 {
			t.root = nodes[0]
			return t
		}
		es = make([]rentry[T], len(nodes))
		for i, n := range nodes {
			es[i] = rentry[T]{box: n.bounds(), child: n}
		}
		leaf = false
	}
}

// strPack groups es into nodes of up to rtreeMax entries: sorted into
// vertical slices by centre x, each slice sorted by centre y and cut into
// nodes. Node sizes are balanced so that none is under-full unless there
// are fewer than rtreeMin entries in all.
func strPack[T any](es []rentry[T], leaf bool) []*rnode[T] {
	nNodes := (len(es) + rtreeMax - 1) / rtreeMax
	nSlices := int(math.Ceil(math.Sqrt(float64(nNodes))))
	sortBy(es, func(r Rect) float64 { return r.Min.X/2 + r.Max.X/2 })
	var nodes []*rnode[T]
	for _, sl := range split(es, nSlices) {
		sortBy(sl, func(r Rect) float64 { return r.Min.Y/2 + r.Max.Y/2 })
		for _, grp := range split(sl, (len(sl)+rtreeMax-1)/rtreeMax) {
			nodes = append(nodes, &rnode[T]{leaf: leaf, entries: slices.Clone(grp)})
		}
	}
	return nodes
}

// split cuts s into n nearly equal consecutive parts.
func split[E any](s []E, n int) [][]E {
	if n < 1 {
		n = 1
	}
	out := make([][]E, 0, n)
	for i := range n {
		lo, hi := i*len(s)/n, (i+1)*len(s)/n
		if hi > lo {
			out = append(out, s[lo:hi])
		}
	}
	return out
}

func sortBy[T any](es []rentry[T], key func(Rect) float64) {
	slices.SortStableFunc(es, func(a, b rentry[T]) int { return cmp.Compare(key(a.box), key(b.box)) })
}

// Len returns the number of entries in t.
func (t *RTree[T]) Len() int { return t.size }

// Bounds returns the bounding box of all entries, or EmptyRect.
func (t *RTree[T]) Bounds() Rect {
	if t.root == nil {
		return EmptyRect
	}
	return t.root.bounds()
}

// Insert adds v with bounding box box and reports whether it was stored.
// A box that is empty or not finite is not stored (false); give a point
// or a horizontal segment a box with Min == Max on the flat side. The
// same value may be inserted more than once.
func (t *RTree[T]) Insert(box Rect, v T) bool {
	if !validBox(box) {
		return false
	}
	t.insert(rentry[T]{box: box, value: v})
	t.size++
	return true
}

// insert adds a leaf entry, splitting nodes and growing the root as
// needed.
func (t *RTree[T]) insert(e rentry[T]) {
	if t.root == nil {
		t.root = &rnode[T]{leaf: true}
	}
	if sib := insertAt(t.root, e); sib != nil {
		old := t.root
		t.root = &rnode[T]{entries: []rentry[T]{
			{box: old.bounds(), child: old},
			{box: sib.bounds(), child: sib},
		}}
	}
}

// insertAt adds e below n and returns n's new sibling if n split.
func insertAt[T any](n *rnode[T], e rentry[T]) *rnode[T] {
	if n.leaf {
		n.entries = append(n.entries, e)
	} else {
		i := chooseSubtree(n, e.box)
		c := &n.entries[i]
		sib := insertAt(c.child, e)
		c.box = c.box.Union(e.box)
		if sib != nil {
			c.box = c.child.bounds()
			n.entries = append(n.entries, rentry[T]{box: sib.bounds(), child: sib})
		}
	}
	if len(n.entries) > rtreeMax {
		return splitNode(n)
	}
	return nil
}

// halfSize returns half the width and height of r. Halving each
// coordinate before subtracting keeps the result finite for every finite
// box, where Dx and Dy overflow to +Inf once a box spans more than
// MaxFloat64 (#550).
func halfSize(r Rect) (float64, float64) {
	if r.IsEmpty() {
		return 0, 0
	}
	return r.Max.X/2 - r.Min.X/2, r.Max.Y/2 - r.Min.Y/2
}

// area returns a quarter of r's area: the split and subtree choices only
// compare areas, so the scale does not matter. It may be +Inf for huge
// boxes but is never NaN.
func area(r Rect) float64 {
	hx, hy := halfSize(r)
	return hx * hy
}

// margin returns a quarter of r's perimeter; it is finite for every
// finite box.
func margin(r Rect) float64 {
	hx, hy := halfSize(r)
	return hx/2 + hy/2
}

// chooseSubtree picks the child whose box grows least to take b, ties
// broken by smaller area.
func chooseSubtree[T any](n *rnode[T], b Rect) int {
	best, bestGrow, bestArea := 0, math.Inf(1), math.Inf(1)
	for i := range n.entries {
		r := n.entries[i].box
		a := area(r)
		g := area(r.Union(b)) - a
		if math.IsNaN(g) { // both areas +Inf: growth unknown, rank it last
			g = math.Inf(1)
		}
		if g < bestGrow || (g == bestGrow && a < bestArea) {
			best, bestGrow, bestArea = i, g, a
		}
	}
	return best
}

// splitNode moves part of n's entries into a new sibling by the R*-tree
// split: the axis with the least total margin over all distributions,
// then the distribution on it with the least overlap, then least area.
// When the sums or areas overflow to +Inf and every candidate ties, it
// falls back to the first axis and a middle cut, so a split always keeps
// every entry (#550).
func splitNode[T any](n *rnode[T]) *rnode[T] {
	es := n.entries
	m := len(es)
	axes := [2][2]func(Rect) float64{
		{func(r Rect) float64 { return r.Min.X }, func(r Rect) float64 { return r.Max.X }},
		{func(r Rect) float64 { return r.Min.Y }, func(r Rect) float64 { return r.Max.Y }},
	}
	bestAxisMargin := math.Inf(1)
	var bestOrders [2][]rentry[T]
	for ai, ax := range axes {
		var orders [2][]rentry[T]
		var sum float64
		for k, key := range ax {
			o := slices.Clone(es)
			sortBy(o, key)
			orders[k] = o
			for i := rtreeMin; i <= m-rtreeMin; i++ {
				sum += margin(boundsOf(o[:i])) + margin(boundsOf(o[i:]))
			}
		}
		if ai == 0 || sum < bestAxisMargin {
			bestAxisMargin, bestOrders = sum, orders
		}
	}
	best, bestCut := bestOrders[0], m/2
	bestOverlap, bestArea := math.Inf(1), math.Inf(1)
	for _, o := range bestOrders {
		for i := rtreeMin; i <= m-rtreeMin; i++ {
			a, b := boundsOf(o[:i]), boundsOf(o[i:])
			ov := area(a.Intersect(b))
			ar := area(a) + area(b)
			if ov < bestOverlap || (ov == bestOverlap && ar < bestArea) {
				best, bestCut, bestOverlap, bestArea = o, i, ov, ar
			}
		}
	}
	n.entries = slices.Clone(best[:bestCut])
	return &rnode[T]{leaf: n.leaf, entries: slices.Clone(best[bestCut:])}
}

func boundsOf[T any](es []rentry[T]) Rect {
	r := EmptyRect
	for i := range es {
		r = r.Union(es[i].box)
	}
	return r
}

// Delete removes one entry whose box equals box exactly (the box it was
// inserted with) and for which match returns true, and reports whether
// it found one. A nil match matches any value. It takes O(log n) on
// typical data plus the cost of reinserting the entries of nodes that
// become under-full.
func (t *RTree[T]) Delete(box Rect, match func(T) bool) bool {
	if t.root == nil || !validBox(box) {
		return false
	}
	var orphans []rentry[T]
	found := deleteAt(t.root, box, match, &orphans)
	if !found {
		return false
	}
	t.size--
	// Shrink the root while it is an inner node with one child.
	for !t.root.leaf && len(t.root.entries) == 1 {
		t.root = t.root.entries[0].child
	}
	if len(t.root.entries) == 0 {
		t.root = nil
	}
	for _, e := range orphans {
		t.insert(e)
	}
	return true
}

// deleteAt removes the entry from n's subtree. Under-full children are
// removed and their leaf entries appended to orphans for reinsertion.
func deleteAt[T any](n *rnode[T], box Rect, match func(T) bool, orphans *[]rentry[T]) bool {
	if n.leaf {
		for i := range n.entries {
			e := &n.entries[i]
			if e.box == box && (match == nil || match(e.value)) {
				n.entries = slices.Delete(n.entries, i, i+1)
				return true
			}
		}
		return false
	}
	for i := range n.entries {
		c := &n.entries[i]
		if !c.box.ContainsRect(box) {
			continue
		}
		if !deleteAt(c.child, box, match, orphans) {
			continue
		}
		if len(c.child.entries) < rtreeMin {
			collect(c.child, orphans)
			n.entries = slices.Delete(n.entries, i, i+1)
		} else {
			c.box = c.child.bounds()
		}
		return true
	}
	return false
}

func collect[T any](n *rnode[T], out *[]rentry[T]) {
	for _, e := range n.entries {
		if n.leaf {
			*out = append(*out, e)
		} else {
			collect(e.child, out)
		}
	}
}

// Search returns an iterator over the entries whose boxes share at
// least one point with r (touching counts), in no particular order. To
// find what is under a point p, search Rect{p, p}; to allow for a pick
// tolerance, search Rect{p, p}.Inset(-tol).
func (t *RTree[T]) Search(r Rect) iter.Seq2[Rect, T] {
	return func(yield func(Rect, T) bool) {
		if t.root == nil || r.IsEmpty() {
			return
		}
		stack := []*rnode[T]{t.root}
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for i := range n.entries {
				e := &n.entries[i]
				if !e.box.Overlaps(r) {
					continue
				}
				if n.leaf {
					if !yield(e.box, e.value) {
						return
					}
				} else {
					stack = append(stack, e.child)
				}
			}
		}
	}
}

// covering returns an iterator over the entries of t whose box contains
// r, which can be far fewer than those Search finds. It spends
// nodeCost per tree node and matchCost per entry, and stops early when w runs out, so the
// caller must spend after the loop.
func (t *RTree[T]) covering(r Rect, w *budget) iter.Seq[T] {
	return func(yield func(T) bool) {
		if t.root == nil || r.IsEmpty() {
			return
		}
		stack := []*rnode[T]{t.root}
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if w.spend(nodeCost) != nil {
				return
			}
			for i := range n.entries {
				e := &n.entries[i]
				if !e.box.ContainsRect(r) {
					continue
				}
				if n.leaf {
					if w.spend(matchCost) != nil || !yield(e.value) {
						return
					}
				} else {
					stack = append(stack, e.child)
				}
			}
		}
	}
}

// All returns an iterator over every entry, in no particular order.
func (t *RTree[T]) All() iter.Seq2[Rect, T] {
	return func(yield func(Rect, T) bool) {
		if t.root == nil {
			return
		}
		stack := []*rnode[T]{t.root}
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for i := range n.entries {
				e := &n.entries[i]
				if n.leaf {
					if !yield(e.box, e.value) {
						return
					}
				} else {
					stack = append(stack, e.child)
				}
			}
		}
	}
}

// Nearest returns an iterator over the entries in order of increasing
// distance from p to their boxes (0 for a box containing p); ties come
// in no particular order. Stop the loop after the first k entries for a
// k-nearest query, or when the distance passes a limit. The box distance
// is a lower bound of the distance to the shape inside it: to find the
// nearest shapes exactly, test each shape's own distance and stop once
// the box distance exceeds the best found. A non-finite p yields nothing.
//
// The iterator keeps a priority queue that grows with the part of the
// tree it has visited.
func (t *RTree[T]) Nearest(p Point) iter.Seq2[Rect, T] {
	return func(yield func(Rect, T) bool) {
		if t.root == nil || !p.IsFinite() {
			return
		}
		q := &nnQueue[T]{}
		heap.Push(q, nnItem[T]{dist: 0, node: t.root})
		for q.Len() > 0 {
			it := heap.Pop(q).(nnItem[T])
			if it.node == nil {
				if !yield(it.entry.box, it.entry.value) {
					return
				}
				continue
			}
			for i := range it.node.entries {
				e := it.node.entries[i]
				d := e.box.dist(p)
				if it.node.leaf {
					heap.Push(q, nnItem[T]{dist: d, entry: e})
				} else {
					heap.Push(q, nnItem[T]{dist: d, node: e.child})
				}
			}
		}
	}
}

type nnItem[T any] struct {
	dist  float64
	node  *rnode[T] // nil for an entry
	entry rentry[T]
}

type nnQueue[T any] []nnItem[T]

func (q nnQueue[T]) Len() int { return len(q) }
func (q nnQueue[T]) Less(i, j int) bool {
	if q[i].dist != q[j].dist {
		return q[i].dist < q[j].dist
	}
	// Entries before nodes at equal distance, so results come out early.
	return q[i].node == nil && q[j].node != nil
}
func (q nnQueue[T]) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *nnQueue[T]) Push(x any)   { *q = append(*q, x.(nnItem[T])) }
func (q *nnQueue[T]) Pop() any {
	old := *q
	it := old[len(old)-1]
	*q = old[:len(old)-1]
	return it
}
