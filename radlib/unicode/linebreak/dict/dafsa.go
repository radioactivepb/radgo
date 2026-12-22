package dict

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// A dafsa is a minimal acyclic automaton over the byte-mapped words of
// one script: a trie with equal subtrees merged. It is one slice of
// edges; the edges leaving a node are stored together in label order,
// the last one flagged. An edge is
//
//	bits 0-7   label (the mapped byte)
//	bit 8      final: a word ends after this edge
//	bit 9      last edge of its node
//	bits 10-31 index of the target node's first edge; 0 if the target
//	           has no edges (edge 0 is never used, so 0 is free)
type dafsa struct {
	edges []uint32
	root  uint32 // index of the root's first edge; 0 for no words
	base  rune   // code point that maps to byte 0
	words int
}

const (
	edgeFinal   = 1 << 8
	edgeLast    = 1 << 9
	targetShift = 10
	maxEdges    = 1 << (32 - targetShift)
)

// mapRune maps r to the byte the word lists use, as ICU's offset
// transform does: r minus the block base, ZWNJ 0xFE, ZWJ 0xFF. A rune
// outside the block maps to 0xFF too (ICU passes U_SENTINEL, -1, to its
// byte trie, which reads it as 0xFF), so ZWJ and foreign runes match the
// same words; inside one script's run no foreign rune occurs.
func (d *dafsa) mapRune(r rune) byte {
	switch {
	case r == 0x200C:
		return 0xFE
	case r == 0x200D:
		return 0xFF
	}
	if delta := r - d.base; delta >= 0 && delta <= 0xFD {
		return byte(delta)
	}
	return 0xFF
}

// step follows the edge labelled b from node (the index of its first
// edge). It returns the target node, whether a word ends there, and
// false if there is no such edge.
func (d *dafsa) step(node uint32, b byte) (next uint32, final, ok bool) {
	if node == 0 {
		return 0, false, false
	}
	for i := node; ; i++ {
		e := d.edges[i]
		if l := byte(e); l == b {
			return e >> targetShift, e&edgeFinal != 0, true
		} else if l > b || e&edgeLast != 0 {
			return 0, false, false
		}
	}
}

// contains reports whether the runes of word form a word of the list.
func (d *dafsa) contains(word []rune) bool {
	if len(word) == 0 {
		return false
	}
	node, final := d.root, false
	for _, r := range word {
		var ok bool
		if node, final, ok = d.step(node, d.mapRune(r)); !ok {
			return false
		}
	}
	return final
}

// matches finds the words that start run, like ICU's
// BytesDictionaryMatcher::matches with maxLength len(run): it stores the
// lengths (in runes) of up to len(lengths) of them, shortest first, and
// returns how many it stored and how many runes it read. The count of
// runes read includes the rune that ended the match, as in ICU, so it can
// be one more than the longest prefix of run that starts a word.
func (d *dafsa) matches(run []rune, lengths []int) (count, read int) {
	node := d.root
	for i, r := range run {
		read = i + 1
		next, final, ok := d.step(node, d.mapRune(r))
		if !ok {
			break
		}
		if final && count < len(lengths) {
			lengths[count] = i + 1
			count++
		}
		if next == 0 { // a word ends here and no longer one starts with it
			break
		}
		node = next
	}
	return count, read
}

// errFormat is returned for a word list that cannot be read. The lists
// are embedded and checked by the tests, so it means a build problem.
var errFormat = errors.New("dict: bad word list")

const (
	fileMagic   = "RLBD"
	fileVersion = 1
)

// header is the start of a word list file (see SOURCES.md).
type header struct {
	base  rune
	count int
	tag   string
}

// readList decompresses a word list and calls fn with each word, in
// byte order, as mapped bytes. fn must not keep the slice.
func readList(gz []byte, fn func(w []byte)) (header, error) {
	var h header
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return h, err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return h, err
	}
	if len(raw) < 14 || string(raw[:4]) != fileMagic || raw[4] != fileVersion {
		return h, errFormat
	}
	h.base = rune(binary.LittleEndian.Uint32(raw[5:]))
	h.count = int(binary.LittleEndian.Uint32(raw[9:]))
	tl := int(raw[13])
	p := 14 + tl
	if p > len(raw) {
		return h, errFormat
	}
	h.tag = string(raw[14:p])
	var w [256]byte
	wl := 0
	for range h.count {
		if p+2 > len(raw) {
			return h, errFormat
		}
		pre, suf := int(raw[p]), int(raw[p+1])
		p += 2
		if pre > wl || pre+suf > len(w) || p+suf > len(raw) || pre+suf == 0 {
			return h, errFormat
		}
		copy(w[pre:], raw[p:p+suf])
		p += suf
		wl = pre + suf
		fn(w[:wl])
	}
	if p != len(raw) {
		return h, errFormat
	}
	return h, nil
}

