// Package zstd implements a Zstandard encoder and decoder (RFC 8878),
// including dictionaries, the seekable format and the dictionary-compressed
// HTTP coding (dcz), using only the Go standard library.
//
// Use it to read and write .zst files and streams, to decode HTTP bodies
// sent with Content-Encoding: zstd, and to compress many small, similar
// messages well with a trained dictionary (BuildDict). Do not use it when
// interoperability with gzip-only peers matters (use compress/gzip), or
// for random access into data you also need to append to (the seekable
// format is write-once).
//
// # Quick start
//
// In memory:
//
//	c, err := zstd.Encode(data, nil) // level 3; &zstd.WriterOptions{Level: 19} for smaller
//	back, err := zstd.Decode(c)
//
// Streaming:
//
//	w, err := zstd.NewWriter(dst, &zstd.WriterOptions{Level: 3})
//	_, err = io.Copy(w, src)
//	err = w.Close() // finishes the frame
//
//	r := zstd.NewReader(src)
//	defer r.Close()
//	_, err = io.Copy(dst, r)
//
// Decoders accept frames with windows up to 128 MiB (DefaultMaxWindow),
// libzstd's default, and fail with an error matching ErrWindowTooLarge
// above that; ErrCorrupt and ErrChecksum report bad data. Readers and
// Writers are not safe for concurrent use; Encode, Decode and the other
// functions are, and Dicts may be shared.
//
// # Decoding HTTP
//
// RFC 9659 asks HTTP decoders of Content-Encoding: zstd to limit the
// window to 8 MiB. Make the reader with that limit:
//
//	r, err := zstd.NewReaderOptions(resp.Body, &zstd.ReaderOptions{MaxWindow: zstd.HTTPMaxWindow})
//	if err != nil {
//		return err // only for invalid options
//	}
//	defer r.Close()
//	body, err := io.ReadAll(io.LimitReader(r, maxBody))
//
// A response compressed with a larger window then fails with an error
// matching ErrWindowTooLarge before any large buffer is allocated. The
// limit bounds memory for history only, so still limit the output.
//
// # Dictionary-compressed HTTP (dcz)
//
// EncodeDCZ and DecodeDCZ implement the "dcz" coding of RFC 9842: a
// 40-byte header naming the dictionary by SHA-256, then a frame
// compressed against the raw dictionary, usually the previous version of
// the same resource. The encoder indexes the whole dictionary, so an
// edited copy of a dictionary of a few MiB compresses to a few hundred
// bytes; see EncodeDCZ for the limits on larger ones. DecodeDCZ applies
// the default 128 MiB window limit, which covers every window RFC 9842
// lets a dcz encoder use. Both refuse a dictionary over DCZMaxDict
// (128 MiB) with ErrDictTooLarge.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package zstd

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"slices"
	"sync"

	"git.radon.win/radon/radgo/radlib/hash/xxhash"
)

// ErrCorrupt reports malformed Zstandard data.
var ErrCorrupt = errors.New("zstd: corrupt stream")

// ErrFormat reports data that does not start with a Zstandard or
// skippable frame magic number: not a Zstandard stream, or garbage after
// the last frame. DecodeDCZ also wraps it for input with no dcz header.
var ErrFormat = errors.New("zstd: not a Zstandard frame")

// ErrDictMissing reports a frame that names a dictionary ID none of the
// given dictionaries has. DecodeDCZ also wraps it when the dictionary's
// SHA-256 does not match the one the dcz header names.
var ErrDictMissing = errors.New("zstd: frame needs a dictionary that was not given")

// ErrChecksum reports a frame whose content checksum does not match.
var ErrChecksum = errors.New("zstd: checksum mismatch")

// ErrWindowTooLarge reports a frame whose window is larger than the
// decoder accepts: [DefaultMaxWindow], or [ReaderOptions.MaxWindow] when
// set. For a Single_Segment frame the window is its Frame_Content_Size.
// The frame is refused from its header, before anything is allocated for
// its window.
var ErrWindowTooLarge = errors.New("zstd: window size too large")

// frameTooLarge is ErrWindowTooLarge for a Single_Segment frame; it keeps
// the message the decoder has always given for one.
type frameTooLarge struct{}

func (frameTooLarge) Error() string        { return "zstd: frame too large" }
func (frameTooLarge) Is(target error) bool { return target == ErrWindowTooLarge }

const (
	// DefaultMaxWindow is the largest window the decoder accepts by
	// default and the most a [ReaderOptions.MaxWindow] may allow: 128 MiB,
	// libzstd's default limit (window log 27).
	DefaultMaxWindow = maxWindowSize
	// MinMaxWindow is the smallest [ReaderOptions.MaxWindow]: 1 KiB, the
	// smallest window a Window_Descriptor can describe (window log 10).
	MinMaxWindow = 1 << 10
	// HTTPMaxWindow is the window limit for the zstd HTTP content coding:
	// 8 MiB (RFC 8878 section 3.1.1.1.2, RFC 9659 section 3).
	HTTPMaxWindow = 8 << 20
)

// ReaderOptions configures a decoder made by NewReaderOptions,
// DecodeOptions or NewSeekableReaderOptions. The zero value (and a nil
// *ReaderOptions) decodes as NewReader and Decode do: a 128 MiB window
// limit and no dictionaries.
//
// The decoder reads the options once, when it is made, and does not
// modify them, so one ReaderOptions may be shared by any number of
// decoders and goroutines as long as nobody changes it meanwhile.
type ReaderOptions struct {
	// MaxWindow is the largest window, in bytes, a frame may ask for. The
	// limit is inclusive: a window of exactly MaxWindow is accepted. A
	// frame that asks for more fails, from its header and before any
	// buffer is sized for it, with an error matching ErrWindowTooLarge.
	// For a frame with a Window_Descriptor the window is the size it
	// describes; for a Single_Segment frame it is the Frame_Content_Size.
	// Skippable frames are not affected.
	//
	// 0 means DefaultMaxWindow (128 MiB). Values below MinMaxWindow
	// (1 KiB) or above DefaultMaxWindow are invalid and make the
	// constructor fail: the limit can be lowered, never removed. Use
	// HTTPMaxWindow (8 MiB) for HTTP Content-Encoding: zstd.
	//
	// The limit bounds the history the streaming decoder keeps (about
	// twice the window plus a 128 KiB block), not the total output: a
	// small stream can still decode to any amount of data, so limit what
	// you read (for example with io.LimitReader) as well.
	MaxWindow int
	// Dicts are the dictionaries frames may use. A frame that names a
	// dictionary ID uses the one with that ID, and fails if none matches;
	// a frame without an ID uses Dicts[0], if any. The slice and the
	// dictionaries are kept, not copied, for the decoder's lifetime;
	// dictionaries are read-only and may be shared between decoders.
	Dicts []*Dict
}

