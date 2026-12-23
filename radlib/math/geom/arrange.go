package geom

import (
	"cmp"
	"fmt"
	"slices"
)

// iseg is an input segment in grid coordinates, stored with a before b
// in lexLess order. d[k] is the change of input k's winding number from
// below the segment to above it (above means left of a→b).
type iseg struct {
	a, b Point
	d    [2]int32
}

// frag is a piece of the snapped arrangement, stored like iseg. Fragments
// meet only at their end points: none crosses another or passes through
// another's end point.
type frag = iseg

// crossCost is what one crossing counts against MaxWork: about the time
// to compute it and to store and sort its pixel, in ordinary steps.
const crossCost = 32

// addEdge appends the directed ring edge p→q of input k to segs.
func addEdge(segs []iseg, p, q Point, k int) []iseg {
	switch {
	case p == q:
		return segs
	case lexLess(p, q):
		s := iseg{a: p, b: q}
		s.d[k] = 1
		return append(segs, s)
	}
	s := iseg{a: q, b: p}
	s.d[k] = -1
	return append(segs, s)
}

// snapRound turns segments with grid end points into a snapped
// arrangement. It is snap rounding (Hobby; Guibas and Marimont) done
// only where a crossing needs it. Every pixel that holds an input vertex
// or a crossing is hot. A crossing inside a pixel moves to the pixel's
// centre, and with it the segments that cross. A segment that moves is
// rerouted through the centres of all the hot pixels it passes through,
// in order; it carries every other segment that passes through one of
// them off its centre along, and so on. A segment that is not carried
// along stays as it is, so input with no crossings is not changed at
// all. DESIGN.md says why this makes no new crossings.
//
// Each fragment then is split at any hot-pixel centre exactly on it, and
// equal fragments are merged by summing their winding changes; fragments
// whose changes sum to zero are dropped. Every point moves at most
// √2/2 grid units, and the result has no crossings.
//
// dbg, when not nil, receives the hot pixels and each segment's path (for
// tests).
func snapRound(segs []iseg, lim Limits, w *budget, dbg *snapDebug) ([]frag, error) {
	if len(segs) == 0 {
		return nil, nil
	}
	// Hot pixels: the end points and the rounded crossings.
	hot := make(map[Point]struct{}, 2*len(segs))
	for _, s := range segs {
		hot[s.a] = struct{}{}
		hot[s.b] = struct{}{}
	}
	ix, err := newSegIndex(segs, w)
	if err != nil {
		return nil, err
	}
	crossings := 0
	own := make([][]Point, len(segs)) // each segment's own crossing pixels
	for i, s := range segs {
		err := ix.search(int32(i), s.a, s.b, w, func(j int32) error {
			if err := w.spend(matchCost); err != nil {
				return err
			}
			t := segs[j]
			if !properCrossG(s.a, s.b, t.a, t.b) {
				return nil
			}
			crossings++
			if crossings > lim.maxIntersections() {
				return fmt.Errorf("geom: %s: more than %d crossings: %w", w.op, lim.maxIntersections(), ErrTooLarge)
			}
			c := crossPixel(s.a, s.b, t.a, t.b)
			hot[c] = struct{}{}
			own[i] = append(own[i], c)
			own[j] = append(own[j], c)
			return w.spend(crossCost)
		})
		if err != nil {
			return nil, err
		}
	}
	ix = nil // free it
	centers := make([]Point, 0, len(hot))
	for c := range hot {
		centers = append(centers, c)
	}
	// Map iteration order is random; sort so the R-tree, and with it
	// the work count, is the same every run.
	slices.SortFunc(centers, lexCmp)
	if err := w.spend(len(centers) * bitLen(len(centers))); err != nil {
		return nil, err
	}
	hs := make([]RTreeEntry[int32], len(centers))
	for i, c := range centers {
		hs[i] = RTreeEntry[int32]{Box: Rect{Point{c.X - 0.5, c.Y - 0.5}, Point{c.X + 0.5, c.Y + 0.5}}, Value: int32(i)}
	}
	htree := NewRTree(hs)
	if dbg != nil {
		dbg.hot = centers
	}

	hits, err := findHits(segs, own, centers, htree, lim, w)
	if err != nil {
		return nil, err
	}
	moves, err := hits.moving(len(centers), w)
	if err != nil {
		return nil, err
	}

	// Reroute the segments that move, and split all of them at centres on
	// them. Equal fragments are merged as they come, so memory stays in
	// proportion to the distinct fragments.
	m := fragMerger{at: map[[2]Point]int32{}}
	var path []Point
	for si, s := range segs {
		path = append(path[:0], s.a)
		for _, h := range hits.of(si) {
			if h >= 0 && !moves[si] {
				continue // passes through off the centre, and stays there
			}
			path = append(path, centers[max(h, ^h)])
		}
		dir := s.b.Sub(s.a)
		along := func(x, y Point) int { return dotCmpG(x, y, dir) }
		slices.SortFunc(path[1:], along)
		path = append(path, s.b)
		if dbg != nil {
			dbg.paths = append(dbg.paths, slices.Clone(path))
		}
		if err := w.spend(len(path) * bitLen(len(path))); err != nil {
			return nil, err
		}
		// Hot centres exactly on a fragment that are not on the path. A
		// fragment is at most half a grid step from the segment in x and
		// in y, so these are pixels the segment only touches at a corner.
		var splits []fragSplit
		if moves[si] && hits.near[si] {
			err := searchAlong(htree, pixelBounds(s), s.a, s.b, w, func(id int32) error {
				c := centers[id]
				if !farFromLine(s.a, s.b, c, 0.5) {
					// The fragments run monotonically along dir, so only
					// the one whose ends bracket a centre can hold it.
					k, found := slices.BinarySearchFunc(path, c, along)
					if !found && k > 0 && k < len(path) && onSegG(path[k-1], path[k], c) {
						splits = append(splits, fragSplit{k - 1, c})
					}
				}
				return w.spend(matchCost)
			})
			if err != nil {
				return nil, err
			}
			slices.SortFunc(splits, func(x, y fragSplit) int {
				if x.frag != y.frag {
					return cmp.Compare(x.frag, y.frag)
				}
				return along(x.c, y.c)
			})
		}
		si := 0
		for k := 0; k+1 < len(path); k++ {
			p := path[k]
			for ; si < len(splits) && splits[si].frag == k; si++ {
				m.add(p, splits[si].c, s.d)
				p = splits[si].c
			}
			m.add(p, path[k+1], s.d)
		}
	}
	return m.result(w)
}

