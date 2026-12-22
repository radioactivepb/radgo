package geom

import (
	"errors"
	"slices"
	"sort"
)

// errEngine reports a broken engine invariant. It never happens on any
// input the tests and fuzzers found; it exists so that a bug gives an
// error instead of an invalid result.
var errEngine = errors.New("geom: internal error: snapped arrangement is not planar")

// windFrags returns, for each fragment of a snapped arrangement (sorted
// by a, as snapRound returns them), the winding numbers of both inputs
// just below it. A sweep line over the fragment end points keeps the
// fragments it crosses in order; since fragments never cross, the order
// changes only at end points, and the winding below a new fragment is
// the winding above its neighbour below.
func windFrags(fs []frag, w *budget) ([][2]int32, error) {
	below := make([][2]int32, len(fs))
	above := make([][2]int32, len(fs))
	evs := make([]Point, 0, 2*len(fs))
	for _, f := range fs {
		evs = append(evs, f.a, f.b)
	}
	slices.SortFunc(evs, lexCmp)
	evs = slices.Compact(evs)
	if err := w.spend(len(evs) * bitLen(len(evs))); err != nil {
		return nil, err
	}
	var status, mid []int32
	next := 0
	for _, p := range evs {
		steps := 1
		lo := sort.Search(len(status), func(k int) bool {
			steps++
			f := &fs[status[k]]
			return f.b == p || orientG(f.a, f.b, p) != CounterClockwise
		})
		hi := lo
		for hi < len(status) && fs[status[hi]].b == p {
			hi++
		}
		if hi < len(status) && orientG(fs[status[hi]].a, fs[status[hi]].b, p) != Clockwise {
			return nil, errEngine // a fragment passes through p
		}
		first := next
		for next < len(fs) && fs[next].a == p {
			next++
		}
		mid = mid[:0]
		for k := first; k < next; k++ {
			mid = append(mid, int32(k))
		}
		if len(mid) > 1 {
			slices.SortFunc(mid, func(x, y int32) int { return -int(orientG(p, fs[x].b, fs[y].b)) })
		}
		steps += (len(status)-hi)/moveBatch + len(mid)*(1+bitLen(len(mid)))
		if err := w.spend(steps); err != nil {
			return nil, err
		}
		status = slices.Replace(status, lo, hi, mid...)
		var wb [2]int32
		if lo > 0 {
			wb = above[status[lo-1]]
		}
		for _, id := range mid {
			below[id] = wb
			wb[0] += fs[id].d[0]
			wb[1] += fs[id].d[1]
			above[id] = wb
		}
		// Fragments that became neighbours must not cross.
		cross := func(i, j int) bool {
			if i < 0 || j >= len(status) {
				return false
			}
			f, g := &fs[status[i]], &fs[status[j]]
			return properCrossG(f.a, f.b, g.a, g.b)
		}
		if cross(lo-1, lo) || (len(mid) > 0 && cross(lo+len(mid)-1, lo+len(mid))) {
			return nil, errEngine
		}
	}
	if len(status) != 0 {
		return nil, errEngine
	}
	return below, nil
}
