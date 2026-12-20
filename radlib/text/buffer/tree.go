package buffer

import "bytes"

// maxPiece bounds the length of a piece so that splitting one, or finding a
// line inside it, scans at most this many bytes.
var maxPiece = 4 << 10

// A piece is a run of text. Its data is a subslice of the original text or of
// the buffer's add area (see appendText). Pieces are never empty.
type piece struct {
	data   []byte
	addOff int // offset of data in the add area, or -1 (not extendable)
	nl     int // number of '\n' in data
}

func newPiece(data []byte, addOff int) piece {
	return piece{data: data, addOff: addOff, nl: bytes.Count(data, nl)}
}

var nl = []byte{'\n'}

// sub returns data[i:j] as a piece.
func (p piece) sub(i, j int) piece {
	q := piece{data: p.data[i:j], addOff: -1}
	if p.addOff >= 0 {
		q.addOff = p.addOff + i
	}
	switch {
	case i == 0 && j == len(p.data):
		q.nl = p.nl
	case j-i <= len(p.data)/2:
		q.nl = bytes.Count(q.data, nl)
	default:
		q.nl = p.nl - bytes.Count(p.data[:i], nl) - bytes.Count(p.data[j:], nl)
	}
	return q
}

// A node is an immutable AVL tree node. Every edit builds new nodes along
// the changed paths and shares the rest, so an old root stays a valid,
// unchanging copy of the text: that is what snapshots and undo keep.
type node struct {
	left, right *node
	p           piece
	size        int // bytes in the subtree
	nl          int // '\n' in the subtree
	h           int8
}

func height(t *node) int8 {
	if t == nil {
		return 0
	}
	return t.h
}

func size(t *node) int {
	if t == nil {
		return 0
	}
	return t.size
}

func lines(t *node) int {
	if t == nil {
		return 0
	}
	return t.nl
}

func mk(l *node, p piece, r *node) *node {
	h := height(l)
	if hr := height(r); hr > h {
		h = hr
	}
	return &node{
		left: l, right: r, p: p,
		size: size(l) + len(p.data) + size(r),
		nl:   lines(l) + p.nl + lines(r),
		h:    h + 1,
	}
}

func rotLeft(t *node) *node {
	r := t.right
	return mk(mk(t.left, t.p, r.left), r.p, r.right)
}

func rotRight(t *node) *node {
	l := t.left
	return mk(l.left, l.p, mk(l.right, t.p, t.right))
}

// join returns the tree l, p, r in that order; every piece of l comes
// before p and every piece of r after.
func join(l *node, p piece, r *node) *node {
	switch hl, hr := height(l), height(r); {
	case hl > hr+1:
		return joinRight(l, p, r)
	case hr > hl+1:
		return joinLeft(l, p, r)
	}
	return mk(l, p, r)
}

func joinRight(l *node, p piece, r *node) *node {
	if height(l.right) <= height(r)+1 {
		t := mk(l.right, p, r)
		if height(t) <= height(l.left)+1 {
			return mk(l.left, l.p, t)
		}
		return rotLeft(mk(l.left, l.p, rotRight(t)))
	}
	t := joinRight(l.right, p, r)
	u := mk(l.left, l.p, t)
	if height(t) <= height(l.left)+1 {
		return u
	}
	return rotLeft(u)
}

func joinLeft(l *node, p piece, r *node) *node {
	if height(r.left) <= height(l)+1 {
		t := mk(l, p, r.left)
		if height(t) <= height(r.right)+1 {
			return mk(t, r.p, r.right)
		}
		return rotRight(mk(rotLeft(t), r.p, r.right))
	}
	t := joinLeft(l, p, r.left)
	u := mk(t, r.p, r.right)
	if height(t) <= height(r.right)+1 {
		return u
	}
	return rotRight(u)
}

// join2 concatenates two trees.
func join2(l, r *node) *node {
	if l == nil {
		return r
	}
	if r == nil {
		return l
	}
	l, p := splitLast(l)
	return join(l, p, r)
}

// splitLast removes the last piece of a non-empty tree.
func splitLast(t *node) (*node, piece) {
	if t.right == nil {
		return t.left, t.p
	}
	r, p := splitLast(t.right)
	return join(t.left, t.p, r), p
}

