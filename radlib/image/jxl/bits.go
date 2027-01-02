package jxl

import (
	"encoding/binary"
	"math"
)

// bitReader reads bits, the lowest of each byte first. Past the end of the data
// it gives zeros and counts them.
type bitReader struct {
	data []byte
	at   int    // of the next byte to load
	acc  uint64 // the next bits, at the bottom
	n    uint   // how many there are
	over int    // bits that were loaded past the end
}

func newBitReader(data []byte) *bitReader { return &bitReader{data: data} }

// fill makes sure that acc has at least 56 bits.
func (r *bitReader) fill() {
	if r.at+8 <= len(r.data) {
		r.acc |= binary.LittleEndian.Uint64(r.data[r.at:]) << r.n
		r.at += int(63-r.n) >> 3
		r.n |= 56
		return
	}
	for r.n <= 56 {
		if r.at < len(r.data) {
			r.acc |= uint64(r.data[r.at]) << r.n
			r.at++
		} else {
			r.over += 8
		}
		r.n += 8
	}
}

// drop takes n bits, of which fill loaded at least as many.
func (r *bitReader) drop(n uint) {
	r.acc >>= n
	r.n -= n
}

// bits returns the next n bits, up to 32.
func (r *bitReader) bits(n uint) uint32 {
	if r.n < n {
		r.fill()
	}
	v := uint32(r.acc & (1<<n - 1))
	r.drop(n)
	return v
}

func (r *bitReader) bool() bool { return r.bits(1) != 0 }

// ended reports whether more bits were taken than there are.
func (r *bitReader) ended() bool { return r.over > int(r.n) }

func (r *bitReader) check() {
	if r.ended() {
		fail("unexpected end")
	}
}

// consumed is how many bits were taken.
func (r *bitReader) consumed() int { return 8*r.at + r.over - int(r.n) }

// earned ends the work if n things were read, which can take no bits at all,
// that are more than the bits before them can pay for. Without a limit of that
// kind a few bytes make a gigabyte. Up to free of them cost nothing.
func (r *bitReader) earned(n, free int64, what string) {
	if n-free > int64(r.consumed()) {
		tooLarge("%d %s in %d bits", n, what, r.consumed())
	}
}

// align goes to the next byte. The bits before it have to be 0.
func (r *bitReader) align() {
	if k := uint(-r.consumed() & 7); k > 0 && r.bits(k) != 0 {
		fail("padding is not zero")
	}
}

// skip goes n bits on.
func (r *bitReader) skip(n uint64) {
	r.check()
	if n > uint64(8*len(r.data)-r.consumed()) {
		fail("unexpected end")
	}
	at := r.consumed() + int(n)
	*r = bitReader{data: r.data, at: at >> 3}
	r.bits(uint(at & 7))
}

// A dist is one of the four ways to code a number: bits that are added to an
// offset, or the offset alone.
type dist struct {
	bits   uint
	offset uint32
}

func (r *bitReader) u32(a, b, c, d dist) uint32 {
	e := [4]dist{a, b, c, d}[r.bits(2)]
	return e.offset + r.bits(e.bits)
}

func (r *bitReader) u64() uint64 {
	switch r.bits(2) {
	case 0:
		return 0
	case 1:
		return 1 + uint64(r.bits(4))
	case 2:
		return 17 + uint64(r.bits(8))
	}
	v := uint64(r.bits(12))
	for shift := 12; r.bool(); shift += 8 {
		if shift == 60 {
			return v | uint64(r.bits(4))<<60
		}
		v |= uint64(r.bits(8)) << shift
	}
	return v
}

func (r *bitReader) f16() float32 {
	v := r.bits(16)
	sign, exp, frac := v>>15<<31, v>>10&31, v&1023
	switch exp {
	case 31:
		fail("a number is infinite")
	case 0:
		return math.Float32frombits(sign | math.Float32bits(float32(frac)/(1<<24)))
	}
	return math.Float32frombits(sign | (exp+112)<<23 | frac<<13)
}

func (r *bitReader) enum() uint32 { return r.u32(dist{0, 0}, dist{0, 1}, dist{4, 2}, dist{6, 18}) }

func unpackSigned(v uint32) int32 { return int32(v>>1) ^ -int32(v&1) }

// varLen8 reads a number up to 255, varLen16 one up to 65535.
func (r *bitReader) varLen8() int  { return r.varLen(3) }
func (r *bitReader) varLen16() int { return r.varLen(4) }

func (r *bitReader) varLen(n uint) int {
	if !r.bool() {
		return 0
	}
	n = uint(r.bits(n))
	return 1<<n + int(r.bits(n))
}

// extensions skips what later versions of the format add to a header.
func (r *bitReader) extensions() {
	var total uint64
	for set := r.u64(); set != 0; set &= set - 1 {
		n := r.u64()
		if total += n; total < n {
			fail("extensions are too long")
		}
	}
	if total > 0 {
		r.skip(total)
	}
}
