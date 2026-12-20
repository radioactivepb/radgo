package zstd

import (
	"math"
	"math/bits"
	"sort"
)

// ---- forward bit writer (read backward by the decoder) ----

type bitWriter struct {
	out []byte
	acc uint64
	n   uint
}

// add appends the low n bits of v; n must be at most 32.
func (b *bitWriter) add(v uint64, n uint) {
	b.acc |= (v & (1<<n - 1)) << b.n
	b.n += n
	if b.n >= 32 {
		b.out = append(b.out, byte(b.acc), byte(b.acc>>8), byte(b.acc>>16), byte(b.acc>>24))
		b.acc >>= 32
		b.n -= 32
	}
}

// close writes the end marker bit and the remaining bytes.
func (b *bitWriter) close() []byte {
	b.add(1, 1)
	for b.n > 0 {
		b.out = append(b.out, byte(b.acc))
		b.acc >>= 8
		b.n -= min(b.n, 8)
	}
	return b.out
}

// ---- FSE encoding ----

type fseSymTT struct {
	deltaFindState int32
	deltaNbBits    uint32
}

type fseCTable struct {
	log   uint
	norm  []int16
	state []uint16
	sym   []fseSymTT
	rle   bool // RLE table: one symbol, no bits
	rleS  uint8
}

// build prepares the encoding table for a normalized distribution, using
// the same symbol spread as buildFSE.
func (t *fseCTable) build(norm []int16, log uint) {
	t.rle = false
	t.log = log
	t.norm = append(t.norm[:0], norm...)
	size := 1 << log
	mask := size - 1
	if cap(t.state) >= size {
		t.state = t.state[:size]
	} else {
		t.state = make([]uint16, size)
	}
	if cap(t.sym) >= len(norm) {
		t.sym = t.sym[:len(norm)]
	} else {
		t.sym = make([]fseSymTT, len(norm))
	}
	spread := make([]uint8, size)
	cumul := make([]int, len(norm)+1)
	high := size - 1
	for s, c := range norm {
		if c == -1 {
			cumul[s+1] = cumul[s] + 1
			spread[high] = uint8(s)
			high--
		} else {
			cumul[s+1] = cumul[s] + int(c)
		}
	}
	step := (size >> 1) + (size >> 3) + 3
	pos := 0
	for s, c := range norm {
		for i := 0; i < int(c); i++ {
			spread[pos] = uint8(s)
			pos = (pos + step) & mask
			for pos > high {
				pos = (pos + step) & mask
			}
		}
	}
	for u := 0; u < size; u++ {
		s := spread[u]
		t.state[cumul[s]] = uint16(size + u)
		cumul[s]++
	}
	total := 0
	for s, c := range norm {
		switch {
		case c == 0:
			t.sym[s] = fseSymTT{deltaNbBits: uint32((log+1)<<16 - uint(size))}
		case c == -1 || c == 1:
			t.sym[s] = fseSymTT{deltaNbBits: uint32(log<<16 - uint(size)), deltaFindState: int32(total - 1)}
			total++
		default:
			maxBitsOut := log - uint(bits.Len32(uint32(c-1))-1)
			minStatePlus := uint(c) << maxBitsOut
			t.sym[s] = fseSymTT{deltaNbBits: uint32(maxBitsOut<<16 - minStatePlus), deltaFindState: int32(total - int(c))}
			total += int(c)
		}
	}
}

func (t *fseCTable) setRLE(s uint8) {
	t.rle = true
	t.rleS = s
	t.log = 0
	t.norm = t.norm[:0]
}

// covers reports whether every symbol with a nonzero count can be coded.
func (t *fseCTable) covers(count []uint32) bool {
	if t.rle {
		for s, c := range count {
			if c != 0 && s != int(t.rleS) {
				return false
			}
		}
		return true
	}
	for s, c := range count {
		if c != 0 && (s >= len(t.norm) || t.norm[s] == 0) {
			return false
		}
	}
	return true
}

