package lzma

import (
	"encoding/binary"
	"errors"
	"io"
	"math/bits"
	"strconv"
)

// maxDict32 is the largest dictionary the encoder accepts on 32-bit
// platforms. The encoder needs about 9 times the dictionary size, so 32 MiB
// is about 300 MiB, which still fits the 2 GiB address space of windows/386
// with room to spare; 64 MiB (level 9) needs about 580 MiB in a single
// 512 MiB block, which can fail with "out of memory" (#186).
const maxDict32 = 32 << 20

// WriterOptions configure the encoders. The zero value means level 6.
type WriterOptions struct {
	// Level trades speed for size, 1 (fastest) to 9; 0 means 6. It sets
	// the dictionary size (1 MiB at level 1, 8 MiB at 6, 64 MiB at 9) and
	// how hard the match finder searches.
	Level int
	// DictSize overrides the level's dictionary size if non-zero. Sizes
	// under 4 KiB are raised to 4 KiB; over 1 GiB is an error. The
	// encoder needs about 9 times this much memory, plus up to about
	// 5 MiB of hash tables and buffers (10 to 12 times in all for the 1
	// to 4 MiB dictionaries of levels 1 to 4). On 32-bit platforms the
	// level's dictionary is limited to 32 MiB (level 9 uses 32 MiB there
	// instead of 64 MiB) and an explicit DictSize over 32 MiB is an error
	// rather than an out-of-memory crash.
	DictSize uint32
	// LC, LP and PB override the literal context bits (default 3), literal
	// position bits (0) and position bits (2) when SetLCLPPB is true. For
	// LZMA2, LC+LP must not exceed 4.
	LC, LP, PB int
	SetLCLPPB  bool
	// Size is the uncompressed size to record in a .lzma header, or -1
	// (the default when zero) for unknown, in which case the stream ends
	// with an end marker. Only NewWriter uses it.
	Size int64
}

func (o *WriterOptions) resolve() (Props, levelParams, error) {
	var opt WriterOptions
	if o != nil {
		opt = *o
	}
	lvl := opt.Level
	if lvl == 0 {
		lvl = 6
	}
	if lvl < 1 || lvl > 9 {
		return Props{}, levelParams{}, errors.New("lzma: level must be 1 to 9")
	}
	lp := levels[lvl]
	p := Props{LC: 3, LP: 0, PB: 2, DictSize: lp.dict}
	if opt.SetLCLPPB {
		p.LC, p.LP, p.PB = opt.LC, opt.LP, opt.PB
	}
	if strconv.IntSize == 32 && p.DictSize > maxDict32 {
		p.DictSize = maxDict32
	}
	if opt.DictSize != 0 {
		p.DictSize = opt.DictSize
		if strconv.IntSize == 32 && p.DictSize > maxDict32 {
			return Props{}, levelParams{}, errors.New("lzma: dictionary larger than 32 MiB on a 32-bit platform")
		}
	}
	if p.DictSize < 4096 {
		p.DictSize = 4096
	}
	if p.DictSize > 1<<30 {
		return Props{}, levelParams{}, errors.New("lzma: dictionary larger than 1 GiB")
	}
	if !p.valid() {
		return Props{}, levelParams{}, ErrProps
	}
	return p, lp, nil
}

// Writer compresses to LZMA or LZMA2.
type Writer struct {
	w     io.Writer
	e     encoder
	lzma2 bool
	eos   bool  // LZMA1: write an end marker
	size  int64 // LZMA1: declared size, -1 if unknown
	total int64
	err   error

	chunkStart     int
	needDictReset  bool
	needProps      bool
	needStateReset bool
	hdr            []byte
}

var errClosed = errors.New("lzma: writer is closed")

func newWriter(w io.Writer, o *WriterOptions, lzma2 bool) (*Writer, error) {
	p, lp, err := o.resolve()
	if err != nil {
		return nil, err
	}
	if lzma2 && p.LC+p.LP > 4 {
		return nil, ErrProps
	}
	z := &Writer{w: w, lzma2: lzma2, size: -1}
	hashBits := uint(bits.Len32(p.DictSize)) - 1
	hashBits = max(16, min(20, hashBits))
	z.e.init(p, lp, hashBits)
	bufSize := int(p.DictSize)
	if lzma2 && bufSize < 2<<20+lookahead {
		bufSize = 2<<20 + lookahead
	}
	bufSize += 1 << 20
	z.e.buf = make([]byte, 0, bufSize)
	z.needDictReset, z.needProps = true, true
	return z, nil
}

// NewWriter returns a Writer for the legacy .lzma format. Unless
// opt.Size gives the exact size, the stream ends with an end marker.
func NewWriter(w io.Writer, opt *WriterOptions) (*Writer, error) {
	z, err := newWriter(w, opt, false)
	if err != nil {
		return nil, err
	}
	if opt != nil && opt.Size > 0 {
		z.size = opt.Size
	}
	z.eos = z.size < 0
	var h [13]byte
	h[0] = z.e.props.byte()
	binary.LittleEndian.PutUint32(h[1:], z.e.props.DictSize)
	binary.LittleEndian.PutUint64(h[5:], uint64(z.size))
	if _, err := w.Write(h[:]); err != nil {
		return nil, err
	}
	return z, nil
}

