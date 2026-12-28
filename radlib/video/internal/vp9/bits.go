package vp9

import "fmt"

var errTruncated = fmt.Errorf("%w: truncated data", ErrInvalid)

// bitReader reads the uncompressed header. Reading past the end gives zero
// bits and sets err, so a caller checks once at the end.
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

// su is su(n): the magnitude, then the sign.
func (r *bitReader) su(n int) int {
	v := int(r.f(n))
	if r.flag() {
		return -v
	}
	return v
}

// bytes is the number of whole or started bytes read.
func (r *bitReader) bytes() int { return (r.pos + 7) >> 3 }
