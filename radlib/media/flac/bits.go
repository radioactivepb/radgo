package flac

import (
	"encoding/binary"
	"fmt"
	"io"
	"math/bits"
)

// maxFrame is the most input one frame may take, in bytes: the largest
// frame size STREAMINFO can state. A frame that stores its samples
// uncompressed needs at most 2.2 MB.
const maxFrame = 1 << 24

// input is the buffered input with a bit reader on it. The bit reader
// never asks src for bytes it does not need, so a live stream is decoded
// without delay, and buf keeps a frame from its first byte until the
// frame is known to be good.
type input struct {
	src  io.Reader // nil when buf holds everything
	buf  []byte
	base int64 // offset of buf[0] in the source

	// The bit reader: the top n bits of cache come next, then buf[pos:].
	// Bits below them may be set; they are then the same bits that buf
	// gives.
	start int // where the frame begins
	pos   int
	cache uint64
	n     uint

	// bad is set when the frame cannot be decoded; reads then return 0.
	// The decoder checks it at the end of every loop that input controls.
	bad error
	err error // of src, io.EOF included
}

// reset drops everything and goes on reading src, which is at offset off.
func (in *input) reset(off int64) {
	*in = input{src: in.src, buf: in.buf[:0], base: off}
}

// drop forgets the bytes before buf[to]. Bytes are moved only when at
// least as many are dropped, so the cost is in proportion to the input.
// It returns the new index of buf[to]. The bit reader must be idle.
func (in *input) drop(to int) int {
	if to < len(in.buf)-to || to == 0 || in.src == nil {
		return to
	}
	in.base += int64(to)
	in.buf = in.buf[:copy(in.buf, in.buf[to:])]
	return 0
}

// fill appends at least one byte to buf, or returns false.
func (in *input) fill() bool {
	if in.err != nil || in.src == nil {
		return false
	}
	if len(in.buf) == cap(in.buf) {
		b := make([]byte, len(in.buf), max(2*cap(in.buf), 64<<10))
		copy(b, in.buf)
		in.buf = b
	}
	room := in.buf[len(in.buf):cap(in.buf)]
	room = room[:min(len(room), 64<<10)]
	for range 100 {
		n, err := in.src.Read(room)
		in.buf = in.buf[:len(in.buf)+n]
		if err != nil {
			if err != io.EOF {
				err = fmt.Errorf("flac: %w", err)
			}
			in.err = err
		}
		if n > 0 || err != nil {
			return n > 0
		}
	}
	in.err = fmt.Errorf("flac: %w", io.ErrNoProgress)
	return false
}

// begin puts the bit reader at buf[pos], in a frame that begins at
// buf[start].
func (in *input) begin(start, pos int) {
	in.start, in.pos, in.cache, in.n, in.bad = start, pos, 0, 0, nil
}

func (in *input) fail(why string) {
	if in.bad == nil {
		in.bad = fmt.Errorf("%w: %s", errDamaged, why)
	}
}

// load moves bytes from buf to the cache until it has 56 bits or more.
func (in *input) load() {
	if in.pos+8 <= len(in.buf) {
		in.cache |= binary.BigEndian.Uint64(in.buf[in.pos:]) >> (in.n & 63)
		in.pos += int((63 - in.n) >> 3)
		in.n |= 56
		return
	}
	for in.n < 56 && in.pos < len(in.buf) {
		in.cache |= uint64(in.buf[in.pos]) << (56 - in.n)
		in.pos++
		in.n += 8
	}
}

// need makes the cache hold k bits, at most 56.
func (in *input) need(k uint) bool {
	for in.n < k {
		if in.load(); in.n >= k {
			break
		}
		if in.bad != nil {
			return false
		}
		if in.pos-in.start > maxFrame {
			in.fail("a frame over 16 MiB")
			return false
		}
		if !in.fill() {
			in.fail("a frame is cut off")
			return false
		}
	}
	return true
}

// uint reads k bits, 0 to 56.
func (in *input) uint(k uint) uint64 {
	if in.n < k && !in.need(k) {
		return 0
	}
	v := in.cache >> (64 - k) // 0 for k == 0
	in.cache <<= k
	in.n -= k
	return v
}

// int reads a two's complement number of k bits, 0 to 56.
func (in *input) int(k uint) int64 {
	return int64(in.uint(k)<<(64-k)) >> (64 - k)
}

// unary reads 0 bits up to the next 1 bit and returns their number.
func (in *input) unary() uint64 {
	q := uint64(0)
	for {
		if in.n == 0 && !in.need(1) {
			return 0
		}
		if z := uint(bits.LeadingZeros64(in.cache)); z < in.n {
			in.cache <<= z + 1
			in.n -= z + 1
			return q + uint64(z)
		}
		q += uint64(in.n)
		in.cache, in.n = 0, 0
	}
}

