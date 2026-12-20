// Package brotli implements a Brotli encoder and decoder (RFC 7932) using
// only the Go standard library.
//
//	zr := brotli.NewReader(resp.Body)
//	defer zr.Close()
//	data, err := io.ReadAll(zr)
//
// A Reader decodes in a goroutine of its own; read it to the end or Close it.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package brotli

import (
	"bufio"
	_ "embed"
	"errors"
	"fmt"
	"io"
)

//go:embed dictionary.bin
var dictionary []byte

var dictSizeBits = [25]uint8{0, 0, 0, 0, 10, 10, 11, 11, 10, 10, 10, 10, 10, 9, 9, 8, 7, 7, 8, 7, 7, 6, 6, 5, 5}

var dictOffsets = func() [26]int {
	var o [26]int
	for l := 4; l <= 24; l++ {
		o[l+1] = o[l] + l<<dictSizeBits[l]
	}
	return o
}()

// ErrCorrupt reports malformed Brotli data.
var ErrCorrupt = errors.New("brotli: corrupt stream")

// Reader decompresses a Brotli stream. Make one with NewReader; a Reader
// is for use by one goroutine at a time.
//
// The decoder runs in a goroutine of its own, started by NewReader, that
// reads from the source and hands decoded bytes to Read. It ends when the
// stream ends, when the stream is found corrupt, or when Close is called.
// Read the stream to the end or call Close, or the goroutine stays blocked
// and keeps its memory (the stream's window, up to 16 MiB).
type Reader struct {
	pr *io.PipeReader
}

// NewReader returns a Reader that decompresses the Brotli stream in r.
// Close it to release the decoder if the stream is not read to the end.
// If r is not an io.ByteReader it is buffered, so the decoder may read
// past the end of the stream.
func NewReader(r io.Reader) *Reader {
	pr, pw := io.Pipe()
	br, ok := r.(io.ByteReader)
	if !ok {
		br = bufio.NewReaderSize(r, 32<<10)
	}
	go func() {
		d := &decoder{br: bitReader{r: br}, w: pw}
		var err error
		// A panic in this goroutine would end the whole process, and no
		// caller could recover it. Whatever goes wrong in the decoder (or
		// in r) on some input reaches Read as an error instead (#433).
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("%w (decoder fault: %v)", ErrCorrupt, p)
			}
			pw.CloseWithError(err)
		}()
		err = d.run()
		if err != nil {
			// Hand over what was decoded before the stream broke off, as
			// the reference decoder does.
			d.flush()
		}
	}()
	return &Reader{pr: pr}
}

// Read reads decompressed bytes into p. It returns io.EOF at the end of
// the stream, and ErrCorrupt (or an error wrapping it) for malformed data,
// or the source's error, after the bytes decoded before it.
func (z *Reader) Read(p []byte) (int, error) {
	return z.pr.Read(p)
}

// Close stops the decoder. The goroutine exits once it next hands over
// output; if it is blocked reading the source, it exits when that read
// returns. Close does not close the source. Read after Close returns
// io.ErrClosedPipe. Close always returns nil.
func (z *Reader) Close() error {
	return z.pr.Close()
}

// Decode decompresses a complete Brotli stream held in memory.
func Decode(src []byte) ([]byte, error) {
	r := NewReader(&byteSliceReader{b: src})
	defer r.Close()
	return io.ReadAll(r)
}

type byteSliceReader struct {
	b []byte
	i int
}

func (r *byteSliceReader) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}

func (r *byteSliceReader) ReadByte() (byte, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	r.i++
	return r.b[r.i-1], nil
}

// ---- bit reader (LSB first) ----

type bitReader struct {
	r     io.ByteReader
	acc   uint64
	n     uint // valid bits in acc
	eof   bool
	extra uint // zero bits appended after EOF
	err   error
}

func (b *bitReader) fill(need uint) {
	for b.n < need {
		c, err := b.r.ReadByte()
		if err != nil {
			if err != io.EOF {
				b.err = err
			}
			b.eof = true
			b.extra += 8
			c = 0
		}
		b.acc |= uint64(c) << b.n
		b.n += 8
	}
}

