package lzma

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// DefaultMaxDictSize is the largest dictionary a reader accepts by
// default: 128 MiB, the default window limit of compress/zstd. xz -9 and
// the presets of the encoders here use at most 64 MiB.
const DefaultMaxDictSize = 128 << 20

// ErrDictTooLarge reports a stream that needs a larger dictionary than
// the reader accepts: [DefaultMaxDictSize], or
// [ReaderOptions.MaxDictSize] when set. The stream is refused from its
// header, before anything is allocated for the dictionary.
var ErrDictTooLarge = errors.New("lzma: dictionary size too large")

// ReaderOptions holds the limits of a reader made by NewReaderOptions,
// NewRawReaderOptions or NewReader2Options. The zero value (and a nil
// *ReaderOptions) gives the defaults, as NewReader, NewRawReader and
// NewReader2 do. The reader reads the options once, when it is made.
type ReaderOptions struct {
	// MaxDictSize is the largest dictionary, in bytes, a stream may
	// need. The limit is inclusive. The reader keeps its output in a
	// buffer that grows to the dictionary size as data is produced,
	// however fast the caller reads, so without a limit a stream of a
	// few hundred kilobytes that declares a 4 GiB dictionary makes the
	// reader hold 2 GiB. A stream that needs more fails with an error
	// wrapping ErrDictTooLarge before any of it is decoded.
	//
	// What a stream needs is the dictionary size it declares, or its
	// uncompressed size where that is known and smaller (a .lzma header
	// with a size, NewRawReader with size >= 0): matches cannot reach
	// further back than the output is long.
	//
	// Zero means DefaultMaxDictSize (128 MiB); a negative value means no
	// limit other than the format's (4 GiB; the reader holds at most
	// 2 GiB). The limit bounds the reader's memory, not the size of the
	// output: limit what you read (for example with io.LimitReader) as
	// well.
	MaxDictSize int64
}

func (o *ReaderOptions) maxDict() int64 {
	switch {
	case o == nil || o.MaxDictSize == 0:
		return DefaultMaxDictSize
	case o.MaxDictSize < 0:
		return math.MaxInt64
	}
	return o.MaxDictSize
}

// checkDict returns the dictionary to allocate up to for a stream that
// declares dict bytes and produces size bytes (negative if unknown), or
// an error wrapping ErrDictTooLarge if that is over the limit in o.
func (o *ReaderOptions) checkDict(dict uint32, size int64) (int, error) {
	need := int64(dict)
	if size >= 0 && size < need {
		need = size
	}
	if limit := o.maxDict(); need > limit {
		return 0, fmt.Errorf("%w: the stream needs %d bytes, more than MaxDictSize (%d)", ErrDictTooLarge, need, limit)
	}
	return int(min(need, 1<<31-1)), nil
}

// Reader decompresses LZMA or LZMA2 data.
type Reader struct {
	br  *bufio.Reader
	d   decoder
	w   window
	err error

	lzma2     bool
	remaining int64 // LZMA1: bytes still to produce, -1 if unknown

	// LZMA2 chunk state.
	dictSize      int
	chunkLeft     int64 // unpacked bytes left in the current chunk
	rawChunk      bool  // current chunk is uncompressed
	needDictReset bool
	needProps     bool
	chunk         []byte
}

func newBufReader(r io.Reader) *bufio.Reader {
	if br, ok := r.(*bufio.Reader); ok {
		return br
	}
	return bufio.NewReaderSize(r, 64<<10)
}

// NewReader returns a reader for the legacy .lzma file format: a 13-byte
// header (properties, dictionary size, uncompressed size or -1) followed by
// an LZMA stream. Streams of unknown size must end with an end marker. A
// stream that needs a dictionary over DefaultMaxDictSize fails with an
// error wrapping ErrDictTooLarge; NewReaderOptions sets another limit.
func NewReader(r io.Reader) (*Reader, error) { return NewReaderOptions(r, nil) }

