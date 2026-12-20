package xz

import (
	"encoding/binary"
	"errors"
	"hash"
	"hash/crc32"
	"io"

	"git.radon.win/radon/radlib-go/v2/compress/bcj"
	"git.radon.win/radon/radlib-go/v2/compress/lzma"
	"git.radon.win/radon/radlib-go/v2/internal/lzmaopt"
)

// WriterOptions configure a Writer. The zero value gives level 6 with a
// CRC64 check in one block, like the xz command's defaults.
type WriterOptions struct {
	Level    int    // 1 (fastest) to 9; 0 means 6
	DictSize uint32 // overrides the level's dictionary size if non-zero
	Check    Check  // CheckCRC64 if zero; use CheckNone explicitly via NoCheck
	NoCheck  bool   // write no integrity check
	// BlockSize, if positive, starts a new block every BlockSize bytes of
	// input, so that the file can be decompressed in parallel or seeked.
	BlockSize int64
	// BCJ, if non-zero, applies a branch filter for executables of that
	// architecture before compression.
	BCJ bcj.Kind
	// Delta, if 1 to 256, applies the delta filter with that distance.
	Delta int
}

// Writer compresses data into an .xz stream.
type Writer struct {
	w     io.Writer
	opt   WriterOptions
	lopt  lzma.WriterOptions
	chk   Check
	cw    *countWriter
	lz    *lzma.Writer
	fw    io.WriteCloser // filter in front of lz, or nil
	delta *bcj.Delta
	tmp   []byte
	sum   hash.Hash
	recs  []record
	hdr   int64
	unc   int64
	start int64
	err   error
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

var errClosed = errors.New("xz: writer is closed")

// NewWriter writes the stream header to w and returns a Writer. Invalid
// options, such as a Level out of range or a DictSize over 1 GiB (over
// 32 MiB on 32-bit platforms), fail here, before anything is written or
// an encoder is allocated.
func NewWriter(w io.Writer, opt *WriterOptions) (*Writer, error) {
	z := &Writer{cw: &countWriter{w: w}}
	if opt != nil {
		z.opt = *opt
	}
	z.chk = z.opt.Check
	if z.chk == 0 {
		z.chk = CheckCRC64
	}
	if z.opt.NoCheck {
		z.chk = CheckNone
	}
	if z.chk != CheckNone && newCheck(z.chk) == nil {
		return nil, errors.New("xz: unsupported check type")
	}
	if z.opt.Delta != 0 && (z.opt.Delta < 1 || z.opt.Delta > 256) {
		return nil, errors.New("xz: delta distance must be 1 to 256")
	}
	if z.opt.BCJ != 0 {
		if _, err := bcj.New(z.opt.BCJ, 0, true); err != nil {
			return nil, err
		}
	}
	z.lopt = lzma.WriterOptions{Level: z.opt.Level, DictSize: z.opt.DictSize}
	// Check the LZMA2 options now, without building an encoder, rather
	// than at the first Write (#197).
	if _, err := lzmaopt.Resolve(lzmaopt.Options{Level: z.lopt.Level, DictSize: z.lopt.DictSize, LZMA2: true}); err != nil {
		return nil, err
	}
	h := append([]byte{}, headerMagic...)
	h = append(h, 0, byte(z.chk))
	h = binary.LittleEndian.AppendUint32(h, crc32.ChecksumIEEE(h[6:8]))
	if _, err := z.cw.Write(h); err != nil {
		return nil, err
	}
	return z, nil
}

func appendVLI(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func (z *Writer) startBlock() error {
	lz, err := lzma.NewWriter2(z.cw, &z.lopt)
	if err != nil {
		return err
	}
	z.lz = lz
	nf := 1
	var filters []byte
	if z.opt.Delta != 0 {
		nf++
		filters = append(filters, filterDelta, 1, byte(z.opt.Delta-1))
		z.delta, _ = bcj.NewDelta(z.opt.Delta)
	}
	if z.opt.BCJ != 0 {
		nf++
		filters = append(filters, byte(z.opt.BCJ), 0)
		z.fw, _ = bcj.NewWriter(lz, z.opt.BCJ, 0)
	}
	filters = append(filters, filterLZMA2, 1, lzma.DictSize2Byte(lz.Props().DictSize))
	h := []byte{0, byte(nf - 1)}
	h = append(h, filters...)
	for (len(h)+4)%4 != 0 {
		h = append(h, 0)
	}
	h[0] = byte((len(h)+4)/4 - 1)
	h = binary.LittleEndian.AppendUint32(h, crc32.ChecksumIEEE(h))
	if _, err := z.cw.Write(h); err != nil {
		return err
	}
	z.hdr = int64(len(h))
	z.start = z.cw.n
	z.unc = 0
	z.sum = newCheck(z.chk)
	return nil
}

func (z *Writer) endBlock() error {
	if z.fw != nil {
		if err := z.fw.Close(); err != nil {
			return err
		}
		z.fw = nil
	}
	if err := z.lz.Close(); err != nil {
		return err
	}
	z.lz = nil
	comp := z.cw.n - z.start
	tail := make([]byte, (4-comp%4)%4)
	if z.sum != nil {
		tail = append(tail, checkBytes(z.chk, z.sum)...)
	}
	if _, err := z.cw.Write(tail); err != nil {
		return err
	}
	z.recs = append(z.recs, record{z.hdr + comp + int64(checkSize(z.chk)), z.unc})
	return nil
}

// Write implements io.Writer.
func (z *Writer) Write(p []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	n := 0
	for len(p) > 0 {
		if z.lz == nil {
			if z.err = z.startBlock(); z.err != nil {
				return n, z.err
			}
		}
		c := len(p)
		if z.opt.BlockSize > 0 {
			c = int(min(int64(c), z.opt.BlockSize-z.unc))
		}
		chunk := p[:c]
		if z.sum != nil {
			z.sum.Write(chunk)
		}
		if z.delta != nil {
			z.tmp = append(z.tmp[:0], chunk...)
			z.delta.Encode(z.tmp)
			chunk = z.tmp
		}
		var err error
		if z.fw != nil {
			_, err = z.fw.Write(chunk)
		} else {
			_, err = z.lz.Write(chunk)
		}
		if err != nil {
			z.err = err
			return n, err
		}
		z.unc += int64(c)
		n += c
		p = p[c:]
		if z.opt.BlockSize > 0 && z.unc == z.opt.BlockSize {
			if z.err = z.endBlock(); z.err != nil {
				return n, z.err
			}
		}
	}
	return n, nil
}

// Close finishes the stream: the last block, the index and the footer. It
// does not close the underlying writer.
func (z *Writer) Close() error {
	if z.err == errClosed {
		return nil
	}
	if z.err != nil {
		return z.err
	}
	if z.lz != nil {
		if z.err = z.endBlock(); z.err != nil {
			return z.err
		}
	}
	idx := []byte{0}
	idx = appendVLI(idx, uint64(len(z.recs)))
	for _, r := range z.recs {
		idx = appendVLI(idx, uint64(r.unpadded))
		idx = appendVLI(idx, uint64(r.uncompressed))
	}
	for len(idx)%4 != 0 {
		idx = append(idx, 0)
	}
	idx = binary.LittleEndian.AppendUint32(idx, crc32.ChecksumIEEE(idx))
	f := make([]byte, 4, 12)
	f = binary.LittleEndian.AppendUint32(f, uint32(len(idx)/4-1))
	f = append(f, 0, byte(z.chk))
	binary.LittleEndian.PutUint32(f, crc32.ChecksumIEEE(f[4:10]))
	f = append(f, footerMagic...)
	if _, err := z.cw.Write(append(idx, f...)); err != nil {
		z.err = err
		return err
	}
	z.err = errClosed
	return nil
}

// Encode compresses src into a complete .xz file.
func Encode(src []byte, opt *WriterOptions) ([]byte, error) {
	var buf bytesBuffer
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

type bytesBuffer struct{ b []byte }

func (b *bytesBuffer) Write(p []byte) (int, error) {
	b.b = append(b.b, p...)
	return len(p), nil
}
