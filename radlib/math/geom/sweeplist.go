package geom

import "slices"

// sweepList is the sorted list of edges that a sweep line crosses, in
// blocks of at most sweepBlock, so that a change moves few entries
// however long the list is.
type sweepList struct {
	blocks [][]int32 // none is empty
}

const sweepBlock = 512

// sweepPos is a place in a sweepList: entry i of block b, or block
// len(blocks), entry 0 for the end.
type sweepPos struct{ b, i int }

// search returns the first place whose entry satisfies ok, which must be
// false for a first part of the list and true for the rest.
func (l *sweepList) search(ok func(id int32) bool) sweepPos {
	lo, hi := 0, len(l.blocks)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if bl := l.blocks[m]; ok(bl[len(bl)-1]) {
			hi = m
		} else {
			lo = m + 1
		}
	}
	if lo == len(l.blocks) {
		return sweepPos{lo, 0}
	}
	// The last entry satisfies ok.
	bl := l.blocks[lo]
	i, j := 0, len(bl)-1
	for i < j {
		m := int(uint(i+j) >> 1)
		if ok(bl[m]) {
			j = m
		} else {
			i = m + 1
		}
	}
	return sweepPos{lo, i}
}

// at returns the entry at p, and false at the end.
func (l *sweepList) at(p sweepPos) (int32, bool) {
	if p.b == len(l.blocks) {
		return 0, false
	}
	return l.blocks[p.b][p.i], true
}

// before returns the entry just below p, and false at the start.
func (l *sweepList) before(p sweepPos) (int32, bool) {
	if p.i > 0 {
		return l.blocks[p.b][p.i-1], true
	}
	if p.b == 0 {
		return 0, false
	}
	bl := l.blocks[p.b-1]
	return bl[len(bl)-1], true
}

// next returns the place after p, which must not be the end.
func (l *sweepList) next(p sweepPos) sweepPos {
	if p.i+1 < len(l.blocks[p.b]) {
		return sweepPos{p.b, p.i + 1}
	}
	return sweepPos{p.b + 1, 0}
}

// replace puts ids in place of the entries from lo up to hi and returns
// about how many entries it moved.
func (l *sweepList) replace(lo, hi sweepPos, ids []int32) int {
	if lo == hi && len(ids) == 0 {
		return 0
	}
	if n := len(l.blocks); lo.b == n && n > 0 {
		// The end of the list is also the end of its last block.
		lo = sweepPos{n - 1, len(l.blocks[n-1])}
		hi = lo
	}
	if lo.b < len(l.blocks) {
		bl := l.blocks[lo.b]
		end := -1 // where the part to replace ends, if in this block
		switch hi {
		case sweepPos{lo.b, hi.i}:
			end = hi.i
		case sweepPos{lo.b + 1, 0}:
			end = len(bl)
		}
		if n := len(bl) - (end - lo.i) + len(ids); end >= 0 && n > 0 && n <= sweepBlock {
			l.blocks[lo.b] = slices.Replace(bl, lo.i, end, ids...)
			return len(bl) - end + len(ids)
		}
	}
	// Rebuild the blocks that hold the two places.
	first, last := lo.b, hi.b
	var all []int32
	if first < len(l.blocks) {
		all = append(all, l.blocks[first][:lo.i]...)
	}
	all = append(all, ids...)
	if last < len(l.blocks) && (hi.i > 0 || last == first) {
		all = append(all, l.blocks[last][hi.i:]...)
		last++
	}
	var fresh [][]int32
	if len(all) > 0 && len(all) <= sweepBlock {
		fresh = [][]int32{slices.Grow(all, sweepBlock-len(all))}
	} else {
		// Leave the new blocks half empty.
		for part := range slices.Chunk(all, sweepBlock/2) {
			fresh = append(fresh, append(make([]int32, 0, sweepBlock), part...))
		}
	}
	// A block header is as large as six entries.
	moved := len(all) + 6*(len(l.blocks)-last+len(fresh))
	l.blocks = slices.Replace(l.blocks, first, last, fresh...)
	return moved
}