// pixelBounds is the box of the pixels of s's end points.
func pixelBounds(s iseg) Rect {
	b := BoundsOf(s.a, s.b)
	return Rect{Point{b.Min.X - 0.5, b.Min.Y - 0.5}, Point{b.Max.X + 0.5, b.Max.Y + 0.5}}
}

// hotHits lists, for every segment, the hot pixels it passes through
// other than those of its end points: the pixel's number h when the
// segment misses its centre, ^h (which is negative) when the centre is
// on the segment.
type hotHits struct {
	ids   []int32
	start []int // segment i has ids[start[i]:start[i+1]]
	seeds []int32
	near  []bool // the segment may touch a hot pixel without passing through
}

func (h *hotHits) of(seg int) []int32 { return h.ids[h.start[seg]:h.start[seg+1]] }

// findHits finds the hot pixels every segment passes through. own is
// each segment's crossing pixels; it is used up.
func findHits(segs []iseg, own [][]Point, centers []Point, htree *RTree[int32], lim Limits, w *budget) (*hotHits, error) {
	h := &hotHits{start: make([]int, 1, len(segs)+1), near: make([]bool, len(segs))}
	touches := 0
	for si, s := range segs {
		mine := own[si]
		own[si] = nil
		slices.SortFunc(mine, lexCmp)
		if err := w.spend(len(mine) * bitLen(len(mine))); err != nil {
			return nil, err
		}
		seed := false
		err := searchAlong(htree, pixelBounds(s), s.a, s.b, w, func(id int32) error {
			c := centers[id]
			switch {
			case farFromLine(s.a, s.b, c, 0.5):
				return w.spend(1)
			case c == s.a || c == s.b:
				return w.spend(1)
			case !hitsPixel(s.a, s.b, c):
				h.near[si] = true
				return w.spend(matchCost)
			}
			// Pixels other than the segment's own crossings are touches:
			// another vertex or crossing on it.
			_, crossing := slices.BinarySearchFunc(mine, c, lexCmp)
			if !crossing {
				touches++
				if touches > lim.maxIntersections() {
					return fmt.Errorf("geom: %s: more than %d touch points: %w", w.op, lim.maxIntersections(), ErrTooLarge)
				}
			}
			if orientG(s.a, s.b, c) == Collinear {
				h.ids = append(h.ids, ^id)
			} else {
				h.ids = append(h.ids, id)
				seed = seed || crossing
			}
			return w.spend(matchCost + 1 + bitLen(len(mine)))
		})
		if err != nil {
			return nil, err
		}
		h.start = append(h.start, len(h.ids))
		if seed {
			h.seeds = append(h.seeds, int32(si))
		}
	}
	return h, nil
}

