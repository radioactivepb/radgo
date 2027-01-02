package wavpack

import (
	"encoding/binary"
	"math"
	"math/bits"
)

// WavPack writes its bits from the lowest of a byte up.
type bitReader struct {
	b    []byte
	pos  int
	acc  uint64
	n    uint // bits in acc
	over uint // bits in acc that the stream does not have
	open bool
}

func (r *bitReader) reset(b []byte) { *r = bitReader{b: b, open: true} }

// fill brings the bits in acc to more than 56. Above those acc may already
// hold the bits that follow.
func (r *bitReader) fill() {
	if r.pos+8 <= len(r.b) {
		r.acc |= binary.LittleEndian.Uint64(r.b[r.pos:]) << (r.n & 63)
		r.pos += int((63 - r.n) >> 3)
		r.n |= 56
		return
	}
	for r.n <= 56 {
		if r.pos < len(r.b) {
			r.acc |= uint64(r.b[r.pos]) << r.n
			r.pos++
		} else {
			r.over += 8 // zeros
		}
		r.n += 8
	}
}

// overrun reports whether more bits were read than the stream holds.
func (r *bitReader) overrun() bool { return r.over > r.n }

func (r *bitReader) bit() uint32 {
	if r.n == 0 {
		r.fill()
	}
	v := uint32(r.acc) & 1
	r.acc >>= 1
	r.n--
	return v
}

// get reads n bits, at most 32.
func (r *bitReader) get(n uint) uint32 {
	if r.n < n {
		r.fill()
	}
	v := uint32(r.acc & (1<<n - 1))
	r.acc >>= n
	r.n -= n
	return v
}

// ones reads one bits up to and with the zero that ends them, and returns
// how many there were. After limit ones no zero is read.
func (r *bitReader) ones(limit int) int {
	if r.n <= uint(limit) {
		r.fill()
	}
	k := bits.TrailingZeros64(^r.acc)
	if k >= limit {
		r.acc >>= limit
		r.n -= uint(limit)
		return limit
	}
	r.acc >>= k + 1
	r.n -= uint(k) + 1
	return k
}

// elias reads a number written as its length in ones and then its bits but
// the highest.
func (r *bitReader) elias() (uint32, bool) {
	n := r.ones(33)
	switch {
	case n == 33:
		return 0, false
	case n < 2:
		return uint32(n), true
	}
	n--
	return r.get(uint(n)) | 1<<n, true
}

// code reads a number from 0 to max, in one bit less for the low ones when
// max+1 is no power of two.
func (r *bitReader) code(max uint32) uint32 {
	if max < 2 {
		if max == 1 {
			return r.bit()
		}
		return 0
	}
	n := uint(bits.Len32(max))
	if r.n < n {
		r.fill()
	}
	extras := uint32(1<<n) - max - 1
	code, used := uint32(r.acc)&(1<<(n-1)-1), n-1
	if code >= extras {
		code = code<<1 - extras + uint32(r.acc>>(used&63))&1
		used = n
	}
	r.acc >>= used & 63
	r.n -= used
	return code
}

// codeSign is code and then the sign bit, in one step: what every sample of
// a lossless file ends with. Which of the two lengths a number has is as
// good as random, so no branch waits on it.
func (r *bitReader) codeSign(max uint32) (code, sign uint32) {
	if max == 0 {
		return 0, r.bit()
	}
	n := uint(bits.Len32(max))
	if r.n <= n {
		r.fill()
	}
	acc, short := r.acc, n-1
	extras := uint32(1<<n) - max - 1
	code = uint32(acc) & (1<<(short&63) - 1)
	long := uint32((int64(extras) - 1 - int64(code)) >> 63) // all ones for a long one
	code ^= (code ^ (code<<1 - extras + uint32(acc>>(short&63))&1)) & long
	used := short + uint(long&1)
	sign = uint32(acc>>(used&63)) & 1
	used++
	r.acc = acc >> (used & 63)
	r.n -= used
	return code, sign
}

// The logarithms that the format stores values as, in 8.8 fixed point, and
// their inverse.
var log2Table, exp2Table = func() (l, e [256]uint8) {
	for i := range 256 {
		l[i] = uint8(math.Log2(1+float64(i)/256)*256 + 0.5)
		e[i] = uint8((math.Pow(2, float64(i)/256)-1)*256 + 0.5)
	}
	return l, e
}()

func wpLog2(v uint32) uint32 {
	v += v >> 9
	n := bits.Len32(v)
	var m uint32
	if n <= 8 {
		m = v << (9 - n)
	} else {
		m = v >> (n - 9)
	}
	return uint32(n)<<8 + uint32(log2Table[m&0xff])
}

func wpExp2(log int) int32 {
	if log < 0 {
		return -wpExp2(-log)
	}
	v := uint32(exp2Table[log&0xff]) | 0x100
	if log >>= 8; log <= 9 {
		return int32(v >> (9 - log))
	}
	return int32(v << ((log - 9) & 0x1f))
}

const (
	limitOnes = 16
	slowShift = 8
	slowRound = 1 << (slowShift - 1)
)

// channelWords is the state of the entropy code of one channel.
type channelWords struct {
	median     [3]uint32
	slowLevel  uint32
	errorLimit uint32 // of the lossy code, 0 when lossless
}

// words reads the residuals of a block: a Golomb code whose three steps
// follow the medians of what came before.
type words struct {
	holdingOne, holdingZero bool
	zeros                   uint32 // a run of zeros that is left
	c                       [2]channelWords
	bitrate, bitrateDelta   [2]uint32
}