// cost estimates the bits to code count with the table.
func (t *fseCTable) cost(count []uint32) float64 {
	if t.rle {
		return 0
	}
	c := 0.0
	for s, n := range count {
		if n == 0 {
			continue
		}
		p := float64(t.norm[s])
		if p < 0 {
			p = 1
		}
		c += float64(n) * (float64(t.log) - math.Log2(p))
	}
	return c
}

type fseState struct {
	v uint32
	t *fseCTable
}

func (st *fseState) init(t *fseCTable, s uint8) {
	st.t = t
	if t.rle {
		return
	}
	tt := t.sym[s]
	nb := (tt.deltaNbBits + 1<<15) >> 16
	v := nb<<16 - tt.deltaNbBits
	st.v = uint32(t.state[int32(v>>nb)+tt.deltaFindState])
}

func (st *fseState) encode(b *bitWriter, s uint8) {
	t := st.t
	if t.rle {
		return
	}
	tt := t.sym[s]
	nb := (st.v + tt.deltaNbBits) >> 16
	b.add(uint64(st.v), uint(nb))
	st.v = uint32(t.state[int32(st.v>>nb)+tt.deltaFindState])
}

func (st *fseState) flush(b *bitWriter) {
	if st.t.rle {
		return
	}
	b.add(uint64(st.v), st.t.log)
}

// optimalLog picks a table log for n symbols drawn from maxSym+1 values,
// as FSE_optimalTableLog does.
func optimalLog(maxLog uint, n int, maxSym int) uint {
	maxBitsSrc := uint(bits.Len(uint(n-1))) - 2
	if n <= 1 {
		maxBitsSrc = 0
	}
	log := maxLog
	if maxBitsSrc < log {
		log = maxBitsSrc
	}
	minBitsSrc := uint(bits.Len(uint(n))) + 1
	minBitsSym := uint(bits.Len(uint(maxSym))) + 2
	minBits := min(minBitsSrc, minBitsSym)
	if minBits > log {
		log = minBits
	}
	return max(min(log, maxLog), 5)
}

// normalize scales counts (summing to total) to a distribution summing to
// 1<<log in which every present symbol has at least 1. With cap, no symbol
// gets more than half the table, so every state reads at least one bit.
func normalize(count []uint32, total int, log uint, capHalf bool) []int16 {
	size := 1 << log
	norm := make([]int16, len(count))
	if total == 0 {
		return norm
	}
	dist := size
	largest := -1
	for s, c := range count {
		if c == 0 {
			continue
		}
		v := int(float64(c)*float64(size)/float64(total) + 0.5)
		if v < 1 {
			v = 1
		}
		norm[s] = int16(v)
		dist -= v
		if largest < 0 || c > count[largest] {
			largest = s
		}
	}
	// Fix the rounding: take from or give to the symbols where it costs
	// least, measured by count*log2 ratio.
	for dist != 0 {
		best, bestCost := -1, math.Inf(1)
		for s, c := range count {
			if c == 0 {
				continue
			}
			n := float64(norm[s])
			var cost float64
			if dist > 0 {
				if capHalf && int(norm[s]) >= size/2 {
					continue
				}
				cost = -float64(c) * math.Log2((n+1)/n)
			} else {
				if norm[s] <= 1 {
					continue
				}
				cost = float64(c) * math.Log2(n/(n-1))
			}
			if cost < bestCost {
				best, bestCost = s, cost
			}
		}
		if best < 0 {
			best = largest
		}
		step := 1
		if dist > 0 {
			// big gaps: hand out in bulk to keep this loop short
			step = max(1, dist/8)
			if capHalf {
				step = min(step, size/2-int(norm[best]))
			}
			norm[best] += int16(step)
			dist -= step
		} else {
			step = max(1, min(-dist/8, int(norm[best])-1))
			norm[best] -= int16(step)
			dist += step
		}
	}
	if capHalf {
		for s := range norm {
			for int(norm[s]) > size/2 {
				// move the excess to the smallest other symbol
				o := -1
				for t := range norm {
					if t != s && norm[t] > 0 && (o < 0 || norm[t] < norm[o]) {
						o = t
					}
				}
				if o < 0 {
					break
				}
				norm[s]--
				norm[o]++
			}
		}
	}
	return norm
}