func (b *bitReader) peek(n uint) uint32 {
	if b.n < n {
		b.fill(n)
	}
	return uint32(b.acc & (1<<n - 1))
}

func (b *bitReader) skip(n uint) {
	b.acc >>= n
	b.n -= n
}

func (b *bitReader) read(n uint) uint32 {
	if n == 0 {
		return 0
	}
	v := b.peek(n)
	b.skip(n)
	return v
}

// overrun reports whether more bits were consumed than the input had.
func (b *bitReader) overrun() bool {
	return b.extra > b.n
}

// bad returns the error to stop with once the input turned out corrupt or
// ran out, so that no output is made from bits that were never there.
func (b *bitReader) bad() error {
	if b.err != nil {
		return b.err
	}
	if b.extra > b.n {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// alignZero skips to a byte boundary; the skipped bits must be zero.
func (b *bitReader) alignZero() bool {
	k := b.n % 8
	return b.read(k) == 0
}

func (b *bitReader) readByteAligned() (byte, error) {
	if b.n >= 8 {
		v := byte(b.acc)
		b.skip(8)
		return v, nil
	}
	c, err := b.r.ReadByte()
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return c, err
}

// ---- prefix codes ----

const rootBits = 8

// huffman is a two-level decoding table. An entry holds the symbol in the
// low 16 bits and the code length in bits 16-23; root entries with bit 31
// set point to a subtable (offset in bits 0-19, index bits in 20-27).
type huffman struct {
	table  []uint32
	single bool // one symbol, zero-length code
	sym    uint16
}

func reverseBits(v uint32, n uint) uint32 {
	var r uint32
	for i := uint(0); i < n; i++ {
		r = r<<1 | v&1
		v >>= 1
	}
	return r
}

// build makes a canonical prefix code from code lengths (0 = unused).
func (h *huffman) build(lens []uint8) error {
	var count [16]int
	nsym := 0
	maxLen := 0
	var last int
	for s, l := range lens {
		if l > 0 {
			count[l]++
			nsym++
			last = s
			maxLen = max(maxLen, int(l))
		}
	}
	if nsym == 0 {
		return ErrCorrupt
	}
	if nsym == 1 {
		h.single, h.sym, h.table = true, uint16(last), nil
		return nil
	}
	h.single = false
	var next [16]uint32
	code := uint32(0)
	for l := 1; l < 16; l++ {
		code = (code + uint32(count[l-1])) << 1
		next[l] = code
	}
	// lengths of the longest code below each root prefix
	var subMax [1 << rootBits]uint8
	codes := make([]uint32, len(lens))
	for s, l := range lens {
		if l == 0 {
			continue
		}
		c := reverseBits(next[l], uint(l))
		next[l]++
		codes[s] = c
		if l > rootBits {
			p := c & (1<<rootBits - 1)
			subMax[p] = max(subMax[p], l)
		}
	}
	size := 1 << rootBits
	var subOff [1 << rootBits]int
	for p := range subMax {
		if subMax[p] > 0 {
			subOff[p] = size
			size += 1 << (subMax[p] - rootBits)
		}
	}
	if cap(h.table) >= size {
		h.table = h.table[:size]
		clear(h.table)
	} else {
		h.table = make([]uint32, size)
	}
	for p := range subMax {
		if subMax[p] > 0 {
			h.table[p] = 1<<31 | uint32(subMax[p]-rootBits)<<20 | uint32(subOff[p])
		}
	}
	for s, l := range lens {
		if l == 0 {
			continue
		}
		c := codes[s]
		e := uint32(s) | uint32(l)<<16
		if l <= rootBits {
			for j := c; j < 1<<rootBits; j += 1 << l {
				h.table[j] = e
			}
			continue
		}
		p := c & (1<<rootBits - 1)
		sb := uint(subMax[p] - rootBits)
		for j := c >> rootBits; j < 1<<sb; j += 1 << (l - rootBits) {
			h.table[subOff[p]+int(j)] = e
		}
	}
	return nil
}

func (b *bitReader) decode(h *huffman) uint16 {
	if h.single {
		return h.sym
	}
	v := b.peek(15)
	e := h.table[v&(1<<rootBits-1)]
	if e&(1<<31) != 0 {
		sb := (e >> 20) & 0xff
		e = h.table[(e&0xfffff)+(v>>rootBits)&(1<<sb-1)]
	}
	l := (e >> 16) & 0xff
	if l == 0 {
		b.err = ErrCorrupt
		return 0
	}
	b.skip(uint(l))
	return uint16(e)
}

var codeLenOrder = [18]int{1, 2, 3, 4, 0, 5, 17, 6, 16, 7, 8, 9, 10, 11, 12, 13, 14, 15}
var clPrefixLen = [16]uint8{2, 2, 2, 3, 2, 2, 2, 4, 2, 2, 2, 3, 2, 2, 2, 4}
var clPrefixVal = [16]uint8{0, 4, 3, 2, 0, 4, 3, 1, 0, 4, 3, 2, 0, 4, 3, 5}

func bitsFor(alphabet int) uint {
	n := uint(0)
	for (1 << n) < alphabet {
		n++
	}
	return n
}

// readPrefixCode reads a prefix code over alphabet symbols into h.
func (d *decoder) readPrefixCode(h *huffman, alphabet int) error {
	b := &d.br
	lens := d.lensBuf[:alphabet]
	clear(lens)
	hskip := b.read(2)
	if hskip == 1 {
		nsym := int(b.read(2)) + 1
		bits := bitsFor(alphabet)
		var syms [4]int
		for i := 0; i < nsym; i++ {
			syms[i] = int(b.read(bits))
			if syms[i] >= alphabet {
				return ErrCorrupt
			}
			for j := 0; j < i; j++ {
				if syms[j] == syms[i] {
					return ErrCorrupt
				}
			}
		}
		switch nsym {
		case 1:
			h.single, h.sym, h.table = true, uint16(syms[0]), nil
			return nil
		case 2:
			lens[syms[0]], lens[syms[1]] = 1, 1
		case 3:
			lens[syms[0]], lens[syms[1]], lens[syms[2]] = 1, 2, 2
		case 4:
			if b.read(1) == 0 {
				lens[syms[0]], lens[syms[1]], lens[syms[2]], lens[syms[3]] = 2, 2, 2, 2
			} else {
				lens[syms[0]], lens[syms[1]], lens[syms[2]], lens[syms[3]] = 1, 2, 3, 3
			}
		}
		return h.build(lens)
	}
	// complex prefix code
	var clLens [18]uint8
	space := 32
	num := 0
	for i := int(hskip); i < 18; i++ {
		v := b.peek(4)
		b.skip(uint(clPrefixLen[v]))
		l := clPrefixVal[v]
		clLens[codeLenOrder[i]] = l
		if l != 0 {
			space -= 32 >> l
			num++
			if space <= 0 {
				break
			}
		}
	}
	if num != 1 && space != 0 {
		return ErrCorrupt
	}
	var clh huffman
	if err := clh.build(clLens[:]); err != nil {
		return err
	}
	sym := 0
	prevLen := uint8(8)
	repeat := 0
	repeatLen := uint8(0)
	space = 32768
	for sym < alphabet && space > 0 {
		cl := b.decode(&clh)
		if b.err != nil {
			return b.err
		}
		if cl < 16 {
			repeat = 0
			lens[sym] = uint8(cl)
			sym++
			if cl != 0 {
				prevLen = uint8(cl)
				space -= 32768 >> cl
			}
			continue
		}
		extra := uint(2)
		newLen := prevLen
		if cl == 17 {
			extra, newLen = 3, 0
		}
		if repeatLen != newLen {
			repeat, repeatLen = 0, newLen
		}
		old := repeat
		if repeat > 0 {
			repeat = (repeat - 2) << extra
		}
		repeat += int(b.read(extra)) + 3
		delta := repeat - old
		if sym+delta > alphabet {
			return ErrCorrupt
		}
		for i := 0; i < delta; i++ {
			lens[sym] = repeatLen
			sym++
		}
		if repeatLen != 0 {
			space -= delta << (15 - repeatLen)
		}
	}
	if space != 0 {
		return ErrCorrupt
	}
	return h.build(lens)
}

// ---- decoder ----

var blockLenExtra = [26]uint8{2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 6, 6, 7, 8, 9, 10, 11, 12, 13, 24}
var blockLenOffset = [26]uint32{1, 5, 9, 13, 17, 25, 33, 41, 49, 65, 81, 97, 113, 145, 177, 209, 241, 305, 369, 497, 753, 1265, 2289, 4337, 8433, 16625}

var insLenExtra = [24]uint8{0, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 12, 14, 24}
var insLenOffset = [24]uint32{0, 1, 2, 3, 4, 5, 6, 8, 10, 14, 18, 26, 34, 50, 66, 98, 130, 194, 322, 578, 1090, 2114, 6210, 22594}
var copyLenExtra = [24]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 24}
var copyLenOffset = [24]uint32{2, 3, 4, 5, 6, 7, 8, 9, 10, 12, 14, 18, 22, 30, 38, 54, 70, 102, 134, 198, 326, 582, 1094, 2118}

// insert and copy code bases per cell of 64 command symbols
var cellIns = [11]uint32{0, 0, 0, 0, 8, 8, 0, 16, 8, 16, 16}
var cellCopy = [11]uint32{0, 8, 0, 8, 0, 8, 16, 0, 16, 8, 16}

type blockCat struct {
	n         int // number of block types
	typeCode  huffman
	countCode huffman
	cur, prev int
	remaining uint32
}

type decoder struct {
	br      bitReader
	w       io.Writer
	win     []byte
	mask    int64
	pos     int64 // total bytes produced
	flushed int64
	maxDist int64
	dist    [4]int64 // last distances, dist[0] newest
	lensBuf [1024]uint8
}

func (d *decoder) flush() error {
	for d.flushed < d.pos {
		start := d.flushed & d.mask
		end := min(int64(len(d.win)), start+(d.pos-d.flushed))
		if _, err := d.w.Write(d.win[start:end]); err != nil {
			return err
		}
		d.flushed += end - start
	}
	return nil
}

func (d *decoder) emit(c byte) error {
	if d.pos-d.flushed == int64(len(d.win)) {
		if err := d.flush(); err != nil {
			return err
		}
	}
	d.win[d.pos&d.mask] = c
	d.pos++
	return nil
}

func (d *decoder) readVarNum() int {
	// 1..256: 0 -> 1, 1 NNN extra -> 2^NNN + extra + 1
	if d.br.read(1) == 0 {
		return 1
	}
	n := uint(d.br.read(3))
	if n == 0 {
		return 2
	}
	return (1 << n) + int(d.br.read(n)) + 1
}

func (d *decoder) readBlockCount(c *blockCat) uint32 {
	code := d.br.decode(&c.countCode)
	if code >= 26 {
		d.br.err = ErrCorrupt
		return 1
	}
	return blockLenOffset[code] + d.br.read(uint(blockLenExtra[code]))
}

func (d *decoder) readBlockCat(c *blockCat) error {
	c.n = d.readVarNum()
	c.cur, c.prev = 0, 1
	c.remaining = 1 << 28
	if c.n < 2 {
		return nil
	}
	if err := d.readPrefixCode(&c.typeCode, c.n+2); err != nil {
		return err
	}
	if err := d.readPrefixCode(&c.countCode, 26); err != nil {
		return err
	}
	c.remaining = d.readBlockCount(c)
	return d.br.err
}

func (d *decoder) switchBlock(c *blockCat) {
	if c.n < 2 {
		// One block type: there is no type or count code to read, and
		// the count means nothing. It can still run out, because a
		// command may produce no output (no literals and a dictionary
		// word that a transform cuts to nothing), so a meta-block holds
		// any number of them. The reference decoder does not switch
		// either (DecodeBlockTypeAndLength returns at once) (#433).
		c.remaining = 1 << 28
		return
	}
	sym := int(d.br.decode(&c.typeCode))
	var t int
	switch sym {
	case 0:
		t = c.prev
	case 1:
		t = (c.cur + 1) % c.n
	default:
		t = sym - 2
	}
	if t >= c.n {
		d.br.err = ErrCorrupt
		return
	}
	c.prev, c.cur = c.cur, t
	c.remaining = d.readBlockCount(c)
}

func (d *decoder) readContextMap(size, ntrees int) ([]uint8, error) {
	m := make([]uint8, size)
	if ntrees < 2 {
		return m, nil
	}
	rleMax := 0
	if d.br.read(1) == 1 {
		rleMax = int(d.br.read(4)) + 1
	}
	var h huffman
	if err := d.readPrefixCode(&h, ntrees+rleMax); err != nil {
		return nil, err
	}
	for i := 0; i < size; {
		s := int(d.br.decode(&h))
		if d.br.err != nil {
			return nil, d.br.err
		}
		switch {
		case s == 0:
			m[i] = 0
			i++
		case s <= rleMax:
			run := (1 << s) + int(d.br.read(uint(s)))
			if i+run > size {
				return nil, ErrCorrupt
			}
			i += run // already zero
		default:
			v := s - rleMax
			if v >= ntrees {
				return nil, ErrCorrupt
			}
			m[i] = uint8(v)
			i++
		}
	}
	if d.br.read(1) == 1 { // inverse move-to-front
		var mtf [256]uint8
		for i := range mtf {
			mtf[i] = uint8(i)
		}
		for i, v := range m {
			idx := int(v) // int: idx+1 overflows uint8 when idx is 255
			val := mtf[idx]
			m[i] = val
			copy(mtf[1:idx+1], mtf[:idx])
			mtf[0] = val
		}
	}
	return m, nil
}

func (d *decoder) run() error {
	b := &d.br
	// window size
	wbits := uint(16)
	if b.read(1) == 1 {
		if n := b.read(3); n != 0 {
			wbits = 17 + uint(n)
		} else if m := b.read(3); m != 0 {
			if m == 1 {
				return errors.New("brotli: large-window streams are not supported")
			}
			wbits = 8 + uint(m)
		} else {
			wbits = 17
		}
	}
	d.win = make([]byte, 1<<wbits)
	d.mask = int64(len(d.win) - 1)
	d.maxDist = int64(1<<wbits) - 16
	d.dist = [4]int64{4, 11, 15, 16}

	for {
		last := b.read(1) == 1
		if last && b.read(1) == 1 {
			break // ISLASTEMPTY
		}
		mnibbles := b.read(2)
		if mnibbles == 3 { // metadata
			if b.read(1) != 0 {
				return ErrCorrupt
			}
			nb := uint(b.read(2))
			skip := 0
			for i := uint(0); i < nb; i++ {
				v := int(b.read(8))
				if v == 0 && i+1 == nb && nb > 1 {
					return ErrCorrupt // non-minimal MSKIPLEN
				}
				skip |= v << (8 * i)
			}
			if nb > 0 {
				skip++
			}
			if !b.alignZero() {
				return ErrCorrupt
			}
			for i := 0; i < skip; i++ {
				if _, err := b.readByteAligned(); err != nil {
					return err
				}
			}
			if last {
				break
			}
			continue
		}
		mlenBits := uint(4 * (mnibbles + 4))
		mlen := int64(b.read(mlenBits))
		if mnibbles > 0 && mlen>>(mlenBits-4) == 0 {
			return ErrCorrupt // non-minimal MLEN
		}
		mlen++
		if !last && b.read(1) == 1 { // uncompressed
			if !b.alignZero() {
				return ErrCorrupt
			}
			for i := int64(0); i < mlen; i++ {
				c, err := b.readByteAligned()
				if err != nil {
					return err
				}
				if err := d.emit(c); err != nil {
					return err
				}
			}
			if err := d.flush(); err != nil {
				return err
			}
			continue
		}
		if err := d.metaBlock(mlen); err != nil {
			return err
		}
		if b.err != nil {
			return b.err
		}
		if b.overrun() {
			return io.ErrUnexpectedEOF
		}
		if err := d.flush(); err != nil {
			return err
		}
		if last {
			break
		}
	}
	if !b.alignZero() {
		return ErrCorrupt
	}
	if b.err != nil {
		return b.err
	}
	if b.overrun() {
		return io.ErrUnexpectedEOF
	}
	if err := d.flush(); err != nil {
		return err
	}
	// Like the reference decoder (and curl), reject input after the end
	// of the stream.
	if b.n-b.extra >= 8 {
		return ErrCorrupt
	}
	if !b.eof {
		if _, err := b.r.ReadByte(); err == nil {
			return ErrCorrupt
		} else if err != io.EOF {
			return err
		}
	}
	return nil
}

func (d *decoder) metaBlock(mlen int64) error {
	b := &d.br
	var cats [3]blockCat // literal, insert&copy, distance
	for i := range cats {
		if err := d.readBlockCat(&cats[i]); err != nil {
			return err
		}
	}
	npostfix := uint(b.read(2))
	ndirect := int64(b.read(4)) << npostfix
	modes := make([]uint8, cats[0].n)
	for i := range modes {
		modes[i] = uint8(b.read(2))
	}
	ntreesL := d.readVarNum()
	cmapL, err := d.readContextMap(64*cats[0].n, ntreesL)
	if err != nil {
		return err
	}
	ntreesD := d.readVarNum()
	cmapD, err := d.readContextMap(4*cats[2].n, ntreesD)
	if err != nil {
		return err
	}
	litCodes := make([]huffman, ntreesL)
	for i := range litCodes {
		if err := d.readPrefixCode(&litCodes[i], 256); err != nil {
			return err
		}
	}
	cmdCodes := make([]huffman, cats[1].n)
	for i := range cmdCodes {
		if err := d.readPrefixCode(&cmdCodes[i], 704); err != nil {
			return err
		}
	}
	distAlphabet := 16 + int(ndirect) + (48 << npostfix)
	distCodes := make([]huffman, ntreesD)
	for i := range distCodes {
		if err := d.readPrefixCode(&distCodes[i], distAlphabet); err != nil {
			return err
		}
	}
	if b.err != nil {
		return b.err
	}
	postfixMask := int64(1)<<npostfix - 1
	end := d.pos + mlen
	for d.pos < end {
		if b.err != nil {
			return b.err
		}
		if b.overrun() {
			return io.ErrUnexpectedEOF
		}
		ci := &cats[1]
		if ci.remaining == 0 {
			d.switchBlock(ci)
		}
		ci.remaining--
		cmd := uint32(b.decode(&cmdCodes[ci.cur]))
		if cmd >= 704 {
			return ErrCorrupt
		}
		cell := cmd >> 6
		insCode := cellIns[cell] + (cmd>>3)&7
		copyCode := cellCopy[cell] + cmd&7
		insLen := int64(insLenOffset[insCode] + b.read(uint(insLenExtra[insCode])))
		copyLen := int64(copyLenOffset[copyCode] + b.read(uint(copyLenExtra[copyCode])))
		if err := b.bad(); err != nil {
			return err
		}
		if d.pos+insLen > end {
			return ErrCorrupt
		}
		cl := &cats[0]
		for i := int64(0); i < insLen; i++ {
			if cl.remaining == 0 {
				d.switchBlock(cl)
			}
			cl.remaining--
			var p1, p2 byte
			if d.pos > 0 {
				p1 = d.win[(d.pos-1)&d.mask]
			}
			if d.pos > 1 {
				p2 = d.win[(d.pos-2)&d.mask]
			}
			mode := int(modes[cl.cur]) * 512
			ctx := contextLUT[mode+int(p1)] | contextLUT[mode+256+int(p2)]
			tree := cmapL[64*cl.cur+int(ctx)]
			lit := b.decode(&litCodes[tree])
			if err := b.bad(); err != nil {
				return err
			}
			if err := d.emit(byte(lit)); err != nil {
				return err
			}
		}
		if d.pos >= end {
			break
		}
		var distance int64
		implicit := cmd < 128
		var dcode int64
		if implicit {
			distance = d.dist[0]
		} else {
			cd := &cats[2]
			if cd.remaining == 0 {
				d.switchBlock(cd)
			}
			cd.remaining--
			cid := int64(3)
			if copyLen <= 4 {
				cid = copyLen - 2
			}
			tree := cmapD[4*cd.cur+int(cid)]
			dcode = int64(b.decode(&distCodes[tree]))
			switch {
			case dcode < 16:
				distance = shortDistance(d.dist, int(dcode))
			case dcode < 16+ndirect:
				distance = dcode - 15
			default:
				x := dcode - ndirect - 16
				nbits := uint(1 + (x >> (npostfix + 1)))
				extra := int64(b.read(nbits))
				hcode := x >> npostfix
				lcode := x & postfixMask
				offset := ((2 + (hcode & 1)) << nbits) - 4
				distance = ((offset + extra) << npostfix) + lcode + ndirect + 1
			}
			if err := b.bad(); err != nil {
				return err
			}
			if distance <= 0 {
				return ErrCorrupt
			}
		}
		maxDist := min(d.maxDist, d.pos)
		if distance > maxDist {
			// static dictionary reference
			if copyLen < 4 || copyLen > 24 {
				return ErrCorrupt
			}
			sb := uint(dictSizeBits[copyLen])
			wordID := distance - maxDist - 1
			idx := wordID & (1<<sb - 1)
			tid := wordID >> sb
			if tid >= int64(len(transforms)) {
				return ErrCorrupt
			}
			off := dictOffsets[copyLen] + int(idx)*int(copyLen)
			word := transformWord(dictionary[off:off+int(copyLen)], transforms[tid])
			if d.pos+int64(len(word)) > end {
				return ErrCorrupt
			}
			for _, c := range word {
				if err := d.emit(c); err != nil {
					return err
				}
			}
			continue
		}
		if !implicit && dcode != 0 {
			d.dist = [4]int64{distance, d.dist[0], d.dist[1], d.dist[2]}
		}
		if d.pos+copyLen > end {
			return ErrCorrupt
		}
		for i := int64(0); i < copyLen; i++ {
			if err := d.emit(d.win[(d.pos-distance)&d.mask]); err != nil {
				return err
			}
		}
	}
	return nil
}

func shortDistance(r [4]int64, code int) int64 {
	switch code {
	case 0, 1, 2, 3:
		return r[code]
	}
	base := r[0]
	if code >= 10 {
		base = r[1]
	}
	k := (code - 4) % 6 // 0..5 -> -1,+1,-2,+2,-3,+3
	delta := int64(k/2 + 1)
	if k%2 == 0 {
		return base - delta
	}
	return base + delta
}

func ferment(w []byte, pos int) int {
	if w[pos] < 192 {
		if w[pos] >= 'a' && w[pos] <= 'z' {
			w[pos] ^= 32
		}
		return 1
	}
	if w[pos] < 224 {
		if pos+1 < len(w) {
			w[pos+1] ^= 32
		}
		return 2
	}
	if pos+2 < len(w) {
		w[pos+2] ^= 5
	}
	return 3
}

func transformWord(word []byte, t transform) []byte {
	w := append([]byte(nil), word...)
	switch {
	case t.typ >= 1 && t.typ <= 9:
		n := int(t.typ)
		if n > len(w) {
			n = len(w)
		}
		w = w[:len(w)-n]
	case t.typ >= 12 && t.typ <= 20:
		n := int(t.typ) - 11
		if n > len(w) {
			n = len(w)
		}
		w = w[n:]
	case t.typ == 10:
		if len(w) > 0 {
			ferment(w, 0)
		}
	case t.typ == 11:
		for i := 0; i < len(w); {
			i += ferment(w, i)
		}
	}
	out := make([]byte, 0, len(t.prefix)+len(w)+len(t.suffix))
	out = append(out, t.prefix...)
	out = append(out, w...)
	return append(out, t.suffix...)
}
