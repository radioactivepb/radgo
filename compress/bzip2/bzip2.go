// Package bzip2 implements a bzip2 encoder. The standard library's
// compress/bzip2 decodes bzip2 but cannot write it.
//
// Blocks are sorted with SA-IS (linear time, so repetitive input is never
// slow) and compressed on several goroutines at once. The output is
// byte-for-byte a valid bzip2 stream that bzip2(1) and the standard
// library decode.
//
//	w, err := bzip2.NewWriter(f, nil) // nil: level 9
//	if err != nil { ... }
//	if _, err := w.Write(data); err != nil { ... }
//	err = w.Close()
//
// A Writer is for use by one goroutine at a time. It compresses blocks on
// goroutines of its own, up to GOMAXPROCS at once; each ends when its
// block is done.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package bzip2

import (
	"errors"
	"io"
	"runtime"

	"git.radon.win/radon/radlib-go/v2/compress/internal/sais"
)

const (
	maxGroups = 6
	groupSize = 50
	maxLen    = 17 // longest Huffman code the encoder makes (the format allows 20)
)

var crcTable [256]uint32

func init() {
	for i := range crcTable {
		c := uint32(i) << 24
		for k := 0; k < 8; k++ {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04C11DB7
			} else {
				c <<= 1
			}
		}
		crcTable[i] = c
	}
}

func crcUpdate(crc uint32, b byte) uint32 {
	return crc<<8 ^ crcTable[byte(crc>>24)^b]
}

// bitWriter writes bits MSB first.
type bitWriter struct {
	out   []byte
	acc   uint64
	nbits uint
}

func (w *bitWriter) write(v uint32, n uint) {
	w.acc = w.acc<<n | uint64(v)&(1<<n-1)
	w.nbits += n
	for w.nbits >= 8 {
		w.nbits -= 8
		w.out = append(w.out, byte(w.acc>>w.nbits))
	}
}

// appendBits appends the first n bits of b.
func (w *bitWriter) appendBits(b []byte, n int) {
	if w.nbits == 0 {
		w.out = append(w.out, b[:n/8]...)
	} else {
		for _, c := range b[:n/8] {
			w.write(uint32(c), 8)
		}
	}
	if r := n % 8; r != 0 {
		w.write(uint32(b[n/8]>>(8-r)), uint(r))
	}
}

// block is one block of RLE1 output with the CRC of its original bytes.
type block struct {
	data []byte
	crc  uint32
	out  []byte // compressed bits
	bits int
	done chan struct{}
}

// Writer compresses to bzip2.
type Writer struct {
	w        io.Writer
	level    int
	max      int // block size limit for RLE1 output
	cur      *block
	runByte  int // -1: no run
	runLen   int
	combined uint32
	header   bool
	err      error

	workers int
	pending []*block
	sem     chan struct{}
	bw      bitWriter
}

var errClosed = errors.New("bzip2: writer is closed")

// WriterOptions configures a Writer. A nil *WriterOptions, or the zero
// value, means level 9.
type WriterOptions struct {
	// Level is 1 to 9: the block size in units of 100,000 bytes. Level 9
	// compresses best and is bzip2's default; 0 means 9.
	Level int
}

// NewWriter returns a Writer that compresses to w. opt may be nil. It
// fails if opt.Level is outside 0 to 9.
func NewWriter(w io.Writer, opt *WriterOptions) (*Writer, error) {
	level := 9
	if opt != nil && opt.Level != 0 {
		level = opt.Level
	}
	if level < 1 || level > 9 {
		return nil, errors.New("bzip2: level must be 1 to 9")
	}
	n := runtime.GOMAXPROCS(0)
	z := &Writer{w: w, level: level, max: level*100000 - 19, runByte: -1, workers: n,
		sem: make(chan struct{}, n)}
	return z, nil
}

