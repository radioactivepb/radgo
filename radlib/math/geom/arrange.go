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

// snapRound turns segments with grid end points into the snap-rounded
// arrangement (Hobby; Guibas and Marimont): every pixel that holds an
// input vertex or a crossing is hot, and every segment is rerouted
// through the centres of the hot pixels it passes through, in order.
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
	es := make([]RTreeEntry[int32], len(segs))
	for i, s := range segs {
		es[i] = RTreeEntry[int32]{Box: BoundsOf(s.a, s.b), Value: int32(i)}
	}
	if err := w.spend(len(segs) * bitLen(len(segs))); err != nil {
		return nil, err
	}
	stree := NewRTree(es)
	crossings := 0
	own := make([][]Point, len(segs)) // each segment's own crossing pixels
	for i, s := range segs {
		err := searchAlong(stree, es[i].Box, s.a, s.b, w, func(j int32) error {
			if int(j) <= i {
				return nil // the search for j tests this pair, and pays for both
			}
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
	hs := make([]RTreeEntry[Point], 0, len(hot))
	for c := range hot {
		hs = append(hs, RTreeEntry[Point]{Box: Rect{Point{c.X - 0.5, c.Y - 0.5}, Point{c.X + 0.5, c.Y + 0.5}}, Value: c})
	}
	// Map iteration order is random; sort so the R-tree, and with it
	// the work count, is the same every run.
	slices.SortFunc(hs, func(x, y RTreeEntry[Point]) int { return lexCmp(x.Value, y.Value) })
	if err := w.spend(len(hs) * bitLen(len(hs))); err != nil {
		return nil, err
	}
	htree := NewRTree(hs)
	if dbg != nil {
		for _, h := range hs {
			dbg.hot = append(dbg.hot, h.Value)
		}
	}

	// Reroute each segment and split its fragments at centres on them.
	touches := 0
	// Equal fragments are merged as they come, so memory stays in
	// proportion to the distinct fragments.
	m := fragMerger{at: map[[2]Point]int32{}}
	var cand, path []Point
	for si, s := range segs {
		box := BoundsOf(s.a, s.b)
		box = Rect{Point{box.Min.X - 0.5, box.Min.Y - 0.5}, Point{box.Max.X + 0.5, box.Max.Y + 0.5}}
		cand, path = cand[:0], path[:0]
		err := searchAlong(htree, box, s.a, s.b, w, func(c Point) error {
			switch {
			case farFromLine(s.a, s.b, c, 1):
				// Neither on the path nor on any fragment of it: those
				// lie within √2/2 of the line.
				return w.spend(1)
			case hitsPixel(s.a, s.b, c):
				path = append(path, c)
			default:
				cand = append(cand, c)
			}
			return w.spend(matchCost)
		})
		if err != nil {
			return nil, err
		}
		// Path vertices other than the ends and the segment's own
		// crossing pixels are touches: another vertex or crossing on it.
		mine := own[si]
		slices.SortFunc(mine, lexCmp)
		for _, c := range path {
			if _, found := slices.BinarySearchFunc(mine, c, lexCmp); c != s.a && c != s.b && !found {
				touches++
			}
		}
		if err := w.spend((len(path) + len(mine)) * (1 + bitLen(len(mine)))); err != nil {
			return nil, err
		}
		if touches > lim.maxIntersections() {
			return nil, fmt.Errorf("geom: %s: more than %d touch points: %w", w.op, lim.maxIntersections(), ErrTooLarge)
		}
		own[si] = nil
		dir := s.b.Sub(s.a)
		along := func(x, y Point) int { return dotCmpG(x, y, dir) }
		slices.SortFunc(path, along)
		if dbg != nil {
			dbg.paths = append(dbg.paths, slices.Clone(path))
		}
		if err := w.spend(len(path) * bitLen(len(path))); err != nil {
			return nil, err
		}
		// Centres of other hot pixels that lie exactly on a fragment.
		// The fragments run monotonically along dir, so only the one
		// whose ends bracket a centre along dir can hold it.
		var splits []fragSplit
		for _, c := range cand {
			k, found := slices.BinarySearchFunc(path, c, along)
			if found || k == 0 || k == len(path) {
				continue
			}
			p, q := path[k-1], path[k]
			if orientG(p, q, c) == Collinear && inBox(p, q, c) && c != p && c != q {
				splits = append(splits, fragSplit{k - 1, c})
			}
		}
		slices.SortFunc(splits, func(x, y fragSplit) int {
			if x.frag != y.frag {
				return cmp.Compare(x.frag, y.frag)
			}
			return along(x.c, y.c)
		})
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