// moving reports for each segment whether it moves: it misses the centre
// of the pixel of one of its own crossings, or of a hot pixel whose
// centre another moving segment is pulled to.
func (h *hotHits) moving(pixels int, w *budget) ([]bool, error) {
	n := len(h.start) - 1
	moves := make([]bool, n)
	if len(h.seeds) == 0 {
		return moves, nil
	}
	if err := w.spend(len(h.ids) + n + pixels); err != nil {
		return nil, err
	}
	// The segments that pass through each pixel off its centre: pixel p
	// has by[at[p]:at[p+1]] once by is filled.
	at := make([]int, pixels+1)
	total := 0
	for _, id := range h.ids {
		if id >= 0 {
			at[id]++
			total++
		}
	}
	sum := 0
	for p := range at {
		sum += at[p]
		at[p] = sum
	}
	by := make([]int32, total)
	for si := range n {
		for _, id := range h.of(si) {
			if id >= 0 {
				at[id]--
				by[at[id]] = int32(si)
			}
		}
	}
	pulls := make([]bool, pixels)
	todo := h.seeds
	for _, si := range todo {
		moves[si] = true
	}
	for len(todo) > 0 {
		si := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, id := range h.of(int(si)) {
			if id < 0 || pulls[id] {
				continue
			}
			pulls[id] = true
			for _, t := range by[at[id]:at[id+1]] {
				if !moves[t] {
					moves[t] = true
					todo = append(todo, t)
				}
			}
		}
	}
	return moves, nil
}

type snapDebug struct {
	hot   []Point
	paths [][]Point
}

type fragSplit struct {
	frag int
	c    Point
}

// fragMerger collects fragments, summing the changes of equal ones.
type fragMerger struct {
	at  map[[2]Point]int32
	out []frag
}

// add adds the piece p→q of a segment running in the a→b direction
// with winding changes d.
func (m *fragMerger) add(p, q Point, d [2]int32) {
	if lexLess(q, p) {
		p, q, d = q, p, [2]int32{-d[0], -d[1]}
	}
	k := [2]Point{p, q}
	if i, ok := m.at[k]; ok {
		m.out[i].d[0] += d[0]
		m.out[i].d[1] += d[1]
		return
	}
	m.at[k] = int32(len(m.out))
	m.out = append(m.out, frag{a: p, b: q, d: d})
}

// result drops fragments whose changes sum to zero and sorts the rest
// by end points.
func (m *fragMerger) result(w *budget) ([]frag, error) {
	kept := m.out[:0]
	for _, f := range m.out {
		if f.d != [2]int32{} {
			kept = append(kept, f)
		}
	}
	if err := w.spend(len(kept) * bitLen(len(kept))); err != nil {
		return nil, err
	}
	slices.SortFunc(kept, func(x, y frag) int {
		if c := lexCmp(x.a, y.a); c != 0 {
			return c
		}
		return lexCmp(x.b, y.b)
	})
	return kept, nil
}

// properCrossG is properCross for grid points.
func properCrossG(a, b, c, d Point) bool {
	if a == c || a == d || b == c || b == d {
		return false
	}
	o1, o2 := orientG(a, b, c), orientG(a, b, d)
	if o1 == Collinear || o2 == Collinear || o1 == o2 {
		return false
	}
	o3, o4 := orientG(c, d, a), orientG(c, d, b)
	return o3 != Collinear && o4 != Collinear && o3 != o4
}