// align skips to the next byte and returns its index in buf.
func (in *input) align() int {
	in.cache <<= in.n & 7
	in.n &^= 7
	return in.pos - int(in.n/8)
}

// rice decodes Rice-coded residuals with parameter k, at most 30.
func (in *input) rice(dst []int32, k uint) {
	k &= 31
	most := uint(uint32(1<<32-1) >> k) // largest quotient that fits 32 bits
	for i := 0; i < len(dst); i++ {
		if in.pos+8 <= len(in.buf) {
			var done int
			done, in.pos, in.cache, in.n = riceRun(dst[i:], in.buf, in.pos, in.cache, in.n, k, most)
			if i += done; i == len(dst) {
				return
			}
		}
		// Near the end of buf, or a long code.
		q := in.unary()
		if q > uint64(most) {
			in.fail("a residual over 32 bits")
		}
		v := uint32(q)<<k | uint32(in.uint(k))
		if in.bad != nil {
			return
		}
		dst[i] = int32(v>>1) ^ -int32(v&1)
	}
}

// lowBit is 1 on 64-bit machines. Set in the cache before its zeros are
// counted, it spares the test for a cache of zeros, which then counts 63
// and not 64: more than the cache holds either way. 32-bit machines count
// in two halves and are faster without it.
const lowBit = bits.UintSize / 64

// riceRun is the fast loop of rice: it decodes the codes that fit into
// the cache, filling it from buf. It returns how many it decoded and the
// new state of the bit reader, and stops before a code that is too long
// for the cache or too large, and near the end of buf. It is a function
// of its own, without calls, so that its variables stay in registers.
func riceRun(dst []int32, buf []byte, pos int, cache uint64, n, k, most uint) (int, int, uint64, uint) {
	k &= 31 // as rice says; here it saves a test at every shift
	i := 0
	for i < len(dst) && pos+8 <= len(buf) {
		cache |= binary.BigEndian.Uint64(buf[pos:]) >> (n & 63)
		pos += int((63 - n) >> 3)
		n |= 56
		for i < len(dst) {
			z := uint(bits.LeadingZeros64(cache | lowBit))
			used := z + 1 + k
			if used > n || z > most {
				break
			}
			// The 1 that ends the quotient and the k bits behind it,
			// read at once: the 1 stands at 1<<k, which the -1 takes off
			// again. used is at most n, so below 64. The next code
			// begins used bits on, which does not wait for v.
			v := uint32(z-1)<<k + uint32(cache<<(z&63)>>((63-k)&63))
			cache <<= used & 63
			n -= used
			dst[i] = int32(v>>1) ^ -int32(v&1)
			i++
		}
		if n >= 48 {
			break // not for lack of bits: a long code, or all done
		}
	}
	return i, pos, cache, n
}

// crc8Table and crc16Table are the CRCs of RFC 9639: polynomials 0x07 and
// 0x8005, high bit first, starting from 0. crc16Table[k][b] is byte b
// followed by k zero bytes, so that crc16 can take 16 bytes a step.
var crc8Table, crc16Table = func() (t8 [256]uint8, t16 [16][256]uint16) {
	for i := range 256 {
		a, b := uint8(i), uint16(i)<<8
		for range 8 {
			a = a<<1 ^ a>>7*0x07
			b = b<<1 ^ b>>15*0x8005
		}
		t8[i], t16[0][i] = a, b
	}
	for k := 1; k < 16; k++ {
		for i, v := range t16[k-1] {
			t16[k][i] = v<<8 ^ t16[0][v>>8]
		}
	}
	return t8, t16
}()

func crc8(b []byte) uint8 {
	c := uint8(0)
	for _, x := range b {
		c = crc8Table[c^x]
	}
	return c
}

func crc16(b []byte) uint16 {
	c := uint16(0)
	t := &crc16Table
	for len(b) >= 16 {
		x := binary.BigEndian.Uint64(b) ^ uint64(c)<<48
		y := binary.BigEndian.Uint64(b[8:])
		c = t[15][x>>56] ^ t[14][x>>48&255] ^ t[13][x>>40&255] ^ t[12][x>>32&255] ^
			t[11][x>>24&255] ^ t[10][x>>16&255] ^ t[9][x>>8&255] ^ t[8][x&255] ^
			t[7][y>>56] ^ t[6][y>>48&255] ^ t[5][y>>40&255] ^ t[4][y>>32&255] ^
			t[3][y>>24&255] ^ t[2][y>>16&255] ^ t[1][y>>8&255] ^ t[0][y&255]
		b = b[16:]
	}
	for _, x := range b {
		c = c<<8 ^ t[0][uint8(c>>8)^x]
	}
	return c
}