// maxWindow checks o and returns its window limit.
func (o *ReaderOptions) maxWindow() (int, error) {
	if o == nil || o.MaxWindow == 0 {
		return maxWindowSize, nil
	}
	if o.MaxWindow < MinMaxWindow || o.MaxWindow > maxWindowSize {
		return 0, fmt.Errorf("zstd: MaxWindow %d out of range [%d, %d]", o.MaxWindow, MinMaxWindow, maxWindowSize)
	}
	return o.MaxWindow, nil
}

func (o *ReaderOptions) dicts() []*Dict {
	if o == nil {
		return nil
	}
	return o.Dicts
}

// NewReaderOptions returns a reader that decompresses one or more
// concatenated Zstandard frames from r, as NewReader does, with the
// window limit and dictionaries in opt. A nil opt is the zero
// ReaderOptions. It fails only if opt is invalid (MaxWindow out of
// range); r is not read until the first Read.
//
// Reads return io.EOF at the clean end of the last frame, and otherwise
// fail with: an error matching ErrWindowTooLarge for a frame over the
// window limit; ErrFormat for data that is not a Zstandard frame;
// ErrCorrupt for malformed data; ErrChecksum for a content checksum
// mismatch; an error wrapping ErrDictMissing when no dictionary in
// opt.Dicts has the frame's ID; io.ErrUnexpectedEOF for a truncated
// stream; or an error from r. Output decoded before the error is
// returned first. Errors are sticky.
//
// The Reader also implements io.WriterTo. It is not safe for concurrent
// use. Close returns its buffers to a pool shared by all readers; reads
// after Close fail (with io.EOF if the stream had already ended). Closing
// is optional (an unclosed Reader is garbage collected), and a Reader
// that reaches io.EOF or an error has already released its buffers.
func NewReaderOptions(r io.Reader, opt *ReaderOptions) (*Reader, error) {
	mw, err := opt.maxWindow()
	if err != nil {
		return nil, err
	}
	return newReader(r, mw, opt.dicts()), nil
}

// DecodeOptions decompresses a complete stream held in memory, as Decode
// does, with the window limit and dictionaries in opt. A nil opt is the
// zero ReaderOptions. It fails if opt is invalid, and otherwise with the
// errors NewReaderOptions lists; on error it returns no output. It is
// safe to call concurrently; it keeps no reference to src or the result.
//
// The window limit applies as in the streaming reader, also to
// Single_Segment frames: a frame whose Frame_Content_Size exceeds
// MaxWindow is refused even though the whole output is held in memory
// anyway. This matches libzstd's streaming decoder (and browsers), not
// libzstd's one-shot ZSTD_decompress, which accepts such frames. The
// limit does not bound the size of the result.
func DecodeOptions(src []byte, opt *ReaderOptions) ([]byte, error) {
	mw, err := opt.maxWindow()
	if err != nil {
		return nil, err
	}
	return decodeAll(src, mw, opt.dicts())
}

const (
	frameMagic     = 0xFD2FB528
	skippableMask  = 0xFFFFFFF0
	skippableMagic = 0x184D2A50
	maxBlockSize   = 128 << 10
	maxWindowSize  = 1 << 27 // decoder limit, same as libzstd's default (ZSTD_WINDOWLOG_LIMIT_DEFAULT)
)

// NewReader returns a Reader that decompresses one or more concatenated
// Zstandard frames from r, with the default window limit and no
// dictionaries (NewReaderOptions lists its errors). Close it to release
// the decoder early.
func NewReader(r io.Reader) *Reader {
	return NewReaderDict(r)
}

// NewReaderDict is NewReader with dictionaries. A frame that names a
// dictionary ID uses the dictionary with that ID; a frame without one uses
// the first dictionary given, if any.
func NewReaderDict(r io.Reader, dicts ...*Dict) *Reader {
	return newReader(r, maxWindowSize, dicts)
}

func newReader(r io.Reader, maxWindow int, dicts []*Dict) *Reader {
	br, ok := r.(*bufio.Reader)
	if !ok || br.Size() < 4<<10 {
		br = bufio.NewReaderSize(r, 64<<10)
	}
	return &Reader{d: decoder{r: br, dicts: dicts, maxWindow: maxWindow}}
}

// Reader decompresses a stream of Zstandard frames. Make one with
// NewReader, NewReaderDict or NewReaderOptions; a zero Reader returns an
// error from Read and WriteTo. It decodes one block at a
// time as its output is consumed, in the calling goroutine (it starts
// none), and is for use by one goroutine at a time.
type Reader struct {
	d       decoder
	inFrame bool
	err     error
}

// Read reads decompressed bytes into p. It returns io.EOF at the clean
// end of the last frame; NewReaderOptions lists the other errors, which
// are sticky.
func (z *Reader) Read(p []byte) (int, error) {
	d := &z.d
	for d.written == len(d.hist) {
		if z.err != nil {
			z.release()
			return 0, z.err
		}
		z.advance()
	}
	n := copy(p, d.hist[d.written:])
	d.written += n
	return n, nil
}

// WriteTo writes the decompressed data to w without an intermediate
// buffer.
func (z *Reader) WriteTo(w io.Writer) (int64, error) {
	d := &z.d
	var total int64
	for {
		if d.written < len(d.hist) {
			n, err := w.Write(d.hist[d.written:])
			d.written += n
			total += int64(n)
			if err != nil {
				return total, err
			}
			continue
		}
		if z.err != nil {
			z.release()
			if z.err == io.EOF {
				return total, nil
			}
			return total, z.err
		}
		z.advance()
	}
}