// writeNCount appends the FSE table description (FSE_writeNCount).
func writeNCount(dst []byte, norm []int16, log uint) []byte {
	last := len(norm) - 1
	for last > 0 && norm[last] == 0 {
		last--
	}
	alpha := last + 1
	size := 1 << log
	nbBits := int(log) + 1
	remaining := size + 1
	threshold := size
	var acc uint64
	n := 0
	put := func(v uint64, bits int) {
		acc |= v << n
		n += bits
		for n >= 8 {
			dst = append(dst, byte(acc))
			acc >>= 8
			n -= 8
		}
	}
	put(uint64(log-5), 4)
	sym := 0
	prev0 := false
	for sym < alpha && remaining > 1 {
		if prev0 {
			start := sym
			for sym < alpha && norm[sym] == 0 {
				sym++
			}
			for sym >= start+24 {
				start += 24
				put(0xFFFF, 16)
			}
			for sym >= start+3 {
				start += 3
				put(3, 2)
			}
			put(uint64(sym-start), 2)
		}
		count := int(norm[sym])
		sym++
		maxv := 2*threshold - 1 - remaining
		if count < 0 {
			remaining += count
		} else {
			remaining -= count
		}
		count++
		if count >= threshold {
			count += maxv
		}
		bitsUsed := nbBits
		if count < maxv {
			bitsUsed--
		}
		put(uint64(count), bitsUsed)
		prev0 = count == 1
		for remaining < threshold {
			nbBits--
			threshold >>= 1
		}
	}
	if n > 0 {
		dst = append(dst, byte(acc))
	}
	return dst
}

// ---- Huffman literals ----

const huffMaxBits = 11

type huffCTable struct {
	maxBits uint
	nb      [256]uint8
	code    [256]uint16
}

// finish computes maxBits and the codes from nb, in the order the
// decoder's table uses: by weight, then by symbol.
func (t *huffCTable) finish() {
	t.maxBits = 0
	for _, n := range t.nb {
		t.maxBits = max(t.maxBits, uint(n))
	}
	var rankStart [huffMaxBits + 2]int
	var rankCount [huffMaxBits + 2]int
	for _, n := range t.nb {
		if n != 0 {
			rankCount[t.maxBits+1-uint(n)]++
		}
	}
	cur := 0
	for w := 1; w <= int(t.maxBits); w++ {
		rankStart[w] = cur
		cur += rankCount[w] << (w - 1)
	}
	for s, n := range t.nb {
		if n == 0 {
			continue
		}
		w := t.maxBits + 1 - uint(n)
		t.code[s] = uint16(rankStart[w] >> (w - 1))
		rankStart[w] += 1 << (w - 1)
	}
}

func (t *huffCTable) covers(count *[256]uint32) bool {
	for s, c := range count {
		if c != 0 && t.nb[s] == 0 {
			return false
		}
	}
	return true
}

func (t *huffCTable) cost(count *[256]uint32) int {
	c := 0
	for s, n := range count {
		c += int(n) * int(t.nb[s])
	}
	return c
}

// buildHuff builds length-limited code lengths (package-merge) for the
// counts, which must hold at least two distinct symbols.
func (t *huffCTable) build(count *[256]uint32) {
	type item struct {
		w    uint64
		sym  int
		a, b int // children in the previous list, for packages
	}
	var leaves []item
	for s, c := range count {
		if c != 0 {
			leaves = append(leaves, item{w: uint64(c), sym: s})
		}
	}
	sort.Slice(leaves, func(i, j int) bool {
		if leaves[i].w != leaves[j].w {
			return leaves[i].w < leaves[j].w
		}
		return leaves[i].sym < leaves[j].sym
	})
	t.nb = [256]uint8{}
	n := len(leaves)
	maxLen := huffMaxBits
	// lists[l] holds the merged list at depth l; packages point into lists[l-1]
	lists := make([][]item, maxLen)
	lists[0] = leaves
	for l := 1; l < maxLen; l++ {
		prev := lists[l-1]
		var pk []item
		for i := 0; i+1 < len(prev); i += 2 {
			pk = append(pk, item{w: prev[i].w + prev[i+1].w, sym: -1, a: i, b: i + 1})
		}
		merged := make([]item, 0, n+len(pk))
		i, j := 0, 0
		for i < n || j < len(pk) {
			if j >= len(pk) || (i < n && leaves[i].w <= pk[j].w) {
				merged = append(merged, leaves[i])
				i++
			} else {
				merged = append(merged, pk[j])
				j++
			}
		}
		lists[l] = merged
	}
	// take the first 2n-2 items of the last list and count leaf uses
	var walk func(l, i int)
	walk = func(l, i int) {
		it := lists[l][i]
		if it.sym >= 0 {
			t.nb[it.sym]++
			return
		}
		walk(l-1, it.a)
		walk(l-1, it.b)
	}
	last := lists[maxLen-1]
	for i := 0; i < 2*n-2 && i < len(last); i++ {
		walk(maxLen-1, i)
	}
	t.finish()
}