// Encode compresses src in one call. opt may be nil (level 9).
func Encode(src []byte, opt *WriterOptions) ([]byte, error) {
	var buf sliceWriter
	w, err := NewWriter(&buf, opt)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(src); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.b, nil
}

type sliceWriter struct{ b []byte }

func (s *sliceWriter) Write(p []byte) (int, error) {
	s.b = append(s.b, p...)
	return len(p), nil
}

func (z *Writer) newBlock() *block {
	return &block{data: make([]byte, 0, z.max+5), crc: 0xFFFFFFFF, done: make(chan struct{})}
}

// Write implements io.Writer.
func (z *Writer) Write(p []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	for _, c := range p {
		if int(c) == z.runByte && z.runLen < 255 {
			z.runLen++
			continue
		}
		if z.runLen > 0 {
			if err := z.flushRun(); err != nil {
				return 0, err
			}
		}
		z.runByte, z.runLen = int(c), 1
	}
	return len(p), nil
}

// flushRun writes the pending run to the current block (RLE1).
func (z *Writer) flushRun() error {
	if z.cur == nil {
		z.cur = z.newBlock()
	}
	need := min(z.runLen, 4)
	if z.runLen >= 4 {
		need = 5
	}
	if len(z.cur.data)+need > z.max {
		if err := z.endBlock(); err != nil {
			return err
		}
		z.cur = z.newBlock()
	}
	b := z.cur
	c := byte(z.runByte)
	for i := 0; i < z.runLen; i++ {
		b.crc = crcUpdate(b.crc, c)
	}
	if z.runLen < 4 {
		for i := 0; i < z.runLen; i++ {
			b.data = append(b.data, c)
		}
	} else {
		b.data = append(b.data, c, c, c, c, byte(z.runLen-4))
	}
	z.runLen = 0
	return nil
}

// endBlock hands the current block to a worker and writes finished blocks
// in order.
func (z *Writer) endBlock() error {
	b := z.cur
	z.cur = nil
	if b == nil || len(b.data) == 0 {
		return nil
	}
	b.crc = ^b.crc
	z.sem <- struct{}{}
	go func() {
		compressBlock(b)
		<-z.sem
		close(b.done)
	}()
	z.pending = append(z.pending, b)
	return z.drain(len(z.pending) > z.workers)
}

// drain writes finished blocks; if wait, it waits for the oldest one.
func (z *Writer) drain(wait bool) error {
	if !z.header {
		z.header = true
		z.bw.out = append(z.bw.out, 'B', 'Z', 'h', byte('0'+z.level))
	}
	for len(z.pending) > 0 {
		b := z.pending[0]
		if wait {
			<-b.done
			wait = false
		} else {
			select {
			case <-b.done:
			default:
				return z.flushOut()
			}
		}
		z.combined = (z.combined<<1 | z.combined>>31) ^ b.crc
		z.bw.appendBits(b.out, b.bits)
		z.pending = z.pending[1:]
	}
	return z.flushOut()
}

func (z *Writer) flushOut() error {
	if len(z.bw.out) == 0 {
		return nil
	}
	if _, err := z.w.Write(z.bw.out); err != nil {
		z.err = err
		return err
	}
	z.bw.out = z.bw.out[:0]
	return nil
}

// Close flushes the last block and writes the stream trailer. It does not
// close the underlying writer.
func (z *Writer) Close() error {
	if z.err == errClosed {
		return nil
	}
	if z.err != nil {
		return z.err
	}
	if z.runLen > 0 {
		if err := z.flushRun(); err != nil {
			return err
		}
	}
	if err := z.endBlock(); err != nil {
		return err
	}
	for len(z.pending) > 0 {
		if err := z.drain(true); err != nil {
			return err
		}
	}
	if err := z.drain(false); err != nil { // writes the header for empty input
		return err
	}
	z.bw.write(0x177245, 24)
	z.bw.write(0x385090, 24)
	z.bw.write(z.combined, 32)
	if z.bw.nbits > 0 {
		z.bw.write(0, 8-z.bw.nbits)
	}
	if err := z.flushOut(); err != nil {
		return err
	}
	z.err = errClosed
	return nil
}

