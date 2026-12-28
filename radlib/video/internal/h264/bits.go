package h264

import "math/bits"

// bitReader reads a raw byte sequence payload. Past the end it gives zeros
// and notes that.
type bitReader struct {
	b   []byte
	pos int // in bits
	bad bool
}

func (r *bitReader) u(n int) uint32 {
	if n > len(r.b)*8-r.pos {
		r.bad, r.pos = true, len(r.b)*8
		return 0
	}
	var v uint64
	at, end := r.pos>>3, (r.pos+n+7)>>3
	for _, c := range r.b[at:end] { // at most 5
		v = v<<8 | uint64(c)
	}
	v >>= uint(end*8 - r.pos - n)
	r.pos += n
	return uint32(v & (1<<n - 1))
}

func (r *bitReader) flag() bool { return r.u(1) == 1 }

// ue reads an Exp-Golomb code. Those of 2^32-1 and more are errors.
func (r *bitReader) ue() uint32 {
	zeros := 0
	for !r.flag() {
		if zeros++; zeros > 31 || r.bad {
			r.bad = true
			return 0
		}
	}
	return 1<<zeros - 1 + r.u(zeros)
}

func (r *bitReader) se() int32 {
	v := r.ue()
	if v&1 == 1 {
		return int32(v/2 + 1)
	}
	return -int32(v / 2)
}

// ueMax is ue for a value that may be at most max.
func (r *bitReader) ueMax(max uint32) uint32 {
	v := r.ue()
	if v > max {
		r.bad = true
		return 0
	}
	return v
}

func (r *bitReader) seIn(min, max int32) int32 {
	v := r.se()
	if v < min || v > max {
		r.bad = true
		return 0
	}
	return v
}

// more reports whether there is more than the trailing bits.
func (r *bitReader) more() bool {
	n := len(r.b)
	for n > 0 && r.b[n-1] == 0 {
		n--
	}
	return n > 0 && r.pos < n*8-1-bits.TrailingZeros8(r.b[n-1])
}

// unescape appends to dst the payload of a NAL unit without its emulation
// prevention bytes, at most max bytes of it.
func unescape(dst, nal []byte, max int) []byte {
	zeros := 0
	for _, c := range nal {
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
		}
		if len(dst) >= max {
			break
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		dst = append(dst, c)
	}
	return dst
}