// writeTable appends the Huffman tree description: weights of symbols
// 0..last-1, FSE-compressed or as 4-bit values, whichever is smaller. It
// returns nil if the table cannot be described.
func (t *huffCTable) writeTable(dst []byte) []byte {
	last := 255
	for t.nb[last] == 0 {
		last--
	}
	var w [256]uint8
	var count [huffMaxBits + 1]uint32
	for s := 0; s < last; s++ {
		if t.nb[s] != 0 {
			w[s] = uint8(t.maxBits + 1 - uint(t.nb[s]))
		}
		count[w[s]]++
	}
	nw := last
	var comp []byte
	if nw > 1 {
		comp = compressWeights(w[:nw], count[:])
	}
	if nw > 128 && comp == nil {
		return nil
	}
	if nw <= 128 && (comp == nil || len(comp) >= (nw+1)/2) {
		dst = append(dst, byte(127+nw))
		for i := 0; i < nw; i += 2 {
			dst = append(dst, w[i]<<4|w[i+1])
		}
		return dst
	}
	dst = append(dst, byte(len(comp)))
	return append(dst, comp...)
}

// compressWeights FSE-codes the weights with two interleaved states (log
// at most 6). It returns nil if that does not fit in 127 bytes.
func compressWeights(w []uint8, count []uint32) []byte {
	maxSym := len(count) - 1
	for maxSym > 0 && count[maxSym] == 0 {
		maxSym--
	}
	distinct := 0
	for _, c := range count {
		if c != 0 {
			distinct++
		}
	}
	if distinct < 2 {
		return nil // RLE weights are not representable; caller uses 4-bit form
	}
	log := optimalLog(6, len(w), maxSym)
	norm := normalize(count[:maxSym+1], len(w), log, true)
	out := writeNCount(nil, norm, log)
	var ct fseCTable
	ct.build(norm, log)
	var bw bitWriter
	var s1, s2 fseState
	i := len(w)
	if i&1 != 0 {
		s1.init(&ct, w[i-1])
		s2.init(&ct, w[i-2])
		s1.encode(&bw, w[i-3])
		i -= 3
	} else {
		s2.init(&ct, w[i-1])
		s1.init(&ct, w[i-2])
		i -= 2
	}
	for i > 0 {
		s2.encode(&bw, w[i-1])
		s1.encode(&bw, w[i-2])
		i -= 2
	}
	s2.flush(&bw)
	s1.flush(&bw)
	out = append(out, bw.close()...)
	if len(out) > 127 {
		return nil
	}
	// The decoder stops at the first state update that runs past the start
	// of the stream; make sure it gets exactly these weights back.
	full := append([]byte{byte(len(out))}, out...)
	got, n, _, err := decodeWeights(full)
	if err != nil || n != len(w) || string(got[:n]) != string(w) {
		return nil
	}
	return out
}

// encodeStream appends one Huffman-coded stream of lits.
func (t *huffCTable) encodeStream(dst []byte, lits []byte) []byte {
	bw := bitWriter{out: dst}
	for i := len(lits) - 1; i >= 0; i-- {
		s := lits[i]
		bw.add(uint64(t.code[s]), uint(t.nb[s]))
	}
	return bw.close()
}
