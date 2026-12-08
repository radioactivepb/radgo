//go:build av1wip

package av1

import "errors"

var errTruncated = errors.New("av1: truncated data")

// bitReader reads the uncompressed parts of the bitstream (f(n), uvlc,
// leb128, su, ns, le). Reading past the end yields zero bits and sets err.
type bitReader struct {
	b   []byte
	pos int // in bits
	err error
}

func (r *bitReader) bit() int {
	i := r.pos >> 3
	if i >= len(r.b) {
		r.err = errTruncated
		r.pos++
		return 0
	}
	v := int(r.b[i]>>(7-uint(r.pos&7))) & 1
	r.pos++
	return v
}

// f is f(n), n <= 32.
func (r *bitReader) f(n int) int {
	x := 0
	for i := 0; i < n; i++ {
		x = 2*x + r.bit()
	}
	return x
}

func (r *bitReader) flag() bool { return r.bit() != 0 }

func (r *bitReader) uvlc() uint32 {
	lz := 0
	for r.bit() == 0 {
		lz++
		if r.err != nil {
			return 0
		}
	}
	if lz >= 32 {
		return 1<<32 - 1
	}
	return uint32(r.f(lz)) + 1<<lz - 1
}

func (r *bitReader) su(n int) int {
	v := r.f(n)
	m := 1 << (n - 1)
	if v&m != 0 {
		v -= 2 * m
	}
	return v
}

func (r *bitReader) ns(n int) int {
	w := floorLog2(n) + 1
	m := 1<<w - n
	v := r.f(w - 1)
	if v < m {
		return v
	}
	return v<<1 - m + r.bit()
}

func (r *bitReader) le(n int) int {
	t := 0
	for i := 0; i < n; i++ {
		t += r.f(8) << (8 * i)
	}
	return t
}

func (r *bitReader) byteAlign() {
	r.pos = (r.pos + 7) &^ 7
}

// leb128 reads a leb128 value from b, returning it and its length.
func leb128(b []byte) (uint64, int, error) {
	var v uint64
	for i := 0; i < 8; i++ {
		if i >= len(b) {
			return 0, 0, errTruncated
		}
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i]&0x80 == 0 {
			return v, i + 1, nil
		}
	}
	return v, 8, nil
}

func floorLog2(x int) int {
	s := 0
	for x > 1 {
		x >>= 1
		s++
	}
	return s
}

func ceilLog2(x int) int {
	if x < 2 {
		return 0
	}
	i, p := 1, 2
	for p < x {
		i++
		p <<= 1
	}
	return i
}

func clip3(lo, hi, x int) int {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

func round2(x int, n uint) int {
	if n == 0 {
		return x
	}
	return (x + 1<<(n-1)) >> n
}

// round2w and round2Signedw are Round2 and Round2Signed on int64, for
// products that can exceed 32 bits (int is 32 bits on some platforms).
func round2w(x int64, n uint) int64 {
	if n == 0 {
		return x
	}
	return (x + 1<<(n-1)) >> n
}

func round2Signedw(x int64, n uint) int64 {
	if x >= 0 {
		return round2w(x, n)
	}
	return -round2w(-x, n)
}

func round2Signed(x int, n uint) int {
	if x >= 0 {
		return round2(x, n)
	}
	return -round2(-x, n)
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