// advance decodes the next block, starting or ending frames as needed. It
// is called only when all output so far has been consumed.
func (z *Reader) advance() {
	d := &z.d
	if d.r == nil {
		// A zero Reader, not made with NewReader.
		z.err = errors.New("zstd: Reader has no source (make one with NewReader)")
		return
	}
	if !z.inFrame {
		if z.err = d.nextFrame(); z.err != nil {
			return
		}
		d.written = len(d.hist) // dictionary content is not output
		z.inFrame = true
		return
	}
	d.trim()
	last, err := d.nextBlock()
	if err != nil {
		z.err = err
		return
	}
	if last {
		z.inFrame = false
		z.err = d.endFrame()
	}
}

// Close releases the decoder's buffers. It does not close the source and
// always returns nil; reads after Close fail.
func (z *Reader) Close() error {
	z.release()
	z.d.block, z.d.literals = nil, nil
	if z.err == nil {
		z.err = errors.New("zstd: reader closed")
	}
	return nil
}

// release returns the history buffer to the pool once all output has
// been consumed.
func (z *Reader) release() {
	if z.d.hist != nil {
		putHist(z.d.hist)
		z.d.hist, z.d.written = nil, 0
	}
}

// histPool recycles history buffers between streaming readers, so that
// decoding many responses does not allocate (and zero) megabytes each.
var histPool sync.Pool

func getHist(n int) []byte {
	if p, ok := histPool.Get().(*[]byte); ok && cap(*p) >= n {
		return (*p)[:0]
	}
	return make([]byte, 0, n)
}

func putHist(b []byte) {
	if cap(b) >= 64<<10 && cap(b) <= 64<<20 {
		b = b[:0]
		histPool.Put(&b)
	}
}

// Decode decompresses a complete stream held in memory.
func Decode(src []byte) ([]byte, error) {
	return DecodeDict(src)
}

// DecodeDict is Decode with dictionaries, chosen as in NewReaderDict.
func DecodeDict(src []byte, dicts ...*Dict) ([]byte, error) {
	return decodeAll(src, maxWindowSize, dicts)
}

func decodeAll(src []byte, maxWindow int, dicts []*Dict) ([]byte, error) {
	if len(dicts) == 0 {
		d := &decoder{r: bufio.NewReaderSize(byteReader(src), 64<<10), direct: true, inSize: len(src), maxWindow: maxWindow}
		if err := d.run(); err != nil {
			return nil, err
		}
		return d.hist, nil
	}
	out := &appendWriter{}
	d := &decoder{r: bufio.NewReaderSize(byteReader(src), 64<<10), w: out, dicts: dicts, maxWindow: maxWindow}
	err := d.run()
	if err != nil {
		return nil, err
	}
	return out.b, nil
}

type sliceReader struct {
	b []byte
}

func byteReader(b []byte) io.Reader { return &sliceReader{b} }

func (s *sliceReader) Read(p []byte) (int, error) {
	if len(s.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, s.b)
	s.b = s.b[n:]
	return n, nil
}

type decoder struct {
	r *bufio.Reader
	w io.Writer

	hist      []byte // decoded data still needed as history (and not yet written past flushedTo)
	written   int    // bytes of hist already written out
	window    int
	maxWindow int // largest window a frame may ask for, inclusive

	block []byte

	// state kept between blocks of a frame
	huff     huffTable
	haveHuff bool
	llTable  fseTable
	ofTable  fseTable
	mlTable  fseTable
	haveLL   bool
	haveOF   bool
	haveML   bool
	rep      [3]int
	literals []byte
	checksum *xxhash.Digest64

	dicts    []*Dict
	produced int // bytes of the current frame decoded before the current block

	started     bool // a frame or skippable frame has been read
	fcs         uint64
	fcsSize     int
	hasChecksum bool
	frameOut    uint64 // bytes the current frame has produced

	// direct keeps all output in hist (Decode without dictionaries):
	// nothing is written or trimmed, and hist is the result.
	direct bool
	inSize int // compressed input size in direct mode
	lo     int // lowest index of hist that matches may reach
}

func (d *decoder) run() error {
	for {
		err := d.nextFrame()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		for {
			last, err := d.nextBlock()
			if ferr := d.flush(err != nil); ferr != nil {
				return ferr
			}
			if err != nil {
				return err
			}
			if last {
				break
			}
		}
		if err := d.endFrame(); err != nil {
			return err
		}
	}
}

func (d *decoder) readByte() (byte, error) {
	b, err := d.r.ReadByte()
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return b, err
}

func (d *decoder) readN(n int) (uint64, error) {
	var v uint64
	for i := 0; i < n; i++ {
		b, err := d.readByte()
		if err != nil {
			return 0, err
		}
		v |= uint64(b) << (8 * i)
	}
	return v, nil
}

