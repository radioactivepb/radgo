package lz4

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radlib-go/v2/hash/xxhash"
)

const (
	frameMagic     = 0x184D2204
	legacyMagic    = 0x184C2102
	skippableMask  = 0xFFFFFFF0
	skippableMagic = 0x184D2A50
	legacyBlock    = 8 << 20
)

var (
	errChecksum = errors.New("lz4: checksum mismatch")
	errDict     = errors.New("lz4: frame needs a dictionary")
)

// blockSizes maps the BD byte's block maximum size field (4 to 7).
var blockSizes = [8]int{4: 64 << 10, 5: 256 << 10, 6: 1 << 20, 7: 4 << 20}

// Reader decompresses a sequence of LZ4 frames (modern, legacy and
// skippable) from an io.Reader.
type Reader struct {
	r       *bufio.Reader
	buf     []byte // history (up to 64 KiB) followed by decoded block
	rd, end int    // unread output is buf[rd:end]
	cbuf    []byte
	err     error

	inFrame   bool
	legacy    bool
	linked    bool
	blockSum  bool
	contSum   bool
	blockMax  int
	contSize  int64
	hasSize   bool
	produced  int64
	digest    *xxhash.Digest32
	anyFrames bool
}

// NewReader returns a reader that decompresses LZ4 frames from r.
func NewReader(r io.Reader) *Reader {
	z := &Reader{digest: xxhash.New32(0)}
	z.Reset(r)
	return z
}

// Reset makes the reader read from r, keeping its buffers.
func (z *Reader) Reset(r io.Reader) {
	br, ok := r.(*bufio.Reader)
	if !ok {
		br = bufio.NewReaderSize(r, 64<<10)
	}
	*z = Reader{r: br, buf: z.buf, cbuf: z.cbuf, digest: z.digest}
}

// Decode decompresses all frames in src.
func Decode(src []byte) ([]byte, error) {
	z := NewReader(bytes.NewReader(src))
	var out bytes.Buffer
	_, err := z.WriteTo(&out)
	return out.Bytes(), err
}

// Read implements io.Reader.
func (z *Reader) Read(p []byte) (int, error) {
	for z.rd == z.end {
		if z.err != nil {
			return 0, z.err
		}
		z.err = z.next()
	}
	n := copy(p, z.buf[z.rd:z.end])
	z.rd += n
	return n, nil
}

// WriteTo implements io.WriterTo.
func (z *Reader) WriteTo(w io.Writer) (int64, error) {
	var total int64
	for {
		for z.rd == z.end {
			if z.err != nil {
				if z.err == io.EOF {
					return total, nil
				}
				return total, z.err
			}
			z.err = z.next()
		}
		n, err := w.Write(z.buf[z.rd:z.end])
		total += int64(n)
		z.rd += n
		if err != nil {
			return total, err
		}
	}
}

func (z *Reader) u32() (uint32, error) {
	b, err := z.r.Peek(4)
	if err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return 0, err
	}
	z.r.Discard(4)
	return binary.LittleEndian.Uint32(b), nil
}

// next decodes the next block, handling frame boundaries.
func (z *Reader) next() error {
	if !z.inFrame {
		if err := z.frameHeader(); err != nil {
			return err
		}
		return nil
	}
	if z.legacy {
		return z.legacyBlock()
	}
	size, err := z.u32()
	if err != nil {
		return err
	}
	if size == 0 {
		return z.frameEnd()
	}
	raw := size&(1<<31) != 0
	size &^= 1 << 31
	if int(size) > z.blockMax {
		return ErrCorrupt
	}
	if cap(z.cbuf) < int(size) {
		z.cbuf = make([]byte, size)
	}
	cb := z.cbuf[:size]
	if _, err := io.ReadFull(z.r, cb); err != nil {
		return unexpected(err)
	}
	if z.blockSum {
		sum, err := z.u32()
		if err != nil {
			return err
		}
		if xxhash.Sum32(cb, 0) != sum {
			return errChecksum
		}
	}
	start := z.slide()
	var end int
	if raw {
		end = start + copy(z.buf[start:start+z.blockMax], cb)
	} else {
		end, err = decodeBlock(z.buf[:start+z.blockMax], start, cb)
		if err != nil {
			if err == ErrShortBuffer {
				err = ErrCorrupt
			}
			return err
		}
	}
	return z.emitted(start, end)
}

