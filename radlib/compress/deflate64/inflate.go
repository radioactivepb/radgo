// Package deflate64 decodes Deflate64, PKWARE's "enhanced deflate"
// (ZIP compression method 9), which 7-Zip and Windows Explorer write for
// large ZIP files. The standard library's compress/flate does not read it.
//
// Deflate64 is DEFLATE (RFC 1951) with a 64 KiB window, length code 285
// carrying 16 extra bits (lengths 3 to 65,538), and distance codes 30 and 31.
//
// The decoder never reads past the end of a stream when its input is a
// *bufio.Reader, and it reads only as far as it must to produce output.
//
// # Quick start
//
//	r := deflate64.NewReader(entry)
//	defer r.Close()
//	io.Copy(dst, r)
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package deflate64

import (
	"bufio"
	"errors"
	"fmt"
	"io"
)

// Errors returned by the decoder. Every corrupt-stream error wraps
// ErrCorrupt, so errors.Is(err, ErrCorrupt) is true for all of them, and
// ErrUnexpectedEOF also matches io.ErrUnexpectedEOF, as the errors of
// compress/flate and radlib's other decoders do.
var (
	ErrCorrupt                 = errors.New("deflate64: corrupt stream")
	ErrUnexpectedEOF     error = unexpectedEOF{}
	errDistanceTooFar          = corrupt("distance too far back")
	errBadStoredLength         = corrupt("stored block length mismatch")
	errBadBlockType            = corrupt("reserved block type")
	errBadHuffmanCodes         = corrupt("invalid Huffman code lengths")
	errInvalidSymbol           = corrupt("invalid symbol")
	errMissingEndOfBlock       = corrupt("code has no end-of-block symbol")
)

// corrupt returns an error wrapping ErrCorrupt, reading
// "deflate64: corrupt stream: msg".
func corrupt(msg string) error { return fmt.Errorf("%w: %s", ErrCorrupt, msg) }

// unexpectedEOF is ErrUnexpectedEOF's type: it matches io.ErrUnexpectedEOF.
type unexpectedEOF struct{}

func (unexpectedEOF) Error() string        { return "deflate64: unexpected end of stream" }
func (unexpectedEOF) Is(target error) bool { return target == io.ErrUnexpectedEOF }

const (
	maxMatch      = 258
	windowSize    = 1 << 15
	window64Size  = 1 << 16
	litlenRoot    = 10
	distRoot      = 8
	maxCodeLength = 15
)

// Table entry layout (uint32):
//
//	bits 0-7   bits to consume for this table level
//	bits 8-15  op: opLiteral, opEOB, opInvalid, opBase|extra, opSub|subbits
//	bits 16-31 literal byte, length/distance base, or subtable offset
const (
	opLiteral = 0x00
	opEOB     = 0x20
	opInvalid = 0x01
	opBase    = 0x40 // low 5 bits: extra bit count
	opSub     = 0x80 // low 5 bits: subtable index bits
)

