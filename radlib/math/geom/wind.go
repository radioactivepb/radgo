package geom

import (
	"errors"
	"slices"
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
	var status sweepList
	var mid []int32
	next := 0
	for _, p := range evs {
		steps := 1
		lo := status.search(func(id int32) bool {
			steps++
			f := &fs[id]
			return f.b == p || orientG(f.a, f.b, p) != CounterClockwise
		})
		hi := lo
		up, hasUp := status.at(hi)
		for hasUp && fs[up].b == p {
			hi = status.next(hi)
			up, hasUp = status.at(hi)
		}
		if hasUp && orientG(fs[up].a, fs[up].b, p) != Clockwise {
			return nil, errEngine // a fragment passes through p
		}
		down, hasDown := status.before(lo)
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
		steps += status.replace(lo, hi, mid)/moveBatch + len(mid)*(1+bitLen(len(mid)))
		if err := w.spend(steps); err != nil {
			return nil, err
		}
		var wb [2]int32
		if hasDown {
			wb = above[down]
		}
		for _, id := range mid {
			below[id] = wb
			wb[0] += fs[id].d[0]
			wb[1] += fs[id].d[1]
			above[id] = wb
		}
		// Fragments that became neighbours must not cross.
		cross := func(i, j int32) bool {
			f, g := &fs[i], &fs[j]
			return properCrossG(f.a, f.b, g.a, g.b)
		}
		if n := len(mid); n > 0 {
			if hasDown && cross(down, mid[0]) || hasUp && cross(mid[n-1], up) {
				return nil, errEngine
			}
		} else if hasDown && hasUp && cross(down, up) {
			return nil, errEngine
		}
	}
	if len(status.blocks) != 0 {
		return nil, errEngine
	}
	return below, nil
}
