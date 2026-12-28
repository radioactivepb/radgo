package h265

import (
	"fmt"
	"math/bits"
)

// reader reads an RBSP bit by bit. The first error stays: after it every read
// gives zero, so a parser checks err at the ends of loops and of structures.
type reader struct {
	data []byte
	pos  int // in bits
	err  error
	// short is set when the error was running out of data.
	short bool
}

func (r *reader) fail(format string, a ...any) {
	if r.err == nil {
		r.err = fmt.Errorf("%w: "+format, append([]any{ErrData}, a...)...)
	}
}

func (r *reader) left() int { return len(r.data)*8 - r.pos }

// u reads n bits, at most 64.
func (r *reader) u(n int) uint64 {
	if r.err != nil {
		return 0
	}
	if n > r.left() {
		r.short = true
		r.fail("cut short")
		return 0
	}
	var v uint64
	for n > 0 {
		have := 8 - r.pos&7
		take := min(have, n)
		v = v<<take | uint64(r.data[r.pos>>3]>>(have-take))&(1<<take-1)
		r.pos += take
		n -= take
	}
	return v
}

func (r *reader) flag() bool { return r.u(1) != 0 }

// skip passes over n bits.
func (r *reader) skip(n int) {
	if r.err == nil && n > r.left() {
		r.short = true
		r.fail("cut short")
		return
	}
	r.pos += n
}

// ue reads an Exp-Golomb code (9.2).
func (r *reader) ue() uint32 {
	zeros := 0
	for r.err == nil && r.u(1) == 0 {
		if zeros++; zeros > 32 {
			r.fail("Exp-Golomb code too long")
		}
	}
	if r.err != nil {
		return 0
	}
	v := uint64(1)<<zeros - 1 + r.u(zeros)
	if v >= 1<<32-1 {
		r.fail("Exp-Golomb code too large")
		return 0
	}
	return uint32(v)
}

// se reads a signed Exp-Golomb code.
func (r *reader) se() int32 {
	k := r.ue()
	v := int32((uint64(k) + 1) / 2)
	if k&1 == 0 {
		return -v
	}
	return v
}

// uev reads ue(v) and checks that it is at most limit.
func (r *reader) uev(name string, limit uint32) uint32 {
	v := r.ue()
	if v > limit {
		r.fail("%s is %d, more than %d", name, v, limit)
		return 0
	}
	return v
}

// sev reads se(v) and checks its range.
func (r *reader) sev(name string, lo, hi int32) int32 {
	v := r.se()
	if v < lo || v > hi {
		r.fail("%s is %d, out of %d to %d", name, v, lo, hi)
		return 0
	}
	return v
}

// ceilLog2 is Ceil(Log2(n)) for n of at least 1.
func ceilLog2(n int) int { return bits.Len(uint(n - 1)) }

// bit returns a mask with bit i set when b.
func bit[T ~uint8 | ~uint16 | ~uint32](b bool, i int) T {
	if b {
		return 1 << i
	}
	return 0
}