// nextFrame skips skippable frames and reads the next frame header. It
// returns io.EOF at a clean end of input.
func (d *decoder) nextFrame() error {
	for {
		var mb [4]byte
		if _, err := io.ReadFull(d.r, mb[:]); err != nil {
			if err == io.EOF && !d.started {
				return io.ErrUnexpectedEOF
			}
			return err
		}
		d.started = true
		magic := binary.LittleEndian.Uint32(mb[:])
		if magic&skippableMask == skippableMagic {
			var sz [4]byte
			if _, err := io.ReadFull(d.r, sz[:]); err != nil {
				return io.ErrUnexpectedEOF
			}
			if _, err := io.CopyN(io.Discard, d.r, int64(binary.LittleEndian.Uint32(sz[:]))); err != nil {
				return io.ErrUnexpectedEOF
			}
			continue
		}
		if magic != frameMagic {
			return fmt.Errorf("%w (magic number 0x%08x)", ErrFormat, magic)
		}
		break
	}
	fhd, err := d.readByte()
	if err != nil {
		return err
	}
	fcsFlag := fhd >> 6
	single := fhd&0x20 != 0
	if fhd&0x08 != 0 {
		return ErrCorrupt // reserved bit
	}
	hasChecksum := fhd&0x04 != 0
	dictFlag := fhd & 3
	limit := uint64(d.maxWindow)
	window := 0
	if !single {
		wd, err := d.readByte()
		if err != nil {
			return err
		}
		exp := uint(wd >> 3)
		base := uint64(1) << (10 + exp)
		w := base + (base/8)*uint64(wd&7)
		if w > limit {
			return ErrWindowTooLarge
		}
		window = int(w)
	}
	dictSize := [4]int{0, 1, 2, 4}[dictFlag]
	dictID, err := d.readN(dictSize)
	if err != nil {
		return err
	}
	var dict *Dict
	for _, dd := range d.dicts {
		if dictID == 0 || uint64(dd.id) == dictID {
			dict = dd
			break
		}
	}
	if dictID != 0 && dict == nil {
		return fmt.Errorf("%w (dictionary ID %d)", ErrDictMissing, dictID)
	}
	fcsSize := [4]int{0, 2, 4, 8}[fcsFlag]
	if fcsFlag == 0 && single {
		fcsSize = 1
	}
	fcs, err := d.readN(fcsSize)
	if err != nil {
		return err
	}
	if fcsSize == 2 {
		fcs += 256
	}
	if single {
		if fcs > limit {
			return frameTooLarge{}
		}
		window = int(fcs)
	}
	d.window = max(window, 1)
	if d.direct {
		d.lo = len(d.hist)
		if fcsSize > 0 && fcs <= 1<<30 {
			// Preallocate, but not blindly for a header's claim.
			d.hist = slices.Grow(d.hist, int(min(fcs, uint64(d.inSize)*64+1<<20))+maxBlockSize)
		} else if fcsSize == 0 {
			// Unknown size: guess a typical ratio rather than doubling
			// from nothing.
			d.hist = slices.Grow(d.hist, min(d.inSize*4, 64<<20)+maxBlockSize)
		}
	} else {
		d.hist = d.hist[:0]
		d.lo = 0
		// Room for what trim keeps plus a block, without trusting the
		// header for more than a few MiB up front.
		want := 2*d.window + 2*maxBlockSize
		if fcsSize > 0 && fcs < uint64(want) {
			want = int(fcs) + maxBlockSize + 64
		}
		if want = min(want, 8<<20); cap(d.hist) < want {
			d.hist = getHist(want)
		}
	}
	d.haveHuff, d.haveLL, d.haveOF, d.haveML = false, false, false, false
	d.rep = [3]int{1, 4, 8}
	if dict != nil {
		if d.direct {
			return errors.New("zstd: internal error: dictionary in direct mode")
		}
		d.hist = append(d.hist, dict.content...)
		d.rep = dict.rep
		if dict.entropy {
			d.huff.log = dict.huff.log
			d.huff.entries = append(d.huff.entries[:0], dict.huff.entries...)
			d.llTable.log, d.ofTable.log, d.mlTable.log = dict.ll.log, dict.of.log, dict.ml.log
			d.llTable.entries = append(d.llTable.entries[:0], dict.ll.entries...)
			d.ofTable.entries = append(d.ofTable.entries[:0], dict.of.entries...)
			d.mlTable.entries = append(d.mlTable.entries[:0], dict.ml.entries...)
			d.llTable.seqStale, d.ofTable.seqStale, d.mlTable.seqStale = true, true, true
			d.haveHuff, d.haveLL, d.haveOF, d.haveML = true, true, true, true
		}
	}
	d.written = len(d.hist)
	d.produced = 0
	d.checksum = nil
	if hasChecksum {
		d.checksum = xxhash.New64(0)
	}
	d.fcs, d.fcsSize, d.hasChecksum, d.frameOut = fcs, fcsSize, hasChecksum, 0
	return nil
}

// nextBlock decodes the next block of the current frame into hist.
func (d *decoder) nextBlock() (last bool, err error) {
	hdr, err := d.readN(3)
	if err != nil {
		return false, err
	}
	last = hdr&1 != 0
	btype := (hdr >> 1) & 3
	size := int(hdr >> 3)
	blockMax := min(d.window, maxBlockSize)
	before := len(d.hist)
	switch btype {
	case 0: // raw
		if size > blockMax {
			return false, ErrCorrupt
		}
		start := len(d.hist)
		d.hist = append(d.hist, make([]byte, size)...)
		if n, err := io.ReadFull(d.r, d.hist[start:]); err != nil {
			// pass on the part of the block that did arrive, as
			// libzstd's streaming decoder does
			d.hist = d.hist[:start+n]
			return false, io.ErrUnexpectedEOF
		}
	case 1: // RLE
		if size > blockMax {
			return false, ErrCorrupt
		}
		b, err := d.readByte()
		if err != nil {
			return false, err
		}
		d.hist = slices.Grow(d.hist, size)
		start := len(d.hist)
		d.hist = d.hist[:start+size]
		for i := range d.hist[start:] {
			d.hist[start+i] = b
		}
	case 2:
		if size > blockMax {
			return false, ErrCorrupt
		}
		if cap(d.block) < size {
			d.block = make([]byte, size)
		}
		blk := d.block[:size]
		if _, err := io.ReadFull(d.r, blk); err != nil {
			return false, io.ErrUnexpectedEOF
		}
		if err := d.compressedBlock(blk, blockMax); err != nil {
			return false, err
		}
	default:
		return false, ErrCorrupt
	}
	if d.checksum != nil {
		d.checksum.Write(d.hist[before:])
	}
	d.frameOut += uint64(len(d.hist) - before)
	d.produced += len(d.hist) - before
	return last, nil
}

// endFrame checks the frame's content size and checksum.
func (d *decoder) endFrame() error {
	if d.fcsSize > 0 && d.frameOut != d.fcs {
		return errors.New("zstd: frame content size mismatch")
	}
	if d.hasChecksum {
		want, err := d.readN(4)
		if err != nil {
			return err
		}
		if uint32(d.checksum.Sum64()) != uint32(want) {
			return ErrChecksum
		}
	}
	return nil
}