// Reset discards the writer's state and makes it write a new stream to w.
func (z *Writer) Reset(w io.Writer) {
	for _, b := range z.pending {
		<-b.done
	}
	*z = Writer{w: w, level: z.level, max: z.max, runByte: -1, workers: z.workers, sem: z.sem}
}

// compressBlock runs BWT, MTF/RLE2 and Huffman coding on b.data.
func compressBlock(b *block) {
	data := b.data
	n := len(data)
	var inUse [256]bool
	for _, c := range data {
		inUse[c] = true
	}
	var unseqToSeq [256]byte
	nInUse := 0
	for i := 0; i < 256; i++ {
		if inUse[i] {
			unseqToSeq[i] = byte(nInUse)
			nInUse++
		}
	}
	tr := make([]byte, n)
	orig := bwt(data, tr)

	// MTF and RLE2.
	alpha := nInUse + 2
	eob := uint16(nInUse + 1)
	syms := make([]uint16, 0, n+1)
	var mtf [256]byte
	for i := range mtf {
		mtf[i] = byte(i)
	}
	zrun := 0
	flushZ := func() {
		for zrun > 0 {
			if zrun&1 != 0 {
				syms = append(syms, 0) // RUNA
				zrun = (zrun - 1) / 2
			} else {
				syms = append(syms, 1) // RUNB
				zrun = (zrun - 2) / 2
			}
		}
	}
	for _, c := range tr {
		s := unseqToSeq[c]
		if mtf[0] == s {
			zrun++
			continue
		}
		flushZ()
		j := 1
		prev := mtf[0]
		for mtf[j] != s {
			prev, mtf[j] = mtf[j], prev
			j++
		}
		mtf[j] = prev
		mtf[0] = s
		syms = append(syms, uint16(j+1))
	}
	flushZ()
	syms = append(syms, eob)

	var bw bitWriter
	bw.out = make([]byte, 0, n/2+1024)
	bw.write(0x314159, 24)
	bw.write(0x265359, 24)
	bw.write(b.crc, 32)
	bw.write(0, 1) // not randomized
	bw.write(uint32(orig), 24)
	var used16 uint32
	for i := 0; i < 16; i++ {
		for j := 0; j < 16; j++ {
			if inUse[i*16+j] {
				used16 |= 1 << (15 - i)
				break
			}
		}
	}
	bw.write(used16, 16)
	for i := 0; i < 16; i++ {
		if used16&(1<<(15-i)) == 0 {
			continue
		}
		var m uint32
		for j := 0; j < 16; j++ {
			if inUse[i*16+j] {
				m |= 1 << (15 - j)
			}
		}
		bw.write(m, 16)
	}
	huffman(&bw, syms, alpha)
	b.out, b.bits = bw.out, len(bw.out)*8+int(bw.nbits)
	if bw.nbits > 0 {
		b.out = append(b.out, byte(bw.acc<<(8-bw.nbits)))
	}
	b.data = nil
}

// bwt returns the Burrows-Wheeler transform of block (sorting its cyclic
// rotations, as bzip2 does) and the row of the original string.
func bwt(block []byte, out []byte) int {
	n := len(block)
	s := make([]int32, 2*n+1)
	for i, c := range block {
		s[i] = int32(c) + 1
		s[n+i] = int32(c) + 1
	}
	sa := make([]int32, 2*n+1)
	sais.Sort(s, sa, 257)
	k, orig := 0, 0
	for _, p := range sa {
		if int(p) >= n {
			continue
		}
		if p == 0 {
			orig = k
			out[k] = block[n-1]
		} else {
			out[k] = block[p-1]
		}
		k++
	}
	return orig
}