// NewReaderOptions is NewReader with the limits in opt; a nil opt is the
// zero ReaderOptions.
func NewReaderOptions(r io.Reader, opt *ReaderOptions) (*Reader, error) {
	br := newBufReader(r)
	var h [13]byte
	if _, err := io.ReadFull(br, h[:]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	p, err := propsFromByte(h[0])
	if err != nil {
		return nil, err
	}
	p.DictSize = binary.LittleEndian.Uint32(h[1:])
	size := int64(binary.LittleEndian.Uint64(h[5:]))
	if size < -1 {
		return nil, ErrProps
	}
	return NewRawReaderOptions(br, p, size, opt)
}

// NewRawReader returns a reader for a raw LZMA stream, as stored in 7z
// archives and ZIP method 14. size is the uncompressed size, or -1 if the
// stream ends with an end marker instead. A stream that needs a
// dictionary over DefaultMaxDictSize fails with an error wrapping
// ErrDictTooLarge; NewRawReaderOptions sets another limit.
func NewRawReader(r io.Reader, p Props, size int64) (*Reader, error) {
	return NewRawReaderOptions(r, p, size, nil)
}

// NewRawReaderOptions is NewRawReader with the limits in opt; a nil opt
// is the zero ReaderOptions.
func NewRawReaderOptions(r io.Reader, p Props, size int64, opt *ReaderOptions) (*Reader, error) {
	if !p.valid() {
		return nil, ErrProps
	}
	dict, err := opt.checkDict(p.DictSize, size)
	if err != nil {
		return nil, err
	}
	z := &Reader{br: newBufReader(r), remaining: size}
	z.d.props = p
	z.d.resetState()
	z.w.reset(dict)
	z.d.rc.br = z.br
	if size == 0 {
		z.err = io.EOF
		return z, nil
	}
	if err := z.d.rc.init(); err != nil {
		return nil, err
	}
	return z, nil
}

// NewReader2 returns a reader for an LZMA2 stream with the given dictionary
// size (from the xz or 7z container). It has no error result, so a
// dictionary size over DefaultMaxDictSize makes every Read fail with an
// error wrapping ErrDictTooLarge; NewReader2Options reports it at once
// and sets another limit.
func NewReader2(r io.Reader, dictSize uint32) *Reader {
	z, err := NewReader2Options(r, dictSize, nil)
	if err != nil {
		return &Reader{lzma2: true, err: err}
	}
	return z
}

// NewReader2Options is NewReader2 with the limits in opt; a nil opt is
// the zero ReaderOptions. It fails, without reading r, if dictSize is
// over the limit.
func NewReader2Options(r io.Reader, dictSize uint32, opt *ReaderOptions) (*Reader, error) {
	dict, err := opt.checkDict(dictSize, -1)
	if err != nil {
		return nil, err
	}
	z := &Reader{br: newBufReader(r), lzma2: true, needDictReset: true, needProps: true}
	z.dictSize = dict
	return z, nil
}

// DictSize2 decodes the one-byte LZMA2 dictionary size property used by xz
// and 7z.
func DictSize2(b byte) (uint32, error) {
	if b > 40 {
		return 0, ErrProps
	}
	if b == 40 {
		return 0xFFFFFFFF, nil
	}
	return (2 | uint32(b)&1) << (b/2 + 11), nil
}

// Read implements io.Reader.
func (z *Reader) Read(p []byte) (int, error) {
	for z.w.read == z.w.pos {
		if z.err != nil {
			return 0, z.err
		}
		if z.lzma2 {
			z.err = z.more2()
		} else {
			z.err = z.more1()
		}
	}
	n := copy(p, z.w.buf[z.w.read:z.w.pos])
	z.w.read += n
	return n, nil
}

// WriteTo implements io.WriterTo.
func (z *Reader) WriteTo(dst io.Writer) (int64, error) {
	var total int64
	for {
		for z.w.read == z.w.pos {
			if z.err != nil {
				if z.err == io.EOF {
					return total, nil
				}
				return total, z.err
			}
			if z.lzma2 {
				z.err = z.more2()
			} else {
				z.err = z.more1()
			}
		}
		n, err := dst.Write(z.w.buf[z.w.read:z.w.pos])
		total += int64(n)
		z.w.read += n
		if err != nil {
			return total, err
		}
	}
}

func (z *Reader) more1() error {
	before := z.w.total
	err := z.d.decode(&z.w, z.remaining)
	if z.remaining > 0 {
		z.remaining -= z.w.total - before
	}
	if err != nil {
		return err
	}
	if z.remaining == 0 && z.d.pendLen == 0 {
		return io.EOF
	}
	if z.d.eos {
		if z.remaining > 0 {
			return ErrCorrupt // end marker before the declared size
		}
		// The encoder flushes 5 bytes after the end marker; the decoder has
		// read 4 of them past the marker's last bit only if normalization
		// demanded it, so nothing more to check than the final code.
		if z.d.rc.code != 0 {
			return ErrCorrupt
		}
		return io.EOF
	}
	return nil
}

func (z *Reader) more2() error {
	for {
		if z.chunkLeft > 0 {
			if z.rawChunk {
				return z.copyRaw()
			}
			before := z.w.total
			err := z.d.decode(&z.w, z.chunkLeft)
			z.chunkLeft -= z.w.total - before
			if err != nil {
				return err
			}
			if z.d.eos {
				return ErrCorrupt // LZMA2 chunks have no end markers
			}
			if z.chunkLeft == 0 {
				rc := &z.d.rc
				if rc.pos != len(rc.in) || rc.code != 0 || z.d.pendLen != 0 {
					return ErrCorrupt
				}
			}
			if z.w.total != before {
				return nil
			}
			continue
		}
		ctrl, err := z.br.ReadByte()
		if err != nil {
			return unexpected(err)
		}
		if ctrl == 0 {
			return io.EOF
		}
		if ctrl >= 0xE0 || ctrl == 1 {
			z.needProps = true
			z.needDictReset = false
			z.w.reset(z.dictSize)
		} else if z.needDictReset {
			return ErrCorrupt
		}
		var hdr [5]byte
		if ctrl < 0x80 {
			if ctrl > 2 {
				return ErrCorrupt
			}
			if _, err := io.ReadFull(z.br, hdr[:2]); err != nil {
				return unexpected(err)
			}
			z.chunkLeft = int64(binary.BigEndian.Uint16(hdr[:])) + 1
			z.rawChunk = true
			continue
		}
		z.rawChunk = false
		reset := ctrl >> 5 & 3
		n := 4
		if reset >= 2 {
			n = 5
		}
		if _, err := io.ReadFull(z.br, hdr[:n]); err != nil {
			return unexpected(err)
		}
		z.chunkLeft = int64(ctrl&0x1F)<<16 + int64(binary.BigEndian.Uint16(hdr[:])) + 1
		packed := int(binary.BigEndian.Uint16(hdr[2:])) + 1
		if reset >= 2 {
			p, err := propsFromByte(hdr[4])
			if err != nil || p.LC+p.LP > 4 {
				return ErrProps
			}
			p.DictSize = uint32(z.dictSize)
			z.d.props = p
			z.needProps = false
		} else if z.needProps {
			return ErrCorrupt
		}
		if reset >= 1 {
			z.d.resetState()
		}
		if cap(z.chunk) < packed {
			z.chunk = make([]byte, 1<<16)
		}
		z.chunk = z.chunk[:packed]
		if _, err := io.ReadFull(z.br, z.chunk); err != nil {
			return unexpected(err)
		}
		z.d.rc = rangeDecoder{in: z.chunk}
		if err := z.d.rc.init(); err != nil {
			return ErrCorrupt
		}
	}
}

func (z *Reader) copyRaw() error {
	space := z.w.space()
	n := int(min(int64(space), z.chunkLeft))
	b, err := z.br.Peek(min(n, z.br.Size()))
	if len(b) == 0 {
		return unexpected(err)
	}
	copy(z.w.buf[z.w.pos:], b)
	z.w.pos += len(b)
	z.w.total += int64(len(b))
	z.br.Discard(len(b))
	z.chunkLeft -= int64(len(b))
	return nil
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// Close implements io.Closer; it releases nothing and returns any error
// other than io.EOF.
func (z *Reader) Close() error {
	if z.err == io.EOF {
		return nil
	}
	return z.err
}
