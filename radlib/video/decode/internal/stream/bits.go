// Package stream reads as much of H.264, H.265, VP9 and AV1 as a system's
// decoder has to be told before it starts: the parameter sets, the size, the
// bits of a sample and how far frames are out of order. Every byte of it may
// be hostile.
package stream

import "errors"

// ErrBad is wrapped by the errors for data that is damaged.
var ErrBad = errors.New("stream: damaged data")

// Info says what kind of pictures a stream has. Zero values are unknown.
type Info struct {
	Width, Height int // after cropping
	BitDepth      int
	Chroma        int // 0 none, 1 4:2:0, 2 4:2:2, 3 4:4:4
	// Reorder bounds how many pictures come before one in the stream and
	// are shown after it (H.264 and H.265).
	Reorder   int
	FullRange bool // H.265 doesn't say here: ask the system
	// Primaries, Transfer and Matrix are H.273 code points (VP9, AV1).
	Primaries, Transfer, Matrix int
	ChromaSite                  int // 0 unknown, 1 left, 2 center, 3 top left
}

// maxSide is larger than any level of these codecs has.
const maxSide = 1 << 14

// bits reads bits, the highest of a byte first. After the end it gives zeros
// and bad is true.
type bits struct {
	b   []byte
	at  int // in bits
	bad bool
}

func (r *bits) bit() uint32 {
	if r.at >= 8*len(r.b) {
		r.bad = true
		return 0
	}
	v := r.b[r.at>>3] >> (7 - r.at&7) & 1
	r.at++
	return uint32(v)
}

// u reads n bits, at most 32.
func (r *bits) u(n int) uint32 {
	v := uint32(0)
	for range n {
		v = v<<1 | r.bit()
	}
	return v
}

func (r *bits) flag() bool { return r.bit() == 1 }

func (r *bits) skip(n int) {
	if n > 8*len(r.b)-r.at {
		r.at, r.bad = 8*len(r.b), true
		return
	}
	r.at += n
}

// ue reads an unsigned Exp-Golomb number.
func (r *bits) ue() uint32 {
	n := 0
	for r.bit() == 0 {
		if n++; n > 31 || r.bad {
			r.bad = true
			return 0
		}
	}
	return 1<<n - 1 + r.u(n)
}

// se reads a signed Exp-Golomb number.
func (r *bits) se() int32 {
	v := r.ue()
	if v&1 == 1 {
		return int32(v>>1) + 1
	}
	return -int32(v >> 1)
}

// unescape returns up to n bytes of a NAL unit's payload without the 3s that
// keep start codes out of it.
func unescape(b []byte, n int) []byte {
	out := make([]byte, 0, min(len(b), n))
	zeros := 0
	for _, c := range b {
		if len(out) >= n {
			break
		}
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		out = append(out, c)
	}
	return out
}
