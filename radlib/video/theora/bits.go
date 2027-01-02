package theora

import "encoding/binary"

// bitReader reads bits, the highest of each byte first. Past the end of the
// data it gives zeros and counts them.
type bitReader struct {
	data []byte
	at   int    // of the next byte to load
	acc  uint64 // the next bits, at the top
	n    int    // how many of them come from data or were counted in over
	over int    // bits that were loaded past the end
}

func newBitReader(data []byte) bitReader { return bitReader{data: data} }

// fill makes sure that acc has at least 56 bits.
func (r *bitReader) fill() {
	if r.at+8 <= len(r.data) {
		r.acc |= binary.BigEndian.Uint64(r.data[r.at:]) >> r.n
		k := (63 - r.n) >> 3
		r.at += k
		r.n += 8 * k
		return
	}
	for r.n <= 56 {
		if r.at < len(r.data) {
			r.acc |= uint64(r.data[r.at]) << (56 - r.n)
			r.at++
		} else {
			r.over += 8
		}
		r.n += 8
	}
}

// drop takes n bits, of which fill loaded at least as many.
func (r *bitReader) drop(n int) {
	r.acc <<= n
	r.n -= n
}

// bits returns the next n bits, up to 32.
func (r *bitReader) bits(n int) int {
	if r.n < n {
		r.fill()
	}
	v := int(r.acc >> 1 >> (63 - n))
	r.drop(n)
	return v
}

func (r *bitReader) bit() int { return r.bits(1) }

// ended reports whether more bits were taken than there are.
func (r *bitReader) ended() bool { return r.over > r.n }