// flush writes out decoded bytes and trims history to the window.
func (d *decoder) flush(all bool) error {
	if d.written < len(d.hist) {
		if !d.direct {
			if _, err := d.w.Write(d.hist[d.written:]); err != nil {
				return err
			}
		}
		d.written = len(d.hist)
	}
	if all || d.direct {
		return nil
	}
	d.trim()
	return nil
}

// trim drops history older than the window once everything is written.
func (d *decoder) trim() {
	// The dictionary stays reachable until the frame has produced a
	// window's worth of output, so only trim after that.
	if d.produced > d.window && len(d.hist) > 2*d.window+maxBlockSize && len(d.hist) > 4<<20 {
		keep := d.window
		n := copy(d.hist, d.hist[len(d.hist)-keep:])
		d.hist = d.hist[:n]
		d.written = n
	}
}

// ---- backward bit stream ----

type revBits struct {
	b   []byte
	pos int // bits left to read; may go negative (reads then return zeros)
}

func newRevBits(b []byte) (revBits, error) {
	if len(b) == 0 {
		return revBits{}, ErrCorrupt
	}
	last := b[len(b)-1]
	if last == 0 {
		return revBits{}, ErrCorrupt
	}
	return revBits{b: b, pos: (len(b)-1)*8 + bits.Len8(last) - 1}, nil
}

func (r *revBits) peekAt(pos int, n uint) uint64 {
	if n == 0 {
		return 0
	}
	if pos < 0 {
		k := uint(-pos)
		if k >= n {
			return 0
		}
		return r.peekAt(0, n-k) << k
	}
	i := pos >> 3
	var u uint64
	if i+8 <= len(r.b) {
		u = binary.LittleEndian.Uint64(r.b[i:])
	} else {
		for j := 0; j < 8 && i+j < len(r.b); j++ {
			u |= uint64(r.b[i+j]) << (8 * j)
		}
	}
	return (u >> uint(pos&7)) & (1<<n - 1)
}

func (r *revBits) read(n uint) uint64 {
	if n == 0 {
		return 0
	}
	r.pos -= int(n)
	if n > 56 {
		hi := r.peekAt(r.pos+32, n-32)
		return hi<<32 | r.peekAt(r.pos, 32)
	}
	return r.peekAt(r.pos, n)
}

func (r *revBits) peek(n uint) uint64 {
	return r.peekAt(r.pos-int(n), n)
}

func (r *revBits) skip(n uint) { r.pos -= int(n) }

// overflow reports reading past the start of the stream.
func (r *revBits) overflow() bool { return r.pos < 0 }

// ---- FSE ----

type fseEntry struct {
	sym      uint8
	nbBits   uint8
	baseline uint16
}

type fseTable struct {
	log     uint
	entries []fseEntry

	// seq is entries with each symbol's base value and extra-bit count
	// folded in, for the sequence decoder; rebuilt when stale.
	seq      []seqEntry
	seqStale bool
}

type seqEntry struct {
	next    uint16 // baseline of the next state
	nbBits  uint8  // state bits
	addBits uint8  // extra value bits
	base    uint32
}

const (
	kindLL = iota
	kindOF
	kindML
)

func (t *fseTable) buildSeq(kind int) {
	t.seq = slices.Grow(t.seq[:0], len(t.entries))[:len(t.entries)]
	for i, e := range t.entries {
		se := seqEntry{next: e.baseline, nbBits: e.nbBits}
		switch kind {
		case kindLL:
			se.base, se.addBits = llBase[e.sym], llBits[e.sym]
		case kindML:
			se.base, se.addBits = mlBase[e.sym], mlBits[e.sym]
		default:
			se.base, se.addBits = 1<<e.sym, e.sym
		}
		t.seq[i] = se
	}
	t.seqStale = false
}

// readNCount parses an FSE table description and returns bytes used.
func readNCount(src []byte, maxSym int, maxLog uint) ([]int16, uint, int, error) {
	if len(src) < 1 {
		return nil, 0, 0, ErrCorrupt
	}
	bitPos := 0
	get := func(n int) uint32 {
		var v uint32
		for i := 0; i < n; i++ {
			byteI := (bitPos + i) >> 3
			if byteI < len(src) {
				v |= uint32(src[byteI]>>uint((bitPos+i)&7)&1) << uint(i)
			}
		}
		return v
	}
	accLog := uint(get(4)) + 5
	bitPos = 4
	if accLog > maxLog {
		return nil, 0, 0, ErrCorrupt
	}
	norm := make([]int16, maxSym+1)
	remaining := int32(1)<<accLog + 1
	threshold := int32(1) << accLog
	nbBits := int(accLog) + 1
	sym := 0
	prev0 := false
	for remaining > 1 && sym <= maxSym {
		if prev0 {
			n0 := sym
			for get(16) == 0xFFFF {
				n0 += 24
				bitPos += 16
			}
			for get(2) == 3 {
				n0 += 3
				bitPos += 2
			}
			n0 += int(get(2))
			bitPos += 2
			if n0 > maxSym+1 {
				return nil, 0, 0, ErrCorrupt
			}
			sym = n0 // skipped symbols stay 0
			if sym > maxSym {
				break
			}
		}
		maxv := 2*threshold - 1 - remaining
		var count int32
		low := int32(get(nbBits - 1))
		if low < maxv {
			count = low
			bitPos += nbBits - 1
		} else {
			count = int32(get(nbBits))
			if count >= threshold {
				count -= maxv
			}
			bitPos += nbBits
		}
		count--
		if count < 0 {
			remaining += count
		} else {
			remaining -= count
		}
		norm[sym] = int16(count)
		sym++
		prev0 = count == 0
		for remaining < threshold {
			nbBits--
			threshold >>= 1
		}
	}
	if remaining != 1 || bitPos > len(src)*8 {
		return nil, 0, 0, ErrCorrupt
	}
	return norm[:sym], accLog, (bitPos + 7) >> 3, nil
}

