package alac

import (
	"encoding/binary"
	"math/bits"
)

// padding is how many bytes behind a packet bitReader may load.
const padding = 8

// bitReader reads a packet, most significant bit first. The slice has padding
// bytes of zeros behind the packet. Reading goes on past the end, with
// zeros; over tells.
type bitReader struct {
	b   []byte
	pos int // in bits
	end int // of the packet, in bits
}

// word returns the next bits at the top of a word, at least 57 of them.
func (r *bitReader) word() uint64 {
	if i := r.pos >> 3; i <= len(r.b)-8 {
		return binary.BigEndian.Uint64(r.b[i:]) << (r.pos & 7)
	}
	return 0
}

// read returns the next n bits, 1 to 32.
func (r *bitReader) read(n int) uint32 {
	v := uint32(r.word() >> (64 - n))
	r.pos += n
	return v
}

// signed is read for a two's complement number.
func (r *bitReader) signed(n int) int32 {
	v := int32(int64(r.word()) >> (64 - n))
	r.pos += n
	return v
}

func (r *bitReader) over() bool { return r.pos > r.end }

// The adaptive Golomb code of the residuals.
const (
	maxPrefix = 9 // as many ones say that the number follows as it is
	meanShift = 9 // of the fraction bits of the mean
	runBits   = 16
	maxMean   = 0xffff
)

// residuals reads the prediction errors of a channel: numbers in a Golomb
// code whose parameter follows the mean of the last ones, with run lengths
// for zeros. size is the bits of a sample, factor how fast the mean moves.
// It reports whether they are within the packet.
func (r *bitReader) residuals(out []int32, size int, factor uint32, c *config) bool {
	mean := c.mean
	limit := int(c.maxParam)
	zero := uint32(0) // 1 when the last number was not in a run, and cannot be 0
	b := r.b
	pos := r.pos
	for i := 0; i < len(out); {
		at := pos >> 3
		if at > len(b)-8 {
			return false
		}
		w := binary.BigEndian.Uint64(b[at:]) << (pos & 7)
		k := min(31-bits.LeadingZeros32(mean>>meanShift+3), limit)
		var n uint32
		if ones := bits.LeadingZeros64(^w); ones < maxPrefix {
			w <<= ones + 1
			v := uint32(w >> (64 - k))
			n = uint32(ones) * (1<<k - 1)
			pos += ones + k
			if v >= 2 {
				n += v - 1
				pos++ // 0 and 1 have a bit less
			}
		} else {
			n = uint32(w << maxPrefix >> (64 - size))
			pos += maxPrefix + size
		}
		v := n + zero
		out[i] = int32(v>>1) ^ -int32(v&1)
		i++
		mean += factor*v - uint32(uint64(factor)*uint64(mean)>>meanShift)
		if n > maxMean {
			mean = maxMean
		}
		zero = 0
		if mean >= 128 || i == len(out) {
			continue
		}
		// A run of zeros follows.
		zero = 1
		if at = pos >> 3; at > len(b)-8 {
			return false
		}
		w = binary.BigEndian.Uint64(b[at:]) << (pos & 7)
		k = bits.LeadingZeros32(mean) - 24 + int(mean+16)>>6
		m := uint32(1<<k-1) & (1<<limit - 1)
		if ones := bits.LeadingZeros64(^w); ones < maxPrefix {
			w <<= ones + 1
			v := uint32(w >> (64 - k))
			n = uint32(ones) * m
			pos += ones + k
			if v >= 2 {
				n += v - 1
				pos++
			}
		} else {
			n = uint32(w << maxPrefix >> (64 - runBits))
			pos += maxPrefix + runBits
		}
		if n > uint32(len(out)-i) {
			return false
		}
		clear(out[i : i+int(n)])
		i += int(n)
		if n >= maxMean {
			zero = 0
		}
		mean = 0
	}
	r.pos = pos
	return pos <= r.end
}
