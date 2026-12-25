package d3d12

import "slices"

// Making a heap for each texture is slow, so textures are placed in larger
// ones. This file finds the places. It counts in pages, since that is what
// textures have to start at.

const (
	pageBytes = 64 << 10
	heapPages = 16 << 20 / pageBytes
	// Larger textures get heaps of their own.
	placedMost = heapPages / 4
)

// span is pages from at to end.
type span struct{ at, end int }

// block is a heap that textures are placed in.
type block struct {
	heap uintptr
	free []span // in order, with something between them
}

// arena is the blocks for one kind of texture.
type arena struct{ blocks []*block }

// place is where a texture is.
type place struct {
	b *block // nil for a heap of its own
	span
}

// take finds room for n pages, or returns false. It takes the smallest gap that
// is large enough, so that large ones stay.
func (a *arena) take(n int) (place, bool) {
	var best *block
	at := 0
	for _, b := range a.blocks {
		for i, s := range b.free {
			if size := s.end - s.at; size >= n && (best == nil || size < best.free[at].end-best.free[at].at) {
				best, at = b, i
			}
		}
	}
	if best == nil {
		return place{}, false
	}
	s := &best.free[at]
	p := place{best, span{s.at, s.at + n}}
	if s.at += n; s.at == s.end {
		best.free = slices.Delete(best.free, at, at+1)
	}
	return p, true
}

// add adds an empty heap.
func (a *arena) add(heap uintptr) {
	a.blocks = append(a.blocks, &block{heap, []span{{0, heapPages}}})
}

// give takes a place back. If that leaves two heaps empty it forgets one and
// returns it, to be released: one is kept for the next texture.
func (a *arena) give(p place) uintptr {
	b := p.b
	i, _ := slices.BinarySearchFunc(b.free, p.at, func(s span, at int) int { return s.at - at })
	b.free = slices.Insert(b.free, i, p.span)
	if i+1 < len(b.free) && b.free[i].end == b.free[i+1].at {
		b.free[i].end = b.free[i+1].end
		b.free = slices.Delete(b.free, i+1, i+2)
	}
	if i > 0 && b.free[i-1].end == b.free[i].at {
		b.free[i-1].end = b.free[i].end
		b.free = slices.Delete(b.free, i, i+1)
	}
	if !b.empty() || !slices.ContainsFunc(a.blocks, func(x *block) bool { return x != b && x.empty() }) {
		return 0
	}
	a.blocks = slices.DeleteFunc(a.blocks, func(x *block) bool { return x == b })
	return b.heap
}

func (b *block) empty() bool { return len(b.free) == 1 && b.free[0] == span{0, heapPages} }