// build makes the dafsa of a word list file with Daciuk's incremental
// algorithm for sorted input: the trie path of the previous word is kept
// open, and each node is merged with an equal one already built (or
// stored) as soon as no later word can add to it. Time is linear in the
// size of the list.
func build(gz []byte) (*dafsa, error) {
	b := &builder{out: make([]uint32, 1, 1<<16)}
	b.table = make([]uint32, 1<<14)
	var prev []byte
	var bad bool
	h, err := readList(gz, func(w []byte) {
		if bad {
			return
		}
		if prev != nil && bytes.Compare(prev, w) >= 0 {
			bad = true
			return
		}
		p := 0
		for p < len(prev) && prev[p] == w[p] {
			p++
		}
		b.closeTo(len(prev), p)
		for len(b.path) <= len(w) {
			b.path = append(b.path, nil)
		}
		for i := p; i < len(w); i++ {
			e := uint32(w[i])
			if i == len(w)-1 {
				e |= edgeFinal
			}
			b.path[i] = append(b.path[i], e)
		}
		prev = append(prev[:0], w...)
	})
	if err != nil {
		return nil, err
	}
	if bad || len(b.out) >= maxEdges {
		return nil, errFormat
	}
	b.closeTo(len(prev), 0)
	d := &dafsa{base: h.base, words: h.count}
	if len(b.path) > 0 {
		d.root = b.store(b.path[0])
	}
	if len(b.out) >= maxEdges {
		return nil, fmt.Errorf("dict: word list too large")
	}
	d.edges = make([]uint32, len(b.out)) // drop the slack of append
	copy(d.edges, b.out)
	return d, nil
}

type builder struct {
	out   []uint32   // edges of stored nodes; out[0] unused
	table []uint32   // open-addressing set of stored nodes (first edge index)
	used  int        // nodes in table
	path  [][]uint32 // edges of the open node at each depth; the last edge's target is the node one deeper
}

// closeTo stores the open nodes deeper than depth to (from depth from
// up), linking each to its parent's last edge.
func (b *builder) closeTo(from, to int) {
	for d := from; d > to; d-- {
		t := b.store(b.path[d])
		b.path[d] = b.path[d][:0]
		pe := b.path[d-1]
		pe[len(pe)-1] |= t << targetShift
	}
}

// store returns the index of a stored node with the given edges, storing
// it if there is none yet. A node with no edges is 0.
func (b *builder) store(edges []uint32) uint32 {
	n := len(edges)
	if n == 0 {
		return 0
	}
	edges[n-1] |= edgeLast
	h := uint32(2166136261)
	for _, e := range edges {
		h = (h ^ e) * 16777619
	}
	mask := uint32(len(b.table) - 1)
	for i := h & mask; ; i = (i + 1) & mask {
		at := b.table[i]
		if at == 0 {
			break
		}
		if int(at)+n <= len(b.out) && slicesEqual(b.out[at:int(at)+n], edges) {
			return at
		}
	}
	at := uint32(len(b.out))
	b.out = append(b.out, edges...)
	b.insert(at, h)
	return at
}

func (b *builder) insert(at, h uint32) {
	if 2*(b.used+1) > len(b.table) {
		old := b.table
		b.table = make([]uint32, 2*len(old))
		for _, v := range old {
			if v != 0 {
				b.put(v, b.hashAt(v))
			}
		}
	}
	b.put(at, h)
	b.used++
}

func (b *builder) put(at, h uint32) {
	mask := uint32(len(b.table) - 1)
	i := h & mask
	for b.table[i] != 0 {
		i = (i + 1) & mask
	}
	b.table[i] = at
}

func (b *builder) hashAt(at uint32) uint32 {
	h := uint32(2166136261)
	for i := at; ; i++ {
		e := b.out[i]
		h = (h ^ e) * 16777619
		if e&edgeLast != 0 {
			return h
		}
	}
}

func slicesEqual(a, b []uint32) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
