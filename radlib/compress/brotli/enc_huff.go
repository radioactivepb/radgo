package brotli

import "sort"

// ---- bit writer (LSB first) ----

type bitWriter struct {
	out []byte
	acc uint64
	n   uint
}

// write appends the low n bits of v (n <= 32).
func (b *bitWriter) write(v uint64, n uint) {
	b.acc |= (v & (1<<n - 1)) << b.n
	b.n += n
	for b.n >= 32 {
		b.out = append(b.out, byte(b.acc), byte(b.acc>>8), byte(b.acc>>16), byte(b.acc>>24))
		b.acc >>= 32
		b.n -= 32
	}
}

// align pads with zero bits to a byte boundary.
func (b *bitWriter) align() {
	if r := b.n % 8; r != 0 {
		b.write(0, 8-r)
	}
}

// bytes flushes whole bytes and returns the output; the writer must be
// byte aligned.
func (b *bitWriter) flushBytes() {
	for b.n >= 8 {
		b.out = append(b.out, byte(b.acc))
		b.acc >>= 8
		b.n -= 8
	}
}

type bitMark struct {
	n   int
	acc uint64
	bn  uint
}

func (b *bitWriter) mark() bitMark           { return bitMark{len(b.out), b.acc, b.n} }
func (b *bitWriter) rewind(m bitMark)        { b.out, b.acc, b.n = b.out[:m.n], m.acc, m.bn }
func (b *bitWriter) bitLen() int             { return len(b.out)*8 + int(b.n) }
func (b *bitWriter) sinceBits(m bitMark) int { return b.bitLen() - (m.n*8 + int(m.bn)) }

// ---- Huffman code construction ----

// huffLengths sets length-limited code lengths (package-merge) for the
// counts. Symbols with zero count get length 0. With one used symbol its
// length is 0 as well (Brotli codes it with zero bits).
func huffLengths(lens []uint8, count []uint32, maxLen int) {
	type item struct {
		w    uint64
		sym  int
		a, b int
	}
	clear(lens)
	var leaves []item
	for s, c := range count {
		if c != 0 {
			leaves = append(leaves, item{w: uint64(c), sym: s})
		}
	}
	n := len(leaves)
	if n < 2 {
		return
	}
	sort.Slice(leaves, func(i, j int) bool {
		if leaves[i].w != leaves[j].w {
			return leaves[i].w < leaves[j].w
		}
		return leaves[i].sym < leaves[j].sym
	})
	lists := make([][]item, maxLen)
	lists[0] = leaves
	for l := 1; l < maxLen; l++ {
		prev := lists[l-1]
		merged := make([]item, 0, n+len(prev)/2)
		i, j := 0, 0
		np := len(prev) / 2
		for i < n || j < np {
			if j >= np || (i < n && leaves[i].w <= prev[2*j].w+prev[2*j+1].w) {
				merged = append(merged, leaves[i])
				i++
			} else {
				merged = append(merged, item{w: prev[2*j].w + prev[2*j+1].w, sym: -1, a: 2 * j, b: 2*j + 1})
				j++
			}
		}
		lists[l] = merged
	}
	var walk func(l, i int)
	walk = func(l, i int) {
		it := lists[l][i]
		if it.sym >= 0 {
			lens[it.sym]++
			return
		}
		walk(l-1, it.a)
		walk(l-1, it.b)
	}
	for i := 0; i < 2*n-2; i++ {
		walk(maxLen-1, i)
	}
}

// huffCodes computes canonical codes, bit-reversed for LSB-first output.
func huffCodes(codes []uint16, lens []uint8) {
	var count [16]int
	for _, l := range lens {
		count[l]++
	}
	count[0] = 0
	var next [16]uint32
	code := uint32(0)
	for l := 1; l < 16; l++ {
		code = (code + uint32(count[l-1])) << 1
		next[l] = code
	}
	for s, l := range lens {
		if l == 0 {
			codes[s] = 0
			continue
		}
		codes[s] = uint16(reverseBits(next[l], uint(l)))
		next[l]++
	}
}

// prefixCode is an encoding table for one Brotli prefix code.
type prefixCode struct {
	lens   []uint8
	codes  []uint16
	single int // the only symbol used, when lens are all zero
}

func (p *prefixCode) build(count []uint32) {
	if cap(p.lens) < len(count) {
		p.lens = make([]uint8, len(count))
		p.codes = make([]uint16, len(count))
	}
	p.lens = p.lens[:len(count)]
	p.codes = p.codes[:len(count)]
	huffLengths(p.lens, count, 15)
	p.single = 0
	for s, c := range count {
		if c != 0 {
			p.single = s
		}
	}
	// Brotli's simple codes with three symbols must be 1,2,2 and with four
	// 2,2,2,2 or 1,2,3,3; package-merge always gives one of those.
	huffCodes(p.codes, p.lens)
}