// NewRawWriter returns a Writer for a raw LZMA stream with no header, as
// used by 7z and ZIP. If eos, the stream ends with an end marker.
// Props returns the properties to record in the container.
func NewRawWriter(w io.Writer, opt *WriterOptions, eos bool) (*Writer, error) {
	z, err := newWriter(w, opt, false)
	if err != nil {
		return nil, err
	}
	z.eos = eos
	return z, nil
}

// NewWriter2 returns a Writer for a raw LZMA2 stream, as used inside xz and
// 7z. DictSize2Byte gives the matching one-byte dictionary property.
func NewWriter2(w io.Writer, opt *WriterOptions) (*Writer, error) {
	return newWriter(w, opt, true)
}

// Props returns the encoder's properties.
func (z *Writer) Props() Props { return z.e.props }

// DictSize2Byte returns the smallest LZMA2 dictionary property byte whose
// size is at least d.
func DictSize2Byte(d uint32) byte {
	for b := byte(0); b < 40; b++ {
		if s, _ := DictSize2(b); s >= d {
			return b
		}
	}
	return 40
}

// Write implements io.Writer.
func (z *Writer) Write(p []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	n := 0
	for len(p) > 0 {
		e := &z.e
		if len(e.buf) == cap(e.buf) {
			if z.err = z.encode(false); z.err != nil {
				return n, z.err
			}
			z.slide()
		}
		c := min(cap(e.buf)-len(e.buf), len(p))
		e.buf = append(e.buf, p[:c]...)
		e.end = len(e.buf)
		p = p[c:]
		n += c
		z.total += int64(c)
	}
	if z.size >= 0 && z.total > z.size {
		z.err = errors.New("lzma: more data than the declared size")
		return n, z.err
	}
	return n, nil
}

// slide drops history that no match can reach any more.
func (z *Writer) slide() {
	e := &z.e
	k := e.pos - e.dictSize
	if z.lzma2 && z.chunkStart < k {
		k = z.chunkStart
	}
	if k <= 0 {
		return
	}
	n := copy(e.buf, e.buf[k:])
	e.buf = e.buf[:n]
	e.end = n
	e.base += uint32(k)
	e.pos -= k
	e.start -= k
	e.inserted -= k
	if e.nextPos >= 0 {
		e.nextPos -= k
	}
	z.chunkStart -= k
}

// encode encodes buffered input, all of it if final, else all but the
// lookahead the match finder needs.
func (z *Writer) encode(final bool) error {
	e := &z.e
	limit := e.end
	if !final {
		limit -= lookahead
	}
	for e.pos < limit {
		if z.lzma2 && (e.pos-z.chunkStart+matchMaxLen > 1<<21 || e.rc.pending()+64 > 1<<16) {
			if err := z.endChunk(); err != nil {
				return err
			}
		}
		e.next()
		if !z.lzma2 && len(e.rc.out) >= 64<<10 {
			if _, err := z.w.Write(e.rc.out); err != nil {
				return err
			}
			e.rc.out = e.rc.out[:0]
		}
	}
	return nil
}

func (z *Writer) endChunk() error {
	e := &z.e
	unpacked := e.pos - z.chunkStart
	if unpacked == 0 {
		return nil
	}
	e.rc.flush()
	packed := len(e.rc.out)
	h := z.hdr[:0]
	if packed >= unpacked || packed > 1<<16 {
		data := e.buf[z.chunkStart:e.pos]
		for len(data) > 0 {
			n := min(len(data), 1<<16)
			ctrl := byte(2)
			if z.needDictReset {
				ctrl = 1
				z.needDictReset = false
				z.needProps = true
			}
			h = append(h[:0], ctrl, byte((n-1)>>8), byte(n-1))
			if _, err := z.w.Write(h); err != nil {
				return err
			}
			if _, err := z.w.Write(data[:n]); err != nil {
				return err
			}
			data = data[n:]
		}
		e.resetState()
		z.needStateReset = true
	} else {
		ctrl := byte(0x80)
		switch {
		case z.needDictReset:
			ctrl = 0xE0
		case z.needProps:
			ctrl = 0xC0
		case z.needStateReset:
			ctrl = 0xA0
		}
		u, p := unpacked-1, packed-1
		h = append(h, ctrl|byte(u>>16), byte(u>>8), byte(u), byte(p>>8), byte(p))
		if ctrl >= 0xC0 {
			h = append(h, e.props.byte())
		}
		if _, err := z.w.Write(h); err != nil {
			return err
		}
		if _, err := z.w.Write(e.rc.out); err != nil {
			return err
		}
		z.needDictReset, z.needProps, z.needStateReset = false, false, false
	}
	z.hdr = h
	e.rc.reset()
	z.chunkStart = e.pos
	return nil
}

// Close finishes the stream. It does not close the underlying writer.
func (z *Writer) Close() error {
	if z.err == errClosed {
		return nil
	}
	if z.err != nil {
		return z.err
	}
	if z.size >= 0 && z.total != z.size {
		z.err = errors.New("lzma: less data than the declared size")
		return z.err
	}
	e := &z.e
	if err := z.encode(true); err != nil {
		z.err = err
		return err
	}
	if z.lzma2 {
		if err := z.endChunk(); err != nil {
			z.err = err
			return err
		}
		if _, err := z.w.Write([]byte{0}); err != nil {
			z.err = err
			return err
		}
	} else {
		if z.eos {
			e.endMarker(e.pos)
		}
		e.rc.flush()
		if _, err := z.w.Write(e.rc.out); err != nil {
			z.err = err
			return err
		}
	}
	z.err = errClosed
	return nil
}
