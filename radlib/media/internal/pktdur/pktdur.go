// Package pktdur computes the duration of compressed audio packets from
// their own headers, for containers that do not store it.
package pktdur

import "encoding/binary"

// Opus returns the number of 48 kHz samples in an Opus packet
// (RFC 6716 section 3.1), or -1 if the packet is malformed.
func Opus(p []byte) int64 {
	if len(p) == 0 {
		return -1
	}
	toc := p[0]
	var fs int64
	cfg := toc >> 3
	switch {
	case cfg < 12: // SILK: 10, 20, 40, 60 ms
		fs = []int64{480, 960, 1920, 2880}[cfg&3]
	case cfg < 16: // hybrid: 10, 20 ms
		fs = []int64{480, 960}[cfg&1]
	default: // CELT: 2.5, 5, 10, 20 ms
		fs = []int64{120, 240, 480, 960}[cfg&3]
	}
	var n int64
	switch toc & 3 {
	case 0:
		n = 1
	case 1, 2:
		n = 2
	case 3:
		if len(p) < 2 {
			return -1
		}
		n = int64(p[1] & 63)
		if n == 0 {
			return -1
		}
	}
	if n*fs > 5760 {
		return -1
	}
	return n * fs
}

// ALAC returns the number of frames in a packet of Apple Lossless. size is
// that of a full one, which a packet does not repeat.
func ALAC(p []byte, size int64) int64 {
	// A 3-bit tag and 4 bits of number, 12 unused, then a flag that says
	// that a count of 32 bits follows the 3 bits behind it.
	if len(p) >= 7 && p[0]>>5 <= 3 && p[0]>>5 != 2 && p[2]&0x10 != 0 {
		n := binary.BigEndian.Uint64(append(p[2:7:7], 0, 0, 0)) << 7 >> 32
		if int64(n) <= size {
			return int64(n)
		}
	}
	return size
}

// FLAC returns the block size of a FLAC frame, or -1. fixed is the
// stream's block size when STREAMINFO says it is constant (0 if not).
func FLAC(p []byte, fixed int64) int64 {
	if len(p) < 5 || p[0] != 0xff || p[1]&0xfe != 0xf8 {
		return -1
	}
	bs := p[2] >> 4
	// Skip the UTF-8-style coded frame or sample number.
	i := 4
	if c := p[4]; c&0x80 != 0 {
		n := 0
		for c&0x80 != 0 && n < 7 {
			c <<= 1
			n++
		}
		i += n - 1
	}
	i++
	switch {
	case bs == 1:
		return 192
	case bs >= 2 && bs <= 5:
		return 576 << (bs - 2)
	case bs == 6:
		if i < len(p) {
			return int64(p[i]) + 1
		}
	case bs == 7:
		if i+1 < len(p) {
			return int64(binary.BigEndian.Uint16(p[i:])) + 1
		}
	case bs >= 8:
		return 256 << (bs - 8)
	}
	if fixed > 0 {
		return fixed
	}
	return -1
}

// Vorbis tracks block sizes across the packets of a Vorbis stream.
type Vorbis struct {
	blocks [2]int64
	modes  []bool
	prev   int64
	inside bool // the stream does not begin here
}

// NewVorbis reads the identification and setup headers. It returns nil
// if they cannot be parsed.
func NewVorbis(ident, setup []byte) *Vorbis {
	if len(ident) < 30 || ident[0] != 1 || string(ident[1:7]) != "vorbis" {
		return nil
	}
	bs := ident[28]
	v := &Vorbis{blocks: [2]int64{1 << (bs & 15), 1 << (bs >> 4)}, modes: vorbisModes(setup)}
	if v.modes == nil {
		return nil
	}
	return v
}

// Reset forgets the previous block, as after a seek.
func (v *Vorbis) Reset() { v.prev, v.inside = 0, false }

// Resume is Reset for a place inside the stream: the first packet counts as
// well. A long block says how large the one before it was. A short one does
// not and is taken to follow a short one, which is wrong at a change.
func (v *Vorbis) Resume() { v.prev, v.inside = 0, true }

// Next returns the number of samples the packet completes: 0 for the
// first packet after a Reset, else (previous + current block size) / 4.
// It returns -1 for packets that are not audio.
func (v *Vorbis) Next(p []byte) int64 {
	if len(p) == 0 || p[0]&1 != 0 {
		return -1
	}
	nm := len(v.modes)
	bits := 0
	for (1 << bits) < nm {
		bits++
	}
	mode := int(p[0]>>1) & (1<<bits - 1)
	if mode >= nm {
		return -1
	}
	cur := v.blocks[0]
	if v.modes[mode] {
		cur = v.blocks[1]
	}
	prev := v.prev
	if prev == 0 && v.inside {
		prev = v.blocks[0]
		if v.modes[mode] && p[0]>>(1+bits)&1 != 0 { // the previous window flag
			prev = v.blocks[1]
		}
	}
	v.prev = cur
	if prev == 0 {
		return 0
	}
	return prev/4 + cur/4
}

// vorbisModes returns the block flag of each mode in a Vorbis setup
// header. Like most demuxers it reads the mode table backwards from the
// framing bit instead of parsing the codebooks.
func vorbisModes(setup []byte) []bool {
	n := len(setup)
	if n < 8 || setup[0] != 5 {
		return nil
	}
	pos, total := 0, n*8
	get := func(k int) int {
		v := 0
		for i := 0; i < k; i++ {
			if pos >= total {
				return v << (k - i)
			}
			v = v<<1 | int(setup[n-1-pos>>3]>>(7-pos&7))&1
			pos++
		}
		return v
	}
	framing := -1
	for total-pos > 97+8 && setup[n-1-pos>>3] == 0 {
		pos += 8 // padding, which can be long
	}
	for total-pos > 97 {
		if get(1) == 1 {
			framing = pos
			break
		}
	}
	if framing < 0 {
		return nil
	}
	count, gotHeader := 0, false
	for total-pos >= 97 {
		if get(8) > 63 || get(16) != 0 || get(16) != 0 {
			break
		}
		get(1)
		count++
		if count > 64 {
			break
		}
		save := pos
		if get(6)+1 == count {
			gotHeader = true
		}
		pos = save
	}
	if !gotHeader || count > 64 {
		return nil
	}
	modes := make([]bool, count)
	pos = framing
	for i := count - 1; i >= 0; i-- {
		pos += 40
		modes[i] = get(1) == 1
	}
	return modes
}