func (p *prefixCode) put(b *bitWriter, s int) {
	b.write(uint64(p.codes[s]), uint(p.lens[s]))
}

// cost returns the bits to code count with the lengths.
func (p *prefixCode) cost(count []uint32) int {
	c := 0
	for s, n := range count {
		c += int(n) * int(p.lens[s])
	}
	return c
}

// store writes the prefix code description (RFC 7932 section 3.4/3.5).
func (p *prefixCode) store(b *bitWriter, alphabet int) {
	var used []int
	for s, l := range p.lens {
		if l != 0 {
			used = append(used, s)
		}
	}
	if len(used) <= 1 {
		// simple code with one symbol (zero bits per use)
		s := p.single
		if len(used) == 1 {
			s = used[0]
		}
		b.write(1, 2)
		b.write(0, 2)
		b.write(uint64(s), bitsFor(alphabet))
		return
	}
	if len(used) <= 4 {
		sort.Slice(used, func(i, j int) bool {
			if p.lens[used[i]] != p.lens[used[j]] {
				return p.lens[used[i]] < p.lens[used[j]]
			}
			return used[i] < used[j]
		})
		b.write(1, 2)
		b.write(uint64(len(used)-1), 2)
		for _, s := range used {
			b.write(uint64(s), bitsFor(alphabet))
		}
		if len(used) == 4 {
			if p.lens[used[0]] == 1 {
				b.write(1, 1)
			} else {
				b.write(0, 1)
			}
		}
		return
	}
	storeComplex(b, p.lens)
}

// fixed code for code length code lengths: value -> (bits, length)
var clCodeBits = [6]uint8{0, 7, 3, 2, 1, 15}
var clCodeLen = [6]uint8{2, 4, 3, 2, 2, 4}

func storeComplex(b *bitWriter, lens []uint8) {
	// run-length code the lengths with symbols 0-15, 16 (repeat previous
	// nonzero) and 17 (repeat zero), as the reference encoder does
	last := len(lens)
	for last > 0 && lens[last-1] == 0 {
		last--
	}
	var syms, extra []uint8
	emit := func(s, e uint8) { syms = append(syms, s); extra = append(extra, e) }
	prev := uint8(8)
	for i := 0; i < last; {
		v := lens[i]
		r := 1
		for i+r < last && lens[i+r] == v {
			r++
		}
		i += r
		if v == 0 {
			if r == 11 {
				emit(0, 0)
				r--
			}
			if r < 3 {
				for ; r > 0; r-- {
					emit(0, 0)
				}
				continue
			}
			r -= 3
			start := len(syms)
			for {
				emit(17, uint8(r&7))
				r >>= 3
				if r == 0 {
					break
				}
				r--
			}
			reverse(syms[start:])
			reverse(extra[start:])
			continue
		}
		if prev != v {
			emit(v, 0)
			r--
		}
		prev = v
		if r == 7 {
			emit(v, 0)
			r--
		}
		if r < 3 {
			for ; r > 0; r-- {
				emit(v, 0)
			}
			continue
		}
		r -= 3
		start := len(syms)
		for {
			emit(16, uint8(r&3))
			r >>= 2
			if r == 0 {
				break
			}
			r--
		}
		reverse(syms[start:])
		reverse(extra[start:])
	}
	var count [18]uint32
	for _, s := range syms {
		count[s]++
	}
	var clLens [18]uint8
	huffLengths(clLens[:], count[:], 5)
	used := 0
	for _, c := range count {
		if c != 0 {
			used++
		}
	}
	if used == 1 {
		// one code length symbol: give it length 1 so it is written, and
		// the decoder reads it with zero bits
		for s, c := range count {
			if c != 0 {
				clLens[s] = 1
			}
		}
	}
	var clCodes [18]uint16
	huffCodes(clCodes[:], clLens[:])
	if used == 1 {
		clCodes = [18]uint16{}
	}
	// HSKIP: leading entries of codeLenOrder with length 0
	skip := 0
	if clLens[codeLenOrder[0]] == 0 && clLens[codeLenOrder[1]] == 0 {
		skip = 2
		if clLens[codeLenOrder[2]] == 0 {
			skip = 3
		}
	}
	n := 18
	if used > 1 {
		for n > 0 && clLens[codeLenOrder[n-1]] == 0 {
			n--
		}
	}
	b.write(uint64(skip), 2)
	for i := skip; i < n; i++ {
		l := clLens[codeLenOrder[i]]
		b.write(uint64(clCodeBits[l]), uint(clCodeLen[l]))
	}
	for i, s := range syms {
		if used > 1 {
			b.write(uint64(clCodes[s]), uint(clLens[s]))
		}
		switch s {
		case 16:
			b.write(uint64(extra[i]), 2)
		case 17:
			b.write(uint64(extra[i]), 3)
		}
	}
}

func reverse(s []uint8) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}