// split divides t into the first off bytes and the rest.
func split(t *node, off int) (*node, *node) {
	if t == nil {
		return nil, nil
	}
	ls := size(t.left)
	n := len(t.p.data)
	switch {
	case off < ls:
		a, b := split(t.left, off)
		return a, join(b, t.p, t.right)
	case off > ls+n:
		a, b := split(t.right, off-ls-n)
		return join(t.left, t.p, a), b
	case off == ls:
		return t.left, join(nil, t.p, t.right)
	case off == ls+n:
		return join(t.left, t.p, nil), t.right
	}
	i := off - ls
	return join(t.left, t.p.sub(0, i), nil), join(nil, t.p.sub(i, n), t.right)
}

// build makes a balanced tree of pieces.
func build(ps []piece) *node {
	if len(ps) == 0 {
		return nil
	}
	m := len(ps) / 2
	return mk(build(ps[:m]), ps[m], build(ps[m+1:]))
}

// chunk cuts data into pieces of at most maxPiece bytes. Cuts fall on UTF-8
// sequence starts where possible, which keeps pieces readable on their own
// but is not required for correctness.
func chunk(data []byte, addOff int) []piece {
	var ps []piece
	for len(data) > 0 {
		n := len(data)
		if n > maxPiece {
			n = maxPiece
			for k := 0; k < 3 && n > 1 && data[n]&0xC0 == 0x80; k++ {
				n--
			}
		}
		ps = append(ps, newPiece(data[:n], addOff))
		data = data[n:]
		if addOff >= 0 {
			addOff += n
		}
	}
	return ps
}

// countNL returns the number of '\n' in the first off bytes of t.
func countNL(t *node, off int) int {
	c := 0
	for t != nil {
		ls := size(t.left)
		if off <= ls {
			t = t.left
			continue
		}
		c += lines(t.left)
		off -= ls
		if off <= len(t.p.data) {
			if off == len(t.p.data) {
				return c + t.p.nl
			}
			return c + bytes.Count(t.p.data[:off], nl)
		}
		c += t.p.nl
		off -= len(t.p.data)
		t = t.right
	}
	return c
}

// nthNL returns the offset of the k-th '\n' (k >= 1) in t, or -1.
func nthNL(t *node, k int) int {
	base := 0
	for t != nil {
		if k <= lines(t.left) {
			t = t.left
			continue
		}
		k -= lines(t.left)
		base += size(t.left)
		if k <= t.p.nl {
			d := t.p.data
			i := 0
			for {
				j := bytes.IndexByte(d[i:], '\n')
				i += j
				k--
				if k == 0 {
					return base + i
				}
				i++
			}
		}
		k -= t.p.nl
		base += len(t.p.data)
		t = t.right
	}
	return -1
}

// at returns the piece holding byte off (0 <= off < size(t)) and the
// offset of that piece.
func at(t *node, off int) (piece, int) {
	base := 0
	for {
		ls := size(t.left)
		if off < ls {
			t = t.left
			continue
		}
		off -= ls
		base += ls
		if off < len(t.p.data) {
			return t.p, base
		}
		off -= len(t.p.data)
		base += len(t.p.data)
		t = t.right
	}
}

// walk calls f for the pieces covering [start, end), each trimmed to that
// range, in order, until f returns false.
func walk(t *node, start, end int, f func([]byte) bool) bool {
	if t == nil || start >= end {
		return true
	}
	ls := size(t.left)
	if start < ls {
		if !walk(t.left, start, end, f) {
			return false
		}
	}
	n := len(t.p.data)
	if start < ls+n && end > ls {
		i, j := max(start-ls, 0), min(end-ls, n)
		if !f(t.p.data[i:j]) {
			return false
		}
	}
	if end > ls+n {
		return walk(t.right, start-ls-n, end-ls-n, f)
	}
	return true
}

// walkBack is walk in reverse order.
func walkBack(t *node, start, end int, f func([]byte) bool) bool {
	if t == nil || start >= end {
		return true
	}
	ls := size(t.left)
	n := len(t.p.data)
	if end > ls+n {
		if !walkBack(t.right, start-ls-n, end-ls-n, f) {
			return false
		}
	}
	if start < ls+n && end > ls {
		i, j := max(start-ls, 0), min(end-ls, n)
		if !f(t.p.data[i:j]) {
			return false
		}
	}
	if start < ls {
		return walkBack(t.left, start, end, f)
	}
	return true
}

func count(t *node) int {
	if t == nil {
		return 0
	}
	return count(t.left) + 1 + count(t.right)
}