func (c *channelWords) med(i int) uint32 { return c.median[i]>>4 + 1 }

func (c *channelWords) inc(i int) {
	d := uint32(128 >> i)
	c.median[i] += (c.median[i] + d) / d * 5
}

func (c *channelWords) dec(i int) {
	d := uint32(128 >> i)
	c.median[i] -= (c.median[i] + d - 2) / d * 2
}

// updateLimits sets how far a lossy residual may be off, before the first
// channel of a frame.
func (w *words) updateLimits(flags uint32) {
	w.bitrate[0] += w.bitrateDelta[0]
	rate0 := int(w.bitrate[0] >> 16)
	limit := func(slow uint32, rate int) uint32 {
		if s := int((slow + slowRound) >> slowShift); s-rate > -0x100 {
			return uint32(wpExp2(s - rate + 0x100))
		}
		return 0
	}
	if flags&monoData != 0 {
		if flags&hybridBitrate != 0 {
			w.c[0].errorLimit = limit(w.c[0].slowLevel, rate0)
		} else {
			w.c[0].errorLimit = uint32(wpExp2(rate0))
		}
		return
	}
	w.bitrate[1] += w.bitrateDelta[1]
	rate1 := int(w.bitrate[1] >> 16)
	if flags&hybridBitrate == 0 {
		w.c[0].errorLimit = uint32(wpExp2(rate0))
		w.c[1].errorLimit = uint32(wpExp2(rate1))
		return
	}
	if flags&hybridBalance != 0 {
		s0 := int((w.c[0].slowLevel + slowRound) >> slowShift)
		s1 := int((w.c[1].slowLevel + slowRound) >> slowShift)
		switch balance := (s1 - s0 + rate1 + 1) >> 1; {
		case balance > rate0:
			rate0, rate1 = 0, rate0*2
		case -balance > rate0:
			rate0, rate1 = rate0*2, 0
		default:
			rate0, rate1 = rate0-balance, rate0+balance
		}
	}
	w.c[0].errorLimit = limit(w.c[0].slowLevel, rate0)
	w.c[1].errorLimit = limit(w.c[1].slowLevel, rate1)
}

// next reads the residual of channel ch. In a hybrid block with its
// correction stream, corr is that and the second result is what the lossy
// residual lacks. ok is false when the stream is damaged.
func (w *words) next(r, corr *bitReader, ch int, flags uint32) (value, correction int32, ok bool) {
	c := &w.c[ch]
	if w.c[0].median[0] < 2 && !w.holdingZero && !w.holdingOne && w.c[1].median[0] < 2 {
		if w.zeros > 0 {
			if w.zeros--; w.zeros > 0 {
				c.slowLevel -= (c.slowLevel + slowRound) >> slowShift
				return 0, 0, true
			}
		} else {
			if w.zeros, ok = r.elias(); !ok {
				return 0, 0, false
			}
			if w.zeros > 0 {
				c.slowLevel -= (c.slowLevel + slowRound) >> slowShift
				w.c[0].median, w.c[1].median = [3]uint32{}, [3]uint32{}
				return 0, 0, true
			}
		}
	}

	var ones uint32
	if w.holdingZero {
		w.holdingZero = false
	} else {
		n := r.ones(limitOnes)
		if n == limitOnes {
			// Sixteen ones and a zero, or an escape behind seventeen.
			if r.bit() != 0 {
				return 0, 0, false
			}
			e, ok := r.elias()
			if !ok {
				return 0, 0, false
			}
			ones = e + limitOnes
		} else {
			ones = uint32(n)
		}
		odd := ones&1 != 0
		ones >>= 1
		if w.holdingOne {
			ones++
		}
		w.holdingOne, w.holdingZero = odd, !odd
	}

	if flags&hybrid != 0 && ch == 0 {
		w.updateLimits(flags)
	}

	var low, high uint32
	switch {
	case ones == 0:
		high = c.med(0) - 1
		c.dec(0)
	case ones == 1:
		low = c.med(0)
		c.inc(0)
		high = low + c.med(1) - 1
		c.dec(1)
	default:
		low = c.med(0)
		c.inc(0)
		low += c.med(1)
		c.inc(1)
		if ones == 2 {
			high = low + c.med(2) - 1
			c.dec(2)
		} else {
			low += (ones - 2) * c.med(2)
			high = low + c.med(2) - 1
			c.inc(2)
		}
	}
	low &= 0x7fffffff
	high &= 0x7fffffff
	high = max(high, low)

	mid := uint32((uint64(high) + uint64(low) + 1) >> 1)
	var sign uint32
	if c.errorLimit == 0 {
		mid, sign = r.codeSign(high - low)
		mid += low
	} else {
		for high-low > c.errorLimit {
			if r.bit() != 0 {
				low = mid
				mid = uint32((uint64(high) + uint64(low) + 1) >> 1)
			} else {
				high = mid - 1
				mid = uint32((uint64(high) + uint64(low) + 1) >> 1)
			}
		}
		sign = r.bit()
	}
	if corr != nil && c.errorLimit != 0 {
		v := corr.code(high-low) + low
		if sign != 0 {
			correction = int32(mid - v)
		} else {
			correction = int32(v - mid)
		}
	}
	if flags&hybridBitrate != 0 {
		c.slowLevel -= (c.slowLevel + slowRound) >> slowShift
		c.slowLevel += wpLog2(mid)
	}
	value = int32(mid)
	if sign != 0 {
		value = ^value
	}
	return value, correction, true
}