var lengthBase = [29]uint16{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31,
	35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
var lengthExtra = [29]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2,
	3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
var distBase = [32]uint16{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193,
	257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577,
	32769, 49153}
var distExtra = [32]uint8{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6,
	7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13, 14, 14}

// Order in which code length code lengths are stored.
var clOrder = [19]uint8{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}

func litlenSym(sym int, d64 bool) uint32 {
	switch {
	case sym < 256:
		return uint32(sym)<<16 | opLiteral<<8
	case sym == 256:
		return opEOB << 8
	case sym < 286:
		i := sym - 257
		base, extra := uint32(lengthBase[i]), uint32(lengthExtra[i])
		if d64 && sym == 285 {
			base, extra = 3, 16
		}
		return base<<16 | (opBase|extra)<<8
	}
	return opInvalid << 8
}

func distSym(sym int, d64 bool) uint32 {
	if sym < 30 || (d64 && sym < 32) {
		return uint32(distBase[sym])<<16 | (opBase|uint32(distExtra[sym]))<<8
	}
	return opInvalid << 8
}

// buildTable builds a two-level decoding table for canonical Huffman code
// lengths. It rejects over-subscribed codes and incomplete ones, except a
// code made of a single length-1 symbol (modes tabLitlen and tabDist) or no
// symbols at all (tabDist), which RFC 1951 permits and zlib accepts.
func buildTable(dst []uint32, lengths []uint8, root uint, sym func(int) uint32, mode int) ([]uint32, error) {
	var count [maxCodeLength + 1]int
	for _, l := range lengths {
		count[l]++
	}
	count[0] = 0
	maxLen := 0
	for l := maxCodeLength; l > 0; l-- {
		if count[l] != 0 {
			maxLen = l
			break
		}
	}
	size := 1 << root
	dst = dst[:0]
	if cap(dst) < size {
		dst = make([]uint32, size, size*2)
	} else {
		dst = dst[:size]
	}
	inv := uint32(opInvalid<<8) | uint32(root)
	if maxLen == 0 {
		if mode != tabDist {
			return nil, errBadHuffmanCodes
		}
		for i := range dst {
			dst[i] = inv
		}
		return dst, nil
	}
	left := 1
	for l := 1; l <= maxCodeLength; l++ {
		left <<= 1
		left -= count[l]
		if left < 0 {
			return nil, errBadHuffmanCodes
		}
	}
	if left > 0 && (mode == tabStrict || !(maxLen == 1 && count[1] == 1)) {
		return nil, errBadHuffmanCodes
	}
	// First canonical code of each length.
	var next [maxCodeLength + 2]uint32
	code := uint32(0)
	for l := 1; l <= maxCodeLength; l++ {
		code = (code + uint32(count[l-1])) << 1
		next[l] = code
	}
	if left > 0 {
		for i := range dst {
			dst[i] = inv
		}
	}
	// Pass 1: subtable sizes for long codes.
	var subBits [1 << 11]uint8 // root <= 11
	if maxLen > int(root) {
		nc := next
		for s, l := range lengths {
			if int(l) <= int(root) {
				if l != 0 {
					nc[l]++
				}
				continue
			}
			c := nc[l]
			nc[l]++
			r := reverse(c, uint(l))
			p := r & (1<<root - 1)
			if b := l - uint8(root); b > subBits[p] {
				subBits[p] = b
			}
			_ = s
		}
		for p := 0; p < size; p++ {
			if b := subBits[p]; b != 0 {
				off := len(dst)
				n := 1 << b
				for i := 0; i < n; i++ {
					dst = append(dst, uint32(opInvalid<<8)|uint32(b))
				}
				dst[p] = uint32(off)<<16 | uint32(opSub|b)<<8 | uint32(root)
			}
		}
	}
	for s, l := range lengths {
		if l == 0 {
			continue
		}
		c := next[l]
		next[l]++
		r := reverse(c, uint(l))
		v := sym(s)
		if int(l) <= int(root) {
			e := v | uint32(l)
			for i := int(r); i < size; i += 1 << l {
				dst[i] = e
			}
			continue
		}
		p := r & (1<<root - 1)
		pe := dst[p]
		off := int(pe >> 16)
		b := uint(pe>>8) & 31
		sl := uint(l) - root
		e := v | uint32(sl)
		for i := int(r >> root); i < 1<<b; i += 1 << sl {
			dst[off+i] = e
		}
	}
	return dst, nil
}

const (
	tabStrict = iota
	tabLitlen
	tabDist
)

func reverse(c uint32, n uint) uint32 {
	var r uint32
	for i := uint(0); i < n; i++ {
		r = r<<1 | c&1
		c >>= 1
	}
	return r
}

var fixedLitlen, fixedDist, fixedLitlen64, fixedDist64 []uint32

func init() {
	var l [288]uint8
	for i := range l {
		switch {
		case i < 144:
			l[i] = 8
		case i < 256:
			l[i] = 9
		case i < 280:
			l[i] = 7
		default:
			l[i] = 8
		}
	}
	var d [32]uint8
	for i := range d {
		d[i] = 5
	}
	fixedLitlen, _ = buildTable(nil, l[:], litlenRoot, func(s int) uint32 { return litlenSym(s, false) }, tabLitlen)
	fixedDist, _ = buildTable(nil, d[:], distRoot, func(s int) uint32 { return distSym(s, false) }, tabDist)
	fixedLitlen64, _ = buildTable(nil, l[:], litlenRoot, func(s int) uint32 { return litlenSym(s, true) }, tabLitlen)
	fixedDist64, _ = buildTable(nil, d[:], distRoot, func(s int) uint32 { return distSym(s, true) }, tabDist)
}

// Decoder states between calls.
const (
	stHeader = iota
	stStored
	stHuffman
	stDone
)

// inflater is the decoding engine shared by Reader and DecodeAppend.
type inflater struct {
	in       []byte
	pos      int
	eof      bool // no more input after in
	bits     uint64
	nbits    uint
	overread uint // virtual zero bytes fed past the end of input

	out    []byte // output buffer; history lives before outPos
	outPos int
	grow   bool // DecodeAppend mode: grow out instead of stopping

	state     int
	final     bool
	stored    int // bytes left in a stored block
	pendLen   int // Deflate64 match that did not fit in the output buffer
	pendDist  int
	d64       bool
	litlen    []uint32
	dist      []uint32
	dynLitlen []uint32
	dynDist   []uint32
	lens      [320]uint8
}

var errNeedInput = errors.New("deflate64: need input")

func (f *inflater) refill() {
	if f.pos+8 <= len(f.in) {
		v := uint64(f.in[f.pos]) | uint64(f.in[f.pos+1])<<8 | uint64(f.in[f.pos+2])<<16 |
			uint64(f.in[f.pos+3])<<24 | uint64(f.in[f.pos+4])<<32 | uint64(f.in[f.pos+5])<<40 |
			uint64(f.in[f.pos+6])<<48 | uint64(f.in[f.pos+7])<<56
		f.bits |= v << f.nbits
		f.pos += int(63-f.nbits) >> 3
		f.nbits |= 56
		return
	}
	for f.nbits <= 56 {
		if f.pos < len(f.in) {
			f.bits |= uint64(f.in[f.pos]) << f.nbits
			f.pos++
		} else {
			f.overread++
		}
		f.nbits += 8
	}
}

// truncated reports whether bits past the real end of input were consumed.
func (f *inflater) truncated() bool {
	return f.overread != 0 && f.nbits < f.overread*8
}

func (f *inflater) need(n uint) uint64 {
	if f.nbits < n {
		f.refill()
	}
	v := f.bits & (1<<n - 1)
	f.bits >>= n
	f.nbits -= n
	return v
}

// alignInput drops the partial byte in the bit buffer and returns whole
// buffered bytes to the input. It fails if virtual bytes were consumed.
func (f *inflater) alignInput() error {
	f.bits >>= f.nbits & 7
	f.nbits &^= 7
	whole := f.nbits >> 3
	if whole < f.overread {
		return ErrUnexpectedEOF
	}
	f.pos -= int(whole - f.overread)
	f.overread = 0
	f.bits, f.nbits = 0, 0
	return nil
}

// enough reports whether a header or symbol can be decoded without
// running out of buffered input in streaming mode.
func (f *inflater) enough(n int) bool {
	return f.eof || len(f.in)-f.pos >= n
}

func (f *inflater) header() error {
	if f.final {
		f.state = stDone
		return nil
	}
	sbits, snbits, spos, sover := f.bits, f.nbits, f.pos, f.overread
	err := f.header1()
	if f.truncated() || err == errNeedInput {
		if f.eof {
			return ErrUnexpectedEOF
		}
		f.bits, f.nbits, f.pos, f.overread = sbits, snbits, spos, sover
		f.final = false
		f.state = stHeader
		return errNeedInput
	}
	return err
}

func (f *inflater) header1() error {
	h := f.need(3)
	f.final = h&1 != 0
	switch h >> 1 {
	case 0:
		if err := f.alignInput(); err != nil {
			return errNeedInput
		}
		if len(f.in)-f.pos < 4 {
			return errNeedInput
		}
		n := int(f.in[f.pos]) | int(f.in[f.pos+1])<<8
		nn := int(f.in[f.pos+2]) | int(f.in[f.pos+3])<<8
		f.pos += 4
		if n != ^nn&0xffff {
			return errBadStoredLength
		}
		f.stored = n
		f.state = stStored
	case 1:
		if f.d64 {
			f.litlen, f.dist = fixedLitlen64, fixedDist64
		} else {
			f.litlen, f.dist = fixedLitlen, fixedDist
		}
		f.state = stHuffman
	case 2:
		if err := f.dynamicHeader(); err != nil {
			return err
		}
		f.state = stHuffman
	default:
		return errBadBlockType
	}
	return nil
}

func (f *inflater) dynamicHeader() error {
	f.refill()
	nlit := int(f.need(5)) + 257
	ndist := int(f.need(5)) + 1
	nclen := int(f.need(4)) + 4
	if nlit > 286 || ndist > 30 && !f.d64 {
		return errBadHuffmanCodes
	}
	var cl [19]uint8
	for i := 0; i < nclen; i++ {
		cl[clOrder[i]] = uint8(f.need(3))
	}
	var clTable [128]uint32
	ct, err := buildTable(clTable[:0], cl[:], 7, func(s int) uint32 { return uint32(s) << 16 }, tabStrict)
	if err != nil {
		return err
	}
	lens := f.lens[:nlit+ndist]
	for i := 0; i < len(lens); {
		if f.nbits < 16 {
			f.refill()
		}
		e := ct[f.bits&127]
		if e>>8&0xff == opInvalid {
			return errBadHuffmanCodes
		}
		n := uint(e & 0xff)
		f.bits >>= n
		f.nbits -= n
		s := e >> 16
		var rep int
		var val uint8
		switch {
		case s < 16:
			lens[i] = uint8(s)
			i++
			continue
		case s == 16:
			if i == 0 {
				return errBadHuffmanCodes
			}
			val = lens[i-1]
			rep = 3 + int(f.need(2))
		case s == 17:
			rep = 3 + int(f.need(3))
		default:
			rep = 11 + int(f.need(7))
		}
		if i+rep > len(lens) {
			return errBadHuffmanCodes
		}
		for ; rep > 0; rep-- {
			lens[i] = val
			i++
		}
	}
	if f.truncated() {
		return errNeedInput
	}
	if lens[256] == 0 {
		return errMissingEndOfBlock
	}
	d64 := f.d64
	f.dynLitlen, err = buildTable(f.dynLitlen, lens[:nlit], litlenRoot, func(s int) uint32 { return litlenSym(s, d64) }, tabLitlen)
	if err != nil {
		return err
	}
	f.dynDist, err = buildTable(f.dynDist, lens[nlit:], distRoot, func(s int) uint32 { return distSym(s, d64) }, tabDist)
	if err != nil {
		return err
	}
	f.litlen, f.dist = f.dynLitlen, f.dynDist
	return nil
}

// step decodes until the block ends, output space runs low, or (streaming)
// input runs low.
func (f *inflater) step() error {
	for {
		switch f.state {
		case stHeader:
			if err := f.header(); err != nil {
				return err
			}
		case stStored:
			if f.stored == 0 {
				f.state = stHeader
				continue
			}
			if f.pos == len(f.in) {
				if f.eof {
					return ErrUnexpectedEOF
				}
				return errNeedInput
			}
			n := f.stored
			if avail := len(f.in) - f.pos; n > avail {
				n = avail
			}
			if space := len(f.out) - f.outPos; n > space {
				if f.grow {
					f.ensure(n)
				} else if space == 0 {
					return nil
				} else {
					n = space
				}
			}
			copy(f.out[f.outPos:], f.in[f.pos:f.pos+n])
			f.outPos += n
			f.pos += n
			f.stored -= n
			if !f.grow && f.outPos == len(f.out) {
				return nil
			}
		case stHuffman:
			done, err := f.huffman()
			if err != nil || !done {
				return err
			}
			f.state = stHeader
		case stDone:
			return io.EOF
		}
	}
}

func (f *inflater) ensure(n int) {
	if len(f.out)-f.outPos >= n {
		return
	}
	need := f.outPos + n
	c := 2 * cap(f.out)
	if c < need {
		c = need
	}
	if c < 4096 {
		c = 4096
	}
	nb := make([]byte, c)
	copy(nb, f.out[:f.outPos])
	f.out = nb
}

// huffman decodes symbols of a Huffman block. It returns done at end of block.
func (f *inflater) huffman() (bool, error) {
	litlen, dist := f.litlen, f.dist
	out := f.out
	op := f.outPos
	bits, nbits := f.bits, f.nbits
	in, pos := f.in, f.pos
	for {
		if len(out)-op < maxMatch {
			if !f.grow {
				break
			}
			f.outPos = op
			f.ensure(maxMatch * 64)
			out = f.out
		}
		sbits, snbits, spos, sop, sover := bits, nbits, pos, op, f.overread
		if nbits < 32 {
			if pos+8 <= len(in) {
				v := uint64(in[pos]) | uint64(in[pos+1])<<8 | uint64(in[pos+2])<<16 |
					uint64(in[pos+3])<<24 | uint64(in[pos+4])<<32 | uint64(in[pos+5])<<40 |
					uint64(in[pos+6])<<48 | uint64(in[pos+7])<<56
				bits |= v << nbits
				pos += int(63-nbits) >> 3
				nbits |= 56
			} else {
				f.bits, f.nbits, f.pos = bits, nbits, pos
				f.refill()
				bits, nbits, pos = f.bits, f.nbits, f.pos
			}
		}
		e := litlen[bits&(1<<litlenRoot-1)]
		if e&(opSub<<8) != 0 {
			bits >>= litlenRoot
			nbits -= litlenRoot
			e = litlen[uint(e>>16)+uint(bits&(1<<(e>>8&31)-1))]
		}
		n := uint(e & 0xff)
		bits >>= n
		nbits -= n
		kind := e >> 8 & 0xff
		if kind == opLiteral {
			out[op] = byte(e >> 16)
			op++
			if f.overread != 0 && nbits < f.overread*8 {
				return f.starve(sbits, snbits, spos, sop, sover)
			}
			continue
		}
		if kind&opBase == 0 {
			if f.overread != 0 && nbits < f.overread*8 {
				return f.starve(sbits, snbits, spos, sop, sover)
			}
			f.bits, f.nbits, f.pos, f.outPos = bits, nbits, pos, op
			if kind == opEOB {
				return true, nil
			}
			return false, errInvalidSymbol
		}
		x := uint(kind & 31)
		length := int(e>>16) + int(bits&(1<<x-1))
		bits >>= x
		nbits -= x
		if nbits < 32 {
			f.bits, f.nbits, f.pos = bits, nbits, pos
			f.refill()
			bits, nbits, pos = f.bits, f.nbits, f.pos
		}
		e = dist[bits&(1<<distRoot-1)]
		if e&(opSub<<8) != 0 {
			bits >>= distRoot
			nbits -= distRoot
			e = dist[uint(e>>16)+uint(bits&(1<<(e>>8&31)-1))]
		}
		n = uint(e & 0xff)
		bits >>= n
		nbits -= n
		kind = e >> 8 & 0xff
		x = uint(kind & 31)
		d := int(e>>16) + int(bits&(1<<x-1))
		bits >>= x
		nbits -= x
		if f.overread != 0 && nbits < f.overread*8 {
			return f.starve(sbits, snbits, spos, sop, sover)
		}
		if kind&opBase == 0 {
			f.bits, f.nbits, f.pos, f.outPos = bits, nbits, pos, op
			return false, errInvalidSymbol
		}
		if d > op {
			f.bits, f.nbits, f.pos, f.outPos = bits, nbits, pos, op
			return false, errDistanceTooFar
		}
		if length > len(out)-op {
			// Only Deflate64 lengths exceed maxMatch.
			if f.grow {
				f.outPos = op
				f.ensure(length)
				out = f.out
			} else {
				f.bits, f.nbits, f.pos, f.outPos = bits, nbits, pos, op
				f.pendLen, f.pendDist = length, d
				return false, nil
			}
		}
		src := op - d
		if d >= length {
			copy(out[op:op+length], out[src:src+length])
			op += length
		} else if d == 1 {
			b := out[src]
			s := out[op : op+length]
			for i := range s {
				s[i] = b
			}
			op += length
		} else {
			end := op + length
			for op < end {
				op += copy(out[op:end], out[src:op])
			}
		}
	}
	f.bits, f.nbits, f.pos, f.outPos = bits, nbits, pos, op
	return false, nil
}

// starve handles a symbol that consumed bits past the end of the input: in
// streaming mode it rewinds to the symbol's start and asks for more input.
func (f *inflater) starve(bits uint64, nbits uint, pos, op int, over uint) (bool, error) {
	if f.eof {
		return false, ErrUnexpectedEOF
	}
	f.bits, f.nbits, f.pos, f.outPos, f.overread = bits, nbits, pos, op, over
	return false, errNeedInput
}

// Decode decompresses a complete Deflate64 stream held in memory.
func Decode(src []byte) ([]byte, error) {
	out, _, err := decodeAppend(nil, src, true, nil)
	return out, err
}

// DecodeAppend decodes one Deflate64 stream at the start of src and appends
// the result to dst. It returns the extended slice and the number of bytes
// of src the stream occupied.
func DecodeAppend(dst, src []byte) ([]byte, int, error) {
	return decodeAppend(dst, src, true, nil)
}

func decodeAppend(dst, src []byte, d64 bool, dict []byte) ([]byte, int, error) {
	f := &inflater{in: src, eof: true, grow: true, d64: d64}
	start := len(dst)
	if len(dict) > 0 {
		w := windowSize
		if d64 {
			w = window64Size
		}
		if len(dict) > w {
			dict = dict[len(dict)-w:]
		}
		// History must precede the output; copy the dictionary in front
		// and strip it at the end.
		buf := make([]byte, 0, len(dict)+len(src)*3+4096)
		buf = append(buf, dict...)
		f.out = buf[:cap(buf)]
		f.outPos = len(dict)
		err := f.run()
		dst = append(dst, f.out[len(dict):f.outPos]...)
		return dst, f.consumed(), err
	}
	// Back-references must not reach into dst's existing bytes, so decode
	// into a fresh region when dst is non-empty.
	if start > 0 {
		out, n, err := decodeAppend(nil, src, d64, nil)
		return append(dst, out...), n, err
	}
	if cap(dst) < len(src)*3 {
		dst = make([]byte, 0, len(src)*3+4096)
	}
	f.out = dst[:cap(dst)]
	err := f.run()
	return f.out[:f.outPos], f.consumed(), err
}

func (f *inflater) run() error {
	for {
		err := f.step()
		if err == io.EOF {
			return f.finish()
		}
		if err != nil {
			if err == errNeedInput {
				return ErrUnexpectedEOF
			}
			return err
		}
	}
}

// finish returns unused whole bytes from the bit buffer to the input.
func (f *inflater) finish() error {
	if f.nbits == 0 && f.overread == 0 {
		return nil
	}
	return f.alignInput()
}

func (f *inflater) consumed() int { return f.pos }

// Reader decompresses a Deflate64 stream.
type Reader struct {
	br      *bufio.Reader
	own     bool // br was created by this Reader
	f       inflater
	readPos int
	err     error
	hist    int
}

// NewReader returns a reader that decompresses Deflate64 data from r. If r
// is a *bufio.Reader with a buffer of at least 4096 bytes (the default
// size), the decoder reads nothing past the end of the stream.
func NewReader(r io.Reader) *Reader {
	return newReader(r, true, nil)
}

// newReader also serves plain DEFLATE, which the tests use to compare with
// the standard library's encoder.
func newReader(r io.Reader, d64 bool, dict []byte) *Reader {
	z := new(Reader)
	z.f.d64 = d64
	z.Reset(r, dict)
	return z
}

// Reset discards the reader's state and makes it read from r, keeping its
// buffers. dict, if not empty, is a preset dictionary.
func (z *Reader) Reset(r io.Reader, dict []byte) {
	if br, ok := r.(*bufio.Reader); ok && br.Size() >= 4096 {
		z.br, z.own = br, false
	} else if z.own && z.br != nil {
		z.br.Reset(r)
	} else {
		z.br, z.own = bufio.NewReaderSize(r, 64<<10), true
	}
	d64 := z.f.d64
	hist := windowSize
	if d64 {
		hist = window64Size
	}
	out := z.f.out
	if len(out) != hist+128<<10 {
		out = make([]byte, hist+128<<10)
	}
	dl, dd := z.f.dynLitlen, z.f.dynDist
	z.f = inflater{out: out, d64: d64, dynLitlen: dl, dynDist: dd}
	z.hist = hist
	if len(dict) > hist {
		dict = dict[len(dict)-hist:]
	}
	z.f.outPos = copy(out, dict)
	z.readPos = z.f.outPos
	z.err = nil
}

// Read implements io.Reader.
func (z *Reader) Read(p []byte) (int, error) {
	for {
		if z.readPos < z.f.outPos {
			n := copy(p, z.f.out[z.readPos:z.f.outPos])
			z.readPos += n
			return n, nil
		}
		if z.err != nil {
			return 0, z.err
		}
		if len(p) == 0 {
			return 0, nil
		}
		z.fill()
	}
}

// WriteTo implements io.WriterTo.
func (z *Reader) WriteTo(w io.Writer) (int64, error) {
	var total int64
	for {
		if z.readPos < z.f.outPos {
			n, err := w.Write(z.f.out[z.readPos:z.f.outPos])
			total += int64(n)
			z.readPos += n
			if err != nil {
				return total, err
			}
			continue
		}
		if z.err != nil {
			if z.err == io.EOF {
				return total, nil
			}
			return total, z.err
		}
		z.fill()
	}
}

func (z *Reader) fill() {
	f := &z.f
	if len(f.out)-f.outPos < maxMatch*2 || f.pendLen > len(f.out)-f.outPos {
		keep := z.hist
		if keep > f.outPos {
			keep = f.outPos
		}
		copy(f.out, f.out[f.outPos-keep:f.outPos])
		f.outPos = keep
		z.readPos = keep
	}
	if f.pendLen > 0 {
		src := f.outPos - f.pendDist
		end := f.outPos + f.pendLen
		for f.outPos < end {
			f.outPos += copy(f.out[f.outPos:end], f.out[src:f.outPos])
		}
		f.pendLen = 0
	}
	if f.in == nil {
		if err := z.refillInput(); err != nil {
			z.err = err
			return
		}
	}
	for f.pendLen == 0 && f.outPos == z.readPos && len(f.out)-f.outPos >= maxMatch*2 {
		err := f.step()
		switch err {
		case nil:
		case errNeedInput:
			if f.outPos != z.readPos {
				return
			}
			if err := z.refillInput(); err != nil {
				z.err = err
				return
			}
		case io.EOF:
			if err := f.finish(); err != nil {
				z.err = err
				return
			}
			z.br.Discard(f.pos)
			f.in, f.pos = nil, 0
			z.err = io.EOF
			return
		default:
			z.err = err
			return
		}
	}
}

// refillInput returns the whole real bytes held in the bit buffer to bufio,
// then reads at least one more byte.
func (z *Reader) refillInput() error {
	f := &z.f
	if f.in != nil {
		whole := f.nbits>>3 - f.overread
		f.bits &= 1<<(f.nbits&7) - 1
		f.pos -= int(whole)
		f.nbits &= 7
		f.overread = 0
		z.br.Discard(f.pos)
	}
	f.in, f.pos = nil, 0
	want := z.br.Buffered() + 1
	if want > z.br.Size() {
		want = z.br.Size()
	}
	_, err := z.br.Peek(want)
	if err == io.EOF {
		f.eof = true
	} else if err != nil && err != bufio.ErrBufferFull {
		return err
	}
	f.in, _ = z.br.Peek(z.br.Buffered())
	if f.in == nil {
		f.in = []byte{}
	}
	return nil
}

// Close implements io.Closer. It does not close the underlying reader.
func (z *Reader) Close() error {
	if z.err == io.EOF || z.err == nil {
		return nil
	}
	return z.err
}
