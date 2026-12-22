package geom

import (
	"slices"
	"sort"
)

// dedge is a directed edge of the result in grid coordinates, with the
// filled side on its left.
type dedge struct{ from, to Point }

// assemble turns the result edges (filled side on the left; they meet
// only at end points) into valid polygons in grid coordinates.
//
// Rings are walked so that each walk goes around one face of the
// result: at a vertex the walk takes the outgoing edge that turns most
// to the left. A walk that visits a vertex twice is split there, so
// every ring is simple; rings with the filled side inside turn
// counter-clockwise (outer rings), the others clockwise (holes). Each
// hole goes to the innermost outer ring that contains it. Rings start at
// their lowest, then leftmost vertex, and holes and polygons are sorted
// by that vertex, so the output order depends only on the result.
func assemble(es []dedge, w *budget) (MultiPolygon, error) {
	if len(es) == 0 {
		return nil, nil
	}
	if err := w.spend(len(es) * (2 + bitLen(len(es)))); err != nil {
		return nil, err
	}
	// Outgoing edges grouped by vertex, counter-clockwise from +x.
	slices.SortFunc(es, func(x, y dedge) int {
		if c := lexCmp(x.from, y.from); c != 0 {
			return c
		}
		return angleCmpG(x.from, x.to, y.to)
	})
	used := make([]bool, len(es))
	firstOut := func(v Point) int {
		return sort.Search(len(es), func(i int) bool { return !lexLess(es[i].from, v) })
	}
	var outers, holes []Ring
	var walk []Point
	for start := range es {
		if used[start] {
			continue
		}
		walk = walk[:0]
		cur := start
		for {
			used[cur] = true
			walk = append(walk, es[cur].from)
			v, back := es[cur].to, es[cur].from
			lo := firstOut(v)
			hi := lo
			for hi < len(es) && es[hi].from == v {
				hi++
			}
			if lo == hi {
				return nil, errEngine
			}
			// The next edge clockwise from the direction back to the
			// previous vertex: the sharpest left turn.
			k := lo + sort.Search(hi-lo, func(i int) bool { return angleCmpG(v, es[lo+i].to, back) > 0 })
			if k == lo {
				k = hi
			}
			next := k - 1
			if err := w.spend(1 + bitLen(hi-lo)); err != nil {
				return nil, err
			}
			if next == start {
				break
			}
			if used[next] {
				return nil, errEngine
			}
			cur = next
		}
		for _, r := range splitWalk(walk) {
			r = dropCollinear(r)
			if len(r) < 3 {
				return nil, errEngine
			}
			r = startLowest(r)
			if orientG(r[len(r)-1], r[0], r[1]) == CounterClockwise {
				outers = append(outers, r)
			} else {
				holes = append(holes, r)
			}
		}
	}
	return nest(outers, holes, w)
}

// angleCmpG is angleCmp with grid predicates.
func angleCmpG(p, q1, q2 Point) int {
	h1, h2 := upperHalf(p, q1), upperHalf(p, q2)
	if h1 != h2 {
		if h1 {
			return -1
		}
		return 1
	}
	return -int(orientG(p, q1, q2))
}

// splitWalk splits a closed walk at repeated vertices into simple loops.
func splitWalk(walk []Point) []Ring {
	var out []Ring
	at := make(map[Point]int, len(walk))
	var st []Point
	for _, v := range walk {
		if i, ok := at[v]; ok {
			out = append(out, slices.Clone(Ring(st[i:])))
			for _, u := range st[i+1:] {
				delete(at, u)
			}
			st = st[:i+1]
			continue
		}
		at[v] = len(st)
		st = append(st, v)
	}
	return append(out, Ring(st))
}

// dropCollinear removes vertices where a simple ring goes straight on.
func dropCollinear(r Ring) Ring {
	out := r[:0:0]
	for _, v := range r {
		for len(out) >= 2 && orientG(out[len(out)-2], out[len(out)-1], v) == Collinear {
			out = out[:len(out)-1]
		}
		out = append(out, v)
	}
	for changed := true; changed && len(out) >= 3; {
		changed = false
		n := len(out)
		if orientG(out[n-2], out[n-1], out[0]) == Collinear {
			out, changed = out[:n-1], true
		} else if orientG(out[n-1], out[0], out[1]) == Collinear {
			out, changed = out[1:], true
		}
	}
	return out
}

// startLowest rotates r to start at its lowest, then leftmost vertex.
func startLowest(r Ring) Ring {
	lo := 0
	for i, p := range r {
		if p.Y < r[lo].Y || (p.Y == r[lo].Y && p.X < r[lo].X) {
			lo = i
		}
	}
	return append(r[lo:len(r):len(r)], r[:lo]...)
}

func lowCmp(a, b Ring) int {
	p, q := a[0], b[0]
	switch {
	case p.Y < q.Y || (p.Y == q.Y && p.X < q.X):
		return -1
	case p == q:
		return 0
	}
	return 1
}

// nest gives each hole to the innermost outer ring that contains it.
// Rings do not cross and share no edge.
func nest(outers, holes []Ring, w *budget) (MultiPolygon, error) {
	slices.SortFunc(outers, lowCmp)
	slices.SortFunc(holes, lowCmp)
	mp := make(MultiPolygon, len(outers))
	for i, o := range outers {
		mp[i].Outer = o
	}
	if len(holes) == 0 {
		return mp, nil
	}
	es := make([]RTreeEntry[int32], len(outers))
	idx := make([]*ringIndex, len(outers))
	for i, o := range outers {
		es[i] = RTreeEntry[int32]{Box: BoundsOf(o...), Value: int32(i)}
	}
	tree := NewRTree(es)
	index := func(i int32) *ringIndex {
		if idx[i] == nil {
			idx[i] = newRingIndex(outers[i])
			idx[i].orient = orientG
		}
		return idx[i]
	}
	for _, h := range holes {
		hb := BoundsOf(h...)
		best := int32(-1)
		for i := range tree.covering(hb, w) {
			in, err := ringInRing(h, index(i), CounterClockwise, w)
			if err != nil {
				return nil, err
			}
			if !in {
				continue
			}
			if best >= 0 {
				// Of two outer rings that hold h, one holds the other.
				inner, err := ringInRing(outers[i], index(best), CounterClockwise, w)
				if err != nil {
					return nil, err
				}
				if !inner {
					continue
				}
			}
			best = i
		}
		if err := w.spend(0); err != nil {
			return nil, err
		}
		if best < 0 {
			return nil, errEngine
		}
		mp[best].Holes = append(mp[best].Holes, h)
	}
	return mp, nil
}

// ringInRing reports whether ring r lies inside the region of the ring
// that ix indexes (which turns orient); the rings do not cross and share
// no edge.
func ringInRing(r Ring, ix *ringIndex, orient Orientation, w *budget) (bool, error) {
	for _, p := range r {
		loc, err := ix.locate(p, w)
		if err != nil {
			return false, err
		}
		switch loc {
		case Inside:
			return true, nil
		case Outside:
			return false, nil
		}
	}
	for k, p := range r {
		loc, err := ix.cone(p, r[(k+1)%len(r)], orient, w)
		if err != nil {
			return false, err
		}
		switch loc {
		case Inside:
			return true, nil
		case Outside:
			return false, nil
		}
	}
	return false, nil
}
