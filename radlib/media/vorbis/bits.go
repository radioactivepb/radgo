package vorbis

import (
	"encoding/binary"
	"math/bits"
)

// bitReader reads the bit fields of a packet, the lowest bit of a byte
// first (section 2 of the specification).
type bitReader struct {
	b   []byte // not yet in buf
	buf uint64
	n   uint // bits in buf
	end bool // a read went past the end of the packet
}

func (r *bitReader) reset(p []byte) { *r = bitReader{b: p} }

// fill makes n at least 32, if there is that much.
func (r *bitReader) fill() {
	if len(r.b) >= 8 {
		// Bits above n are read again later, with the same value.
		r.buf |= binary.LittleEndian.Uint64(r.b) << r.n
		k := (63 - r.n) >> 3
		r.b = r.b[k:]
		r.n += k * 8
		return
	}
	for r.n <= 56 && len(r.b) > 0 {
		r.buf |= uint64(r.b[0]) << r.n
		r.b = r.b[1:]
		r.n += 8
	}
}

// past records a read past the end: it and all later ones give 0.
func (r *bitReader) past() {
	r.b, r.buf, r.n, r.end = nil, 0, 0, true
}

// skip drops k bits, of which there are enough in buf.
func (r *bitReader) skip(k uint) {
	r.buf >>= k
	r.n -= k
}

// read returns an unsigned number of k bits, at most 32.
func (r *bitReader) read(k uint) uint32 {
	if r.n < k {
		if r.fill(); r.n < k {
			r.past()
			return 0
		}
	}
	v := uint32(r.buf & (1<<k - 1))
	r.skip(k)
	return v
}

func (r *bitReader) flag() bool { return r.read(1) != 0 }

// ilog is the number of bits that x takes (section 9.2.1).
func ilog(x int) uint { return uint(bits.Len(uint(max(x, 0)))) }