// slide keeps up to 64 KiB of history for linked blocks and returns where
// the next block's output starts.
func (z *Reader) slide() int {
	need := 64<<10 + z.blockMax
	if len(z.buf) < need {
		nb := make([]byte, need)
		copy(nb, z.buf[:z.end])
		z.buf = nb
	}
	if !z.linked {
		z.rd, z.end = 0, 0
		return 0
	}
	keep := min(z.end, 64<<10)
	copy(z.buf, z.buf[z.end-keep:z.end])
	z.rd, z.end = keep, keep
	return keep
}

func (z *Reader) emitted(start, end int) error {
	out := z.buf[start:end]
	z.produced += int64(len(out))
	if z.hasSize && z.produced > z.contSize {
		return ErrCorrupt
	}
	if z.contSum {
		z.digest.Write(out)
	}
	z.rd, z.end = start, end
	return nil
}

func (z *Reader) frameEnd() error {
	z.inFrame = false
	if z.contSum {
		sum, err := z.u32()
		if err != nil {
			return err
		}
		if z.digest.Sum32() != sum {
			return errChecksum
		}
	}
	if z.hasSize && z.produced != z.contSize {
		return ErrCorrupt
	}
	return nil
}

func (z *Reader) frameHeader() error {
	for {
		if _, err := z.r.Peek(1); err == io.EOF && z.anyFrames {
			return io.EOF
		}
		magic, err := z.u32()
		if err != nil {
			return err
		}
		switch {
		case magic == frameMagic:
			z.anyFrames = true
			return z.modernHeader()
		case magic == legacyMagic:
			z.anyFrames = true
			z.inFrame, z.legacy, z.linked = true, true, false
			z.blockMax = legacyBlock
			z.hasSize, z.contSum, z.blockSum = false, false, false
			return nil
		case magic&skippableMask == skippableMagic:
			z.anyFrames = true
			n, err := z.u32()
			if err != nil {
				return err
			}
			// CopyN, not Discard(int(n)): on 32-bit platforms a size of
			// 2 GiB or more would be a negative int.
			if _, err := io.CopyN(io.Discard, z.r, int64(n)); err != nil {
				return unexpected(err)
			}
		default:
			return fmt.Errorf("lz4: unknown frame magic %#08x", magic)
		}
	}
}

func (z *Reader) modernHeader() error {
	hdr, err := z.r.Peek(2)
	if err != nil {
		return unexpected(err)
	}
	flg, bd := hdr[0], hdr[1]
	if flg>>6 != 1 || flg&2 != 0 || bd&0x8F != 0 {
		return ErrCorrupt
	}
	n := 2
	if flg&8 != 0 {
		n += 8
	}
	if flg&1 != 0 {
		n += 4
	}
	desc, err := z.r.Peek(n + 1)
	if err != nil {
		return unexpected(err)
	}
	if byte(xxhash.Sum32(desc[:n], 0)>>8) != desc[n] {
		return errChecksum
	}
	if flg&1 != 0 {
		return errDict
	}
	z.blockMax = blockSizes[bd>>4&7]
	if z.blockMax == 0 {
		return ErrCorrupt
	}
	z.linked = flg&0x20 == 0
	z.blockSum = flg&0x10 != 0
	z.contSum = flg&4 != 0
	z.hasSize = flg&8 != 0
	if z.hasSize {
		z.contSize = int64(binary.LittleEndian.Uint64(desc[2:]))
	}
	z.r.Discard(n + 1)
	z.inFrame, z.legacy = true, false
	z.produced = 0
	z.digest.Reset()
	z.rd, z.end = 0, 0
	return nil
}

