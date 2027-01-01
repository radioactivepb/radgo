package mpeg4

import (
	"encoding/binary"
	"math/bits"
)

// bitReader reads bits, the highest of each byte first. After the end of the
// data it reads zeros.
type bitReader struct {
	data  []byte
	pos   int    // of the next byte to go into cache
	cache uint64 // the next bits, from the highest on
	n     int    // the number of bits in cache
}

func (b *bitReader) init(data []byte) { *b = bitReader{data: data} }

// fill makes sure that cache has at least 56 bits.
func (b *bitReader) fill() {
	if b.n >= 56 {
		return
	}
	if b.pos+8 <= len(b.data) {
		b.cache |= binary.BigEndian.Uint64(b.data[b.pos:]) >> (b.n & 63)
		k := (63 - b.n) >> 3
		b.pos += k
		b.n += 8 * k
		return
	}
	for b.n < 56 {
		if b.pos < len(b.data) {
			b.cache |= uint64(b.data[b.pos]) << (56 - b.n)
		}
		b.pos++
		b.n += 8
	}
}

func (b *bitReader) skip(n int) {
	b.cache <<= n & 63
	b.n -= n
}

// peek returns the next n bits, 1 to 32, and leaves them there.
func (b *bitReader) peek(n int) uint32 {
	b.fill()
	return uint32(b.cache >> (64 - n))
}

// get returns the next n bits, 0 to 32.
func (b *bitReader) get(n int) uint32 {
	b.fill()
	v := uint32(b.cache >> 1 >> (63 - n))
	b.skip(n)
	return v
}

func (b *bitReader) flag() bool { return b.get(1) != 0 }

// at is the number of bits that were read.
func (b *bitReader) at() int { return 8*b.pos - b.n }

// over reports whether more bits were read than there are.
func (b *bitReader) over() bool { return b.at() > 8*len(b.data) }

// stuffed reports whether all that is left is the filling at the end of a
// packet: a zero and then ones up to the next whole byte.
func (b *bitReader) stuffed() bool {
	left := 8*len(b.data) - b.at()
	return left >= 1 && left <= 8 && b.peek(left) == 1<<(left-1)-1
}

// signed returns the next n bits as the difference that they stand for: those
// that begin with a zero are negative.
func (b *bitReader) signed(n int) int32 {
	if n == 0 {
		return 0
	}
	v := int32(b.get(n))
	if v>>(n-1) == 0 {
		v -= 1<<n - 1
	}
	return v
}

// bitsFor is the number of bits that hold the numbers below n, at least one.
func bitsFor(n int) int { return max(1, bits.Len(uint(n-1))) }