func buildFSE(t *fseTable, norm []int16, accLog uint) error {
	size := 1 << accLog
	if cap(t.entries) >= size {
		t.entries = t.entries[:size]
	} else {
		t.entries = make([]fseEntry, size)
	}
	t.log = accLog
	mask := size - 1
	high := size - 1
	next := make([]uint16, len(norm))
	for s, c := range norm {
		if c == -1 {
			t.entries[high].sym = uint8(s)
			high--
			next[s] = 1
		} else {
			next[s] = uint16(c)
		}
	}
	step := (size >> 1) + (size >> 3) + 3
	pos := 0
	for s, c := range norm {
		for i := 0; i < int(c); i++ {
			t.entries[pos].sym = uint8(s)
			pos = (pos + step) & mask
			for pos > high {
				pos = (pos + step) & mask
			}
		}
	}
	if pos != 0 {
		return ErrCorrupt
	}
	for i := 0; i < size; i++ {
		s := t.entries[i].sym
		ns := next[s]
		next[s]++
		nb := accLog - uint(bits.Len16(ns)-1)
		t.entries[i].nbBits = uint8(nb)
		t.entries[i].baseline = uint16((uint(ns) << nb) - uint(size))
	}
	return nil
}

func rleFSE(t *fseTable, sym uint8) {
	t.log = 0
	t.entries = append(t.entries[:0], fseEntry{sym: sym})
}

// ---- Huffman literals ----

type huffEntry struct {
	sym    uint8
	nbBits uint8
}

type huffTable struct {
	log     uint
	entries []huffEntry
}

// decodeWeights reads the Huffman weights of a tree description (without
// the implied last weight) and returns them, their count and bytes used.
func decodeWeights(src []byte) ([256]uint8, int, int, error) {
	var weights [256]uint8
	if len(src) < 1 {
		return weights, 0, 0, ErrCorrupt
	}
	hb := int(src[0])
	nw := 0
	used := 0
	if hb >= 128 {
		nw = hb - 127
		nbytes := (nw + 1) / 2
		if 1+nbytes > len(src) {
			return weights, 0, 0, ErrCorrupt
		}
		for i := 0; i < nw; i++ {
			b := src[1+i/2]
			if i%2 == 0 {
				weights[i] = b >> 4
			} else {
				weights[i] = b & 15
			}
		}
		used = 1 + nbytes
	} else {
		if 1+hb > len(src) {
			return weights, 0, 0, ErrCorrupt
		}
		data := src[1 : 1+hb]
		norm, accLog, n, err := readNCount(data, 255, 6)
		if err != nil {
			return weights, 0, 0, err
		}
		var t fseTable
		if err := buildFSE(&t, norm, accLog); err != nil {
			return weights, 0, 0, err
		}
		br, err := newRevBits(data[n:])
		if err != nil {
			return weights, 0, 0, err
		}
		s1 := br.read(accLog)
		s2 := br.read(accLog)
		for {
			if nw >= 255 {
				return weights, 0, 0, ErrCorrupt
			}
			e := t.entries[s1]
			weights[nw] = e.sym
			nw++
			s1 = uint64(e.baseline) + br.read(uint(e.nbBits))
			if br.overflow() {
				weights[nw] = t.entries[s2].sym
				nw++
				break
			}
			if nw >= 255 {
				return weights, 0, 0, ErrCorrupt
			}
			e = t.entries[s2]
			weights[nw] = e.sym
			nw++
			s2 = uint64(e.baseline) + br.read(uint(e.nbBits))
			if br.overflow() {
				weights[nw] = t.entries[s1].sym
				nw++
				break
			}
		}
		used = 1 + hb
	}
	return weights, nw, used, nil
}

func (d *decoder) readHuffTable(src []byte) (int, error) {
	weights, nw, used, err := decodeWeights(src)
	if err != nil {
		return 0, err
	}
	if nw > 255 {
		return 0, ErrCorrupt // no room left for the implied last weight
	}
	// implied last weight
	total := 0
	for i := 0; i < nw; i++ {
		if weights[i] > 11 {
			return 0, ErrCorrupt
		}
		if weights[i] > 0 {
			total += 1 << (weights[i] - 1)
		}
	}
	if total == 0 {
		return 0, ErrCorrupt
	}
	maxBits := uint(bits.Len(uint(total)))
	rest := (1 << maxBits) - total
	if rest&(rest-1) != 0 || maxBits > 11 {
		return 0, ErrCorrupt
	}
	weights[nw] = uint8(bits.Len(uint(rest)))
	nw++
	// build table
	size := 1 << maxBits
	t := &d.huff
	t.log = maxBits
	if cap(t.entries) >= size {
		t.entries = t.entries[:size]
	} else {
		t.entries = make([]huffEntry, size)
	}
	var rankCount [13]int
	for i := 0; i < nw; i++ {
		rankCount[weights[i]]++
	}
	var rankStart [13]int
	cur := 0
	for w := 1; w <= int(maxBits); w++ {
		rankStart[w] = cur
		cur += rankCount[w] << (w - 1)
	}
	if cur != size {
		return 0, ErrCorrupt
	}
	for s := 0; s < nw; s++ {
		w := weights[s]
		if w == 0 {
			continue
		}
		l := 1 << (w - 1)
		e := huffEntry{sym: uint8(s), nbBits: uint8(maxBits + 1 - uint(w))}
		for j := rankStart[w]; j < rankStart[w]+l; j++ {
			t.entries[j] = e
		}
		rankStart[w] += l
	}
	d.haveHuff = true
	return used, nil
}

func (d *decoder) huffStream(dst []byte, src []byte) error {
	return huffDecode(dst, src, &d.huff)
}

