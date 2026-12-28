package h265

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// NALType is nal_unit_type (table 7-1).
type NALType uint8

// The NAL unit types that the package reads.
const (
	TrailN    NALType = 0
	TrailR    NALType = 1
	TSAN      NALType = 2
	TSAR      NALType = 3
	STSAN     NALType = 4
	STSAR     NALType = 5
	RADLN     NALType = 6
	RADLR     NALType = 7
	RASLN     NALType = 8
	RASLR     NALType = 9
	BLAWLP    NALType = 16
	BLAWRADL  NALType = 17
	BLANLP    NALType = 18
	IDRWRADL  NALType = 19
	IDRNLP    NALType = 20
	CRA       NALType = 21
	VPSNUT    NALType = 32
	SPSNUT    NALType = 33
	PPSNUT    NALType = 34
	AUD       NALType = 35
	EOS       NALType = 36
	EOB       NALType = 37
	FD        NALType = 38
	PrefixSEI NALType = 39
	SuffixSEI NALType = 40
)

// IRAP reports whether a picture of the type is an intra random access point,
// where decoding can begin.
func (t NALType) IRAP() bool { return t >= BLAWLP && t <= 23 }

// IDR reports an instantaneous decoding refresh picture.
func (t NALType) IDR() bool { return t == IDRWRADL || t == IDRNLP }

// BLA reports a broken link access picture.
func (t NALType) BLA() bool { return t >= BLAWLP && t <= BLANLP }

// RASL reports a random access skipped leading picture.
func (t NALType) RASL() bool { return t == RASLN || t == RASLR }

// RADL reports a random access decodable leading picture.
func (t NALType) RADL() bool { return t == RADLN || t == RADLR }

// SubLayerNonRef reports a picture that no other picture of its temporal
// sub-layer refers to.
func (t NALType) SubLayerNonRef() bool { return t <= 14 && t&1 == 0 }

// slice reports the types with a slice segment that a decoder reads; the other
// VCL types are reserved and are to be discarded (7.4.2.2).
func (t NALType) slice() bool { return t <= RASLR || t >= BLAWLP && t <= CRA }

// NAL is where a NAL unit is in a packet, without its length or start code.
type NAL struct {
	Offset, Size int
}

// nalHeader reads nal_unit_header(). ok is false for a unit too short or with
// forbidden_zero_bit set.
func nalHeader(n []byte) (t NALType, layer, tid int, ok bool) {
	if len(n) < 2 || n[0]&0x80 != 0 || n[1]&7 == 0 {
		return 0, 0, 0, false
	}
	return NALType(n[0] >> 1 & 63), int(n[0]&1)<<5 | int(n[1]>>3), int(n[1]&7) - 1, true
}

// splitLength splits a sample whose NAL units have their length before them in
// size bytes (ISO 14496-15). It appends to out.
func splitLength(out []NAL, data []byte, size int) ([]NAL, error) {
	for pos := 0; pos < len(data); {
		if len(data)-pos < size {
			return out, fmt.Errorf("%w: a sample ends inside a length", ErrData)
		}
		var b [4]byte
		copy(b[4-size:], data[pos:pos+size])
		n := binary.BigEndian.Uint32(b[:])
		pos += size
		if uint64(n) > uint64(len(data)-pos) {
			return out, fmt.Errorf("%w: a NAL unit of %d bytes in %d", ErrData, n, len(data)-pos)
		}
		if n > 0 {
			out = append(out, NAL{pos, int(n)})
		}
		pos += int(n)
	}
	return out, nil
}

var startCode = []byte{0, 0, 1}

// splitAnnexB splits a byte stream with start codes (annex B). It appends to
// out.
func splitAnnexB(out []NAL, data []byte) []NAL {
	i := bytes.Index(data, startCode)
	for i >= 0 {
		start := i + 3
		n := bytes.Index(data[start:], startCode)
		end := len(data)
		if n >= 0 {
			end = start + n
			i = end
		} else {
			i = -1
		}
		// trailing_zero_8bits and the zero_byte of a four byte start code.
		for end > start && data[end-1] == 0 {
			end--
		}
		if end > start {
			out = append(out, NAL{start, end - start})
		}
	}
	return out
}

// unescape appends n to dst without its emulation prevention bytes (7.3.1.1).
func unescape(dst, n []byte) []byte {
	for {
		i := bytes.Index(n, []byte{0, 0, 3})
		if i < 0 {
			return append(dst, n...)
		}
		dst = append(dst, n[:i+2]...)
		n = n[i+3:]
	}
}

// rbsp returns the payload of a NAL unit, after its two byte header.
func rbsp(n []byte) []byte {
	return unescape(make([]byte, 0, len(n)), n[2:])
}

// annexB reports whether b begins with a start code.
func annexB(b []byte) bool {
	return len(b) >= 4 && b[0] == 0 && b[1] == 0 && (b[2] == 1 || b[2] == 0 && b[3] == 1)
}
