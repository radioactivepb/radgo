package ac3

import "encoding/binary"

// padding is how many bytes behind a frame bitReader may load.
const padding = 8

// bitReader reads a frame, most significant bit first. The slice has padding
// bytes of zeros behind the frame. Reading goes on past the end, with zeros;
// over tells.
type bitReader struct {
	b   []byte
	pos int // in bits
	end int // of the frame, in bits
}

// word returns the next bits at the top of a word, at least 57 of them.
func (r *bitReader) word() uint64 {
	if i := r.pos >> 3; i <= len(r.b)-8 {
		return binary.BigEndian.Uint64(r.b[i:]) << (r.pos & 7)
	}
	return 0
}

// read returns the next n bits, 0 to 32.
func (r *bitReader) read(n int) int {
	v := int(r.word() >> 1 >> (63 - n))
	r.pos += n
	return v
}

// signed returns the next n bits, 1 to 32, as a two's complement number.
func (r *bitReader) signed(n int) int {
	v := int(int64(r.word()) >> (64 - n))
	r.pos += n
	return v
}

// bit returns the next bit.
func (r *bitReader) bit() bool { return r.read(1) != 0 }

// skipIf goes over n bits if the next one is set.
func (r *bitReader) skipIf(n int) {
	if r.bit() {
		r.pos += n
	}
}

func (r *bitReader) over() bool { return r.pos > r.end }

// checksum returns the CRC-16 of b with the polynomial x^16+x^15+x^2+1. That
// of a whole frame without its first two bytes is 0.
func checksum(b []byte) uint16 {
	crc := uint16(0)
	for _, v := range b {
		crc = crc<<8 ^ crcTable[byte(crc>>8)^v]
	}
	return crc
}

var crcTable = func() (t [256]uint16) {
	for i := range t {
		v := uint16(i) << 8
		for range 8 {
			v = v<<1 ^ v>>15*0x8005
		}
		t[i] = v
	}
	return
}()