// literalsSection decodes the literals and returns bytes consumed.
func (d *decoder) literalsSection(src []byte, blockMax int) (int, error) {
	if len(src) < 1 {
		return 0, ErrCorrupt
	}
	ltype := src[0] & 3
	sf := (src[0] >> 2) & 3
	switch ltype {
	case 0, 1: // raw, RLE
		var size, hl int
		switch sf {
		case 0, 2:
			size, hl = int(src[0]>>3), 1
		case 1:
			if len(src) < 2 {
				return 0, ErrCorrupt
			}
			size, hl = int(src[0]>>4)|int(src[1])<<4, 2
		case 3:
			if len(src) < 3 {
				return 0, ErrCorrupt
			}
			size, hl = int(src[0]>>4)|int(src[1])<<4|int(src[2])<<12, 3
		}
		if size > blockMax {
			return 0, ErrCorrupt
		}
		if ltype == 0 {
			if hl+size > len(src) {
				return 0, ErrCorrupt
			}
			d.literals = append(d.literals[:0], src[hl:hl+size]...)
			return hl + size, nil
		}
		if hl+1 > len(src) {
			return 0, ErrCorrupt
		}
		d.literals = d.literals[:0]
		for i := 0; i < size; i++ {
			d.literals = append(d.literals, src[hl])
		}
		return hl + 1, nil
	}
	// compressed or treeless
	var regen, comp, hl int
	streams := 4
	if len(src) < 5 {
		return 0, ErrCorrupt
	}
	switch sf {
	case 0, 1:
		if sf == 0 {
			streams = 1
		}
		v := int(src[0]>>4) | int(src[1])<<4 | int(src[2])<<12
		regen, comp, hl = v&0x3ff, v>>10, 3
	case 2:
		v := int(src[0]>>4) | int(src[1])<<4 | int(src[2])<<12 | int(src[3])<<20
		regen, comp, hl = v&0x3fff, v>>14, 4
	case 3:
		v := uint64(src[0]>>4) | uint64(src[1])<<4 | uint64(src[2])<<12 | uint64(src[3])<<20 | uint64(src[4])<<28
		regen, comp, hl = int(v&0x3ffff), int(v>>18), 5
	}
	if regen > blockMax || hl+comp > len(src) {
		return 0, ErrCorrupt
	}
	data := src[hl : hl+comp]
	if ltype == 2 {
		n, err := d.readHuffTable(data)
		if err != nil {
			return 0, err
		}
		data = data[n:]
	} else if !d.haveHuff {
		return 0, ErrCorrupt
	}
	if cap(d.literals) < regen {
		d.literals = make([]byte, regen)
	}
	d.literals = d.literals[:regen]
	if streams == 1 {
		if err := d.huffStream(d.literals, data); err != nil {
			return 0, err
		}
		return hl + comp, nil
	}
	if len(data) < 6 {
		return 0, ErrCorrupt
	}
	s1 := int(binary.LittleEndian.Uint16(data))
	s2 := int(binary.LittleEndian.Uint16(data[2:]))
	s3 := int(binary.LittleEndian.Uint16(data[4:]))
	data = data[6:]
	if s1+s2+s3 > len(data) {
		return 0, ErrCorrupt
	}
	seg := (regen + 3) / 4
	if 3*seg > regen {
		return 0, ErrCorrupt
	}
	parts := [4][]byte{data[:s1], data[s1 : s1+s2], data[s1+s2 : s1+s2+s3], data[s1+s2+s3:]}
	for i := 0; i < 4; i++ {
		lo := i * seg
		hi := min(lo+seg, regen)
		if i == 3 {
			hi = regen
		}
		if err := d.huffStream(d.literals[lo:hi], parts[i]); err != nil {
			return 0, err
		}
	}
	return hl + comp, nil
}

// ---- sequences ----

var llBase = [36]uint32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 18, 20, 22, 24, 28, 32, 40, 48, 64, 128, 256, 512, 1024, 2048, 4096, 8192, 16384, 32768, 65536}
var llBits = [36]uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 3, 3, 4, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
var mlBase = [53]uint32{3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 37, 39, 41, 43, 47, 51, 59, 67, 83, 99, 131, 259, 515, 1027, 2051, 4099, 8195, 16387, 32771, 65539}
var mlBits = [53]uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 3, 3, 4, 4, 5, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}

var llDefault = []int16{4, 3, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 2, 2, 2, 2, 2, 2, 2, 2, 2, 3, 2, 1, 1, 1, 1, 1, -1, -1, -1, -1}
var mlDefault = []int16{1, 4, 3, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, -1, -1, -1, -1, -1, -1, -1}
var ofDefault = []int16{1, 1, 1, 1, 1, 1, 2, 2, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, -1, -1, -1, -1, -1}

var predefLL, predefML, predefOF fseTable

func init() {
	buildFSE(&predefLL, llDefault, 6)
	buildFSE(&predefML, mlDefault, 6)
	buildFSE(&predefOF, ofDefault, 5)
}

func (d *decoder) seqTable(mode byte, t *fseTable, have *bool, predef *fseTable, maxSym int, maxLog uint, src []byte) (int, error) {
	if mode != 3 {
		t.seqStale = true
	}
	switch mode {
	case 0:
		t.log = predef.log
		t.entries = append(t.entries[:0], predef.entries...)
		*have = true
		return 0, nil
	case 1:
		if len(src) < 1 || int(src[0]) > maxSym {
			return 0, ErrCorrupt
		}
		rleFSE(t, src[0])
		*have = true
		return 1, nil
	case 2:
		norm, accLog, n, err := readNCount(src, maxSym, maxLog)
		if err != nil {
			return 0, err
		}
		if err := buildFSE(t, norm, accLog); err != nil {
			return 0, err
		}
		*have = true
		return n, nil
	default:
		if !*have {
			return 0, ErrCorrupt
		}
		return 0, nil
	}
}