// legacyBlock reads one block of a legacy frame. The frame ends at EOF or
// where a block size is really the magic number of the next frame.
func (z *Reader) legacyBlock() error {
	b, err := z.r.Peek(4)
	if err == io.EOF && len(b) == 0 {
		return io.EOF
	}
	if err != nil {
		return unexpected(err)
	}
	size := binary.LittleEndian.Uint32(b)
	if size > uint32(CompressBlockBound(legacyBlock)) {
		z.inFrame = false
		return nil
	}
	z.r.Discard(4)
	if cap(z.cbuf) < int(size) {
		z.cbuf = make([]byte, size)
	}
	cb := z.cbuf[:size]
	if _, err := io.ReadFull(z.r, cb); err != nil {
		return unexpected(err)
	}
	start := z.slide()
	end, err := decodeBlock(z.buf[:start+z.blockMax], start, cb)
	if err != nil {
		if err == ErrShortBuffer {
			err = ErrCorrupt
		}
		return err
	}
	return z.emitted(start, end)
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// WriterOptions configure a Writer. The zero value gives level 0 (fast),
// 4 MiB blocks and a content checksum, like the lz4 command's defaults.
type WriterOptions struct {
	Level         int   // 0 or 1: fast; 2 to 12: hash chains (LZ4HC), slower and smaller
	BlockSize     int   // 64<<10, 256<<10, 1<<20 or 4<<20; 0 means 4<<20
	BlockChecksum bool  // add an XXH32 of each compressed block
	NoChecksum    bool  // omit the XXH32 of the content
	ContentSize   int64 // if > 0, record the content size in the header; Close fails if it differs
	LinkedBlocks  bool  // let blocks refer to the previous 64 KiB (smaller output, decodes only in order)
}

// Writer compresses data into an LZ4 frame.
type Writer struct {
	w       io.Writer
	opt     WriterOptions
	bd      byte
	buf     []byte // history (linked) + pending block
	hist    int    // history bytes at the start of buf
	out     []byte
	c       Compressor
	digest  *xxhash.Digest32
	written int64
	header  bool
	err     error
}

// NewWriter returns a Writer that writes one LZ4 frame to w. opt may be nil.
func NewWriter(w io.Writer, opt *WriterOptions) (*Writer, error) {
	z := &Writer{w: w, digest: xxhash.New32(0)}
	if opt != nil {
		z.opt = *opt
	}
	if z.opt.BlockSize == 0 {
		z.opt.BlockSize = 4 << 20
	}
	for i, s := range blockSizes {
		if s == z.opt.BlockSize {
			z.bd = byte(i) << 4
		}
	}
	if z.bd == 0 {
		return nil, errors.New("lz4: invalid block size")
	}
	if z.opt.Level < 0 || z.opt.Level > 12 {
		return nil, errors.New("lz4: level must be 0 to 12")
	}
	return z, nil
}

// Encode compresses src into a complete LZ4 frame.
func Encode(src []byte, opt *WriterOptions) ([]byte, error) {
	var o WriterOptions
	if opt != nil {
		o = *opt
	}
	if o.ContentSize == 0 {
		o.ContentSize = int64(len(src))
	}
	if o.BlockSize == 0 {
		// Smallest block size that holds src, to keep memory down.
		o.BlockSize = 4 << 20
		for _, s := range []int{64 << 10, 256 << 10, 1 << 20} {
			if len(src) <= s {
				o.BlockSize = s
				break
			}
		}
	}
	var buf bytes.Buffer
	buf.Grow(CompressBlockBound(len(src)) + 32)
	w, err := NewWriter(&buf, &o)
	if err != nil {
		return nil, err
	}
	w.Write(src)
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (z *Writer) writeHeader() error {
	z.header = true
	flg := byte(0x40)
	if !z.opt.LinkedBlocks {
		flg |= 0x20
	}
	if z.opt.BlockChecksum {
		flg |= 0x10
	}
	if z.opt.ContentSize > 0 {
		flg |= 8
	}
	if !z.opt.NoChecksum {
		flg |= 4
	}
	h := binary.LittleEndian.AppendUint32(nil, frameMagic)
	h = append(h, flg, z.bd)
	if z.opt.ContentSize > 0 {
		h = binary.LittleEndian.AppendUint64(h, uint64(z.opt.ContentSize))
	}
	h = append(h, byte(xxhash.Sum32(h[4:], 0)>>8))
	_, err := z.w.Write(h)
	return err
}

// Write implements io.Writer.
func (z *Writer) Write(p []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	if !z.header {
		if z.err = z.writeHeader(); z.err != nil {
			return 0, z.err
		}
	}
	if z.buf == nil {
		h := 0
		if z.opt.LinkedBlocks {
			h = 64 << 10
		}
		z.buf = make([]byte, 0, h+z.opt.BlockSize)
	}
	n := 0
	for len(p) > 0 {
		room := z.hist + z.opt.BlockSize - len(z.buf)
		c := min(room, len(p))
		z.buf = append(z.buf, p[:c]...)
		p = p[c:]
		n += c
		if len(z.buf) == z.hist+z.opt.BlockSize {
			if z.err = z.flushBlock(); z.err != nil {
				return n, z.err
			}
		}
	}
	return n, nil
}

func (z *Writer) flushBlock() error {
	data := z.buf[z.hist:]
	if len(data) == 0 {
		return nil
	}
	z.written += int64(len(data))
	if !z.opt.NoChecksum {
		z.digest.Write(data)
	}
	var comp []byte
	if z.opt.LinkedBlocks && z.hist > 0 {
		comp = z.c.compressWithHistory(z.out[:0], z.buf, z.hist, z.opt.Level)
	} else {
		comp = z.c.CompressBlock(z.out[:0], data, z.opt.Level)
	}
	z.out = comp
	var hdr [4]byte
	block := comp
	if len(comp) >= len(data) {
		block = data
		binary.LittleEndian.PutUint32(hdr[:], uint32(len(data))|1<<31)
	} else {
		binary.LittleEndian.PutUint32(hdr[:], uint32(len(comp)))
	}
	if _, err := z.w.Write(hdr[:]); err != nil {
		return err
	}
	if _, err := z.w.Write(block); err != nil {
		return err
	}
	if z.opt.BlockChecksum {
		if _, err := z.w.Write(binary.LittleEndian.AppendUint32(nil, xxhash.Sum32(block, 0))); err != nil {
			return err
		}
	}
	if z.opt.LinkedBlocks {
		keep := min(len(z.buf), 64<<10)
		copy(z.buf[:keep], z.buf[len(z.buf)-keep:])
		z.buf = z.buf[:keep]
		z.hist = keep
	} else {
		z.buf = z.buf[:0]
	}
	return nil
}

// Flush compresses and writes any buffered data as a block. It shortens
// the block, so calling it often costs compression ratio.
func (z *Writer) Flush() error {
	if z.err != nil {
		return z.err
	}
	if !z.header {
		if z.err = z.writeHeader(); z.err != nil {
			return z.err
		}
	}
	z.err = z.flushBlock()
	return z.err
}

// Close flushes buffered data and writes the end of the frame. It does not
// close the underlying writer.
func (z *Writer) Close() error {
	if z.err == errClosed {
		return nil
	}
	if err := z.Flush(); err != nil {
		return err
	}
	if z.opt.ContentSize > 0 && z.written != z.opt.ContentSize {
		z.err = errors.New("lz4: wrote a different amount than ContentSize")
		return z.err
	}
	end := []byte{0, 0, 0, 0}
	if !z.opt.NoChecksum {
		end = binary.LittleEndian.AppendUint32(end, z.digest.Sum32())
	}
	if _, err := z.w.Write(end); err != nil {
		z.err = err
		return err
	}
	z.err = errClosed
	return nil
}

var errClosed = errors.New("lz4: writer is closed")

// Reset discards the writer's state and makes it write a new frame to w
// with the same options.
func (z *Writer) Reset(w io.Writer) {
	z.w = w
	z.buf = z.buf[:0]
	z.hist = 0
	z.digest.Reset()
	z.written = 0
	z.header = false
	z.err = nil
}
