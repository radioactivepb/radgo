package av1hdr

import "fmt"

var errTruncated = fmt.Errorf("%w: truncated data", ErrInvalid)

// bitReader reads the syntax elements of headers. Reading past the end gives
// zero bits and sets err, so a caller checks once at the end.
type bitReader struct {
	b   []byte
	pos int // in bits
	err error
}

func (r *bitReader) bit() uint32 {
	i := r.pos >> 3
	if i >= len(r.b) {
		r.err = errTruncated
		return 0
	}
	v := uint32(r.b[i]>>(7-r.pos&7)) & 1
	r.pos++
	return v
}

// f is f(n), n <= 32.
func (r *bitReader) f(n int) uint32 {
	var x uint32
	for range n {
		x = x<<1 | r.bit()
	}
	return x
}

func (r *bitReader) flag() bool { return r.bit() != 0 }

// u8 is f(n) for n <= 8.
func (r *bitReader) u8(n int) uint8 { return uint8(r.f(n)) }

func (r *bitReader) uvlc() uint32 {
	lz := 0
	for r.bit() == 0 {
		lz++
		if r.err != nil || lz >= 32 {
			return 1<<32 - 1
		}
	}
	return r.f(lz) + 1<<lz - 1
}

// su is su(n): two's complement in n bits.
func (r *bitReader) su(n int) int {
	v := int(r.f(n))
	if m := 1 << (n - 1); v&m != 0 {
		v -= 2 * m
	}
	return v
}

// ns is ns(n), for n >= 1.
func (r *bitReader) ns(n int) int {
	w := floorLog2(n) + 1
	m := 1<<w - n
	v := int(r.f(w - 1))
	if v < m {
		return v
	}
	return v<<1 - m + int(r.bit())
}

// bytes is the number of whole or started bytes read.
func (r *bitReader) bytes() int { return (r.pos + 7) >> 3 }

// leb128 reads a leb128 value from b, returning it and its length.
func leb128(b []byte) (uint64, int, error) {
	var v uint64
	for i := range 8 {
		if i >= len(b) {
			return 0, 0, errTruncated
		}
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i]&0x80 == 0 {
			if v > 1<<32-1 {
				break
			}
			return v, i + 1, nil
		}
	}
	return 0, 0, invalid("leb128 value too large")
}

func floorLog2(x int) int {
	s := 0
	for x > 1 {
		x >>= 1
		s++
	}
	return s
}

// tileLog2 is the smallest k with blk<<k >= target.
func tileLog2(blk, target int) int {
	k := 0
	for blk<<k < target {
		k++
	}
	return k
}