func (d *decoder) compressedBlock(src []byte, blockMax int) error {
	n, err := d.literalsSection(src, blockMax)
	if err != nil {
		return err
	}
	src = src[n:]
	if len(src) < 1 {
		return ErrCorrupt
	}
	nseq := int(src[0])
	switch {
	case nseq == 0:
		src = src[1:]
	case nseq < 128:
		src = src[1:]
	case nseq < 255:
		if len(src) < 2 {
			return ErrCorrupt
		}
		nseq = (nseq-128)<<8 + int(src[1])
		src = src[2:]
	default:
		if len(src) < 3 {
			return ErrCorrupt
		}
		nseq = int(src[1]) + int(src[2])<<8 + 0x7f00
		src = src[3:]
	}
	start := len(d.hist)
	if nseq == 0 {
		if len(src) != 0 {
			return ErrCorrupt // nothing may follow an empty sequences section
		}
		d.hist = append(d.hist, d.literals...)
		if len(d.hist)-start > blockMax {
			return ErrCorrupt
		}
		return nil
	}
	if len(src) < 1 {
		return ErrCorrupt
	}
	modes := src[0]
	if modes&3 != 0 {
		return ErrCorrupt
	}
	src = src[1:]
	n, err = d.seqTable(modes>>6, &d.llTable, &d.haveLL, &predefLL, 35, 9, src)
	if err != nil {
		return err
	}
	src = src[n:]
	n, err = d.seqTable((modes>>4)&3, &d.ofTable, &d.haveOF, &predefOF, 31, 8, src)
	if err != nil {
		return err
	}
	src = src[n:]
	n, err = d.seqTable((modes>>2)&3, &d.mlTable, &d.haveML, &predefML, 52, 9, src)
	if err != nil {
		return err
	}
	src = src[n:]
	var br bitReader
	if err := br.init(src); err != nil {
		return err
	}
	for k, t := range [3]*fseTable{&d.llTable, &d.ofTable, &d.mlTable} {
		if t.seqStale || len(t.seq) != len(t.entries) {
			t.buildSeq(k)
		}
	}
	llT, ofT, mlT := d.llTable.seq, d.ofTable.seq, d.mlTable.seq
	sLL := br.get(uint8(d.llTable.log))
	sOF := br.get(uint8(d.ofTable.log))
	sML := br.get(uint8(d.mlTable.log))
	br.reload()
	litBuf := d.literals[:cap(d.literals)]
	litPos, litEnd := 0, len(d.literals)
	// The block's output goes straight into hist's spare capacity, with
	// 32 bytes of slack for the fixed-size copies below.
	d.hist = slices.Grow(d.hist, blockMax+32)
	h := d.hist[:cap(d.hist)]
	pos := start
	limit := start + blockMax
	lo := d.lo
	rep := d.rep
	for i := 0; i < nseq; i++ {
		llE, ofE, mlE := llT[sLL], ofT[sOF], mlT[sML]
		ofv := int(ofE.base) + int(br.get(ofE.addBits))
		mlen := int(mlE.base) + int(br.get(mlE.addBits))
		if ofE.addBits+mlE.addBits+llE.addBits >= 31 {
			br.reload()
		}
		llen := int(llE.base) + int(br.get(llE.addBits))
		if i != nseq-1 {
			sLL = uint64(llE.next) + br.get(llE.nbBits)
			sML = uint64(mlE.next) + br.get(mlE.nbBits)
			sOF = uint64(ofE.next) + br.get(ofE.nbBits)
		}
		br.reload()

		var off int
		if ofv > 3 {
			off = ofv - 3
			rep[2], rep[1], rep[0] = rep[1], rep[0], off
		} else {
			if ofv < 1 {
				// offset code 31 overflows a 32-bit int: an offset of
				// 2 GiB or more, which no window or dictionary reaches
				return ErrCorrupt
			}
			idx := ofv - 1
			if llen == 0 {
				idx++
			}
			if idx == 0 {
				off = rep[0]
			} else {
				if idx == 3 {
					off = rep[0] - 1
				} else {
					off = rep[idx]
				}
				if off == 0 {
					return ErrCorrupt
				}
				if idx != 1 {
					rep[2] = rep[1]
				}
				rep[1] = rep[0]
				rep[0] = off
			}
		}
		if llen > litEnd-litPos || pos+llen+mlen > limit {
			return ErrCorrupt
		}
		if llen <= 16 && litPos+16 <= len(litBuf) {
			// h has at least 32 spare bytes past limit, so copying a
			// fixed 16 is safe; the extra bytes are overwritten later.
			binary.LittleEndian.PutUint64(h[pos:], binary.LittleEndian.Uint64(litBuf[litPos:]))
			binary.LittleEndian.PutUint64(h[pos+8:], binary.LittleEndian.Uint64(litBuf[litPos+8:]))
		} else {
			copy(h[pos:pos+llen], litBuf[litPos:litPos+llen])
		}
		litPos += llen
		pos += llen
		// match: offset must stay within the data decoded so far (and the
		// dictionary), and within the window once the frame has produced
		// more than a window of output (RFC 8878 section 5)
		if off > pos-lo || off <= 0 || (d.produced+pos-start > d.window && off > d.window) {
			return ErrCorrupt
		}
		src := pos - off
		if off >= 16 && mlen <= 64 {
			for k := 0; k < mlen; k += 16 {
				binary.LittleEndian.PutUint64(h[pos+k:], binary.LittleEndian.Uint64(h[src+k:]))
				binary.LittleEndian.PutUint64(h[pos+k+8:], binary.LittleEndian.Uint64(h[src+k+8:]))
			}
		} else if off >= mlen {
			copy(h[pos:pos+mlen], h[src:src+mlen])
		} else if off >= 8 {
			for k := 0; k < mlen; k += 8 {
				binary.LittleEndian.PutUint64(h[pos+k:], binary.LittleEndian.Uint64(h[src+k:]))
			}
		} else if mlen < 32 {
			for k := 0; k < mlen; k++ {
				h[pos+k] = h[src+k]
			}
		} else if off == 1 {
			c := h[src]
			m := h[pos : pos+mlen]
			for j := range m {
				m[j] = c
			}
		} else {
			// overlapping copy: the copied run doubles each step
			for done := 0; done < mlen; {
				n := copy(h[pos+done:pos+mlen], h[src:pos+done])
				done += n
			}
		}
		pos += mlen
	}
	d.rep = rep
	if !br.finished() {
		return ErrCorrupt
	}
	rest := litBuf[litPos:litEnd]
	if pos+len(rest) > limit {
		return ErrCorrupt
	}
	copy(h[pos:], rest)
	d.hist = h[:pos+len(rest)]
	return nil
}
