package xz

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"slices"

	"git.radon.win/radon/radlib-go/v2/compress/internal/seekable"
)

// SeekableReader gives random access to an .xz file through the index
// that ends every xz stream. Access is fast when the file has many blocks,
// as made by xz -T, xz --block-size or a Writer with BlockSize set; a
// single-block file is decoded from its start for every backward seek.
//
// A SeekableReader implements io.ReaderAt, io.ReadSeeker and io.Closer.
// Its methods may be called from several goroutines; they run one at a
// time. Read and Seek share one position.
type SeekableReader struct {
	r *seekable.Reader
}

// Read reads uncompressed bytes from the current position, decoding
// blocks as needed, and returns io.EOF at the end of the data.
func (z *SeekableReader) Read(p []byte) (int, error) { return z.r.Read(p) }

// ReadAt reads len(p) uncompressed bytes from offset off, independent of
// the position Read and Seek use. It returns io.EOF if fewer bytes
// remain. ReadAt calls are serialized, so the source is never read
// concurrently, and the decoder of the block read last is kept, so
// reading forward decodes each block once; reading backward within a
// block decodes it again from its start.
func (z *SeekableReader) ReadAt(p []byte, off int64) (int, error) { return z.r.ReadAt(p, off) }

// Seek sets the position for the next Read, in uncompressed bytes, as
// io.Seeker does. Seeking past the end is allowed; Read there returns
// io.EOF. Nothing is decoded until the next Read.
func (z *SeekableReader) Seek(offset int64, whence int) (int64, error) {
	return z.r.Seek(offset, whence)
}

// Close releases the open block decoder. It does not close the source.
// The reader stays usable: a later read opens a decoder again.
func (z *SeekableReader) Close() error { return z.r.Close() }

// Size returns the uncompressed size in bytes.
func (z *SeekableReader) Size() int64 { return z.r.Size() }

// Segments returns the number of non-empty blocks, the units that are
// decoded independently.
func (z *SeekableReader) Segments() int { return z.r.Segments() }

type blockLoc struct {
	off, size int64 // block start and padded size in the file
	check     Check
}

// DefaultMaxBlocks is the most blocks, over all streams, that
// NewSeekableReader accepts (1,048,576), and that NewSeekableReaderOptions
// accepts when ReaderOptions.MaxBlocks is zero. It allows a file of
// 1 TiB in 1 MiB blocks; the index of that many blocks takes at most about
// 100 MiB of memory while it is read and kept. The same number bounds the
// streams of the file (a stream holds at least one block in any real
// file), so the work of opening a file is linear in the limit.
const DefaultMaxBlocks = 1 << 20

// ErrTooLarge is returned, wrapped, by NewSeekableReader and
// NewSeekableReaderOptions for a file whose indexes list more blocks, or
// that holds more streams, than the limit allows (DefaultMaxBlocks,
// ReaderOptions.MaxBlocks).
var ErrTooLarge = errors.New("xz: index too large")

// ReaderOptions holds limits for reading xz files, for NewReaderOptions
// and NewSeekableReaderOptions; the name matches zstd.ReaderOptions. The
// zero value gives the defaults.
type ReaderOptions struct {
	// MaxDictSize is the largest LZMA2 dictionary, in bytes, a block may
	// need. The limit is inclusive. The reader keeps its output in a
	// buffer that grows to the dictionary size as a block is decoded,
	// however fast the caller reads, so without a limit a file of a few
	// hundred kilobytes that declares a 4 GiB dictionary makes the
	// reader hold 2 GiB. A block that needs more makes Read (ReadAt for a
	// seekable reader) fail with an error wrapping ErrDictTooLarge
	// before any of the block is decoded. What a block needs is the
	// dictionary size its header declares, or the uncompressed size the
	// header states if that is smaller.
	//
	// Zero means DefaultMaxDictSize (128 MiB); a negative value means no
	// limit other than the format's (4 GiB; the reader holds at most
	// 2 GiB). The limit bounds the reader's memory, not the size of the
	// output.
	MaxDictSize int64
	// MaxBlocks is the most blocks, counted over every stream of the
	// file, that NewSeekableReaderOptions accepts. Their indexes are
	// read into memory whole; a larger count fails with an error wrapping ErrTooLarge
	// before the index is read. The file may also hold at most
	// MaxBlocks streams. Zero means DefaultMaxBlocks; negative
	// means no limit other than the file size (and, on 32-bit, the
	// address space).
	MaxBlocks int
}

// NewSeekableReader reads the indexes of every stream in the size bytes of
// ra. It reads only the stream headers, footers and indexes; blocks are
// decoded on demand. The returned reader implements io.ReaderAt and
// io.ReadSeeker. A file of more than DefaultMaxBlocks blocks fails with an
// error wrapping ErrTooLarge; NewSeekableReaderOptions sets another limit.
func NewSeekableReader(ra io.ReaderAt, size int64) (*SeekableReader, error) {
	return NewSeekableReaderOptions(ra, size, nil)
}

// maxDict returns the resolved MaxDictSize.
func (o *ReaderOptions) maxDict() int64 {
	switch {
	case o == nil || o.MaxDictSize == 0:
		return DefaultMaxDictSize
	case o.MaxDictSize < 0:
		return math.MaxInt64
	}
	return o.MaxDictSize
}

// NewSeekableReaderOptions is NewSeekableReader with the limits in opt; a
// nil opt is the zero ReaderOptions.
func NewSeekableReaderOptions(ra io.ReaderAt, size int64, opt *ReaderOptions) (*SeekableReader, error) {
	maxDict := opt.maxDict()
	maxBlocks := int64(DefaultMaxBlocks)
	if opt != nil && opt.MaxBlocks != 0 {
		maxBlocks = int64(opt.MaxBlocks)
	}
	if maxBlocks < 0 {
		maxBlocks = math.MaxInt64
	}
	var segs []seekable.Segment
	var locs []blockLoc
	var nblocks int64  // records in the indexes read so far
	var nstreams int64 // streams found so far
	pos := size
	for pos > 0 {
		if pos < 24 {
			return nil, ErrFormat
		}
		var f [12]byte
		if _, err := ra.ReadAt(f[:], pos-12); err != nil {
			return nil, unexpected(err)
		}
		if bytes.Equal(f[8:], []byte{0, 0, 0, 0}) { // stream padding
			pos -= 4
			continue
		}
		if !bytes.Equal(f[10:12], footerMagic) {
			return nil, ErrFormat
		}
		if crc32.ChecksumIEEE(f[4:10]) != binary.LittleEndian.Uint32(f[:]) || f[8] != 0 || f[9] > 0x0F {
			return nil, ErrCorrupt
		}
		// A stream with no blocks is 32 bytes, so streams are limited
		// like blocks: a file cannot list more streams than blocks
		// allowed. Every stream of a real file holds at least one block,
		// so this refuses only padding made of empty streams.
		if nstreams++; nstreams > maxBlocks {
			return nil, tooManyStreams(maxBlocks)
		}
		chk := Check(f[9])
		indexSize := (int64(binary.LittleEndian.Uint32(f[4:])) + 1) * 4
		indexStart := pos - 12 - indexSize
		if indexStart < 12 {
			return nil, ErrCorrupt
		}
		left := maxBlocks - nblocks
		if indexSize > maxIndexSize(left) {
			return nil, tooManyBlocks(maxBlocks)
		}
		idx, err := readIndex(ra, indexStart, indexSize)
		if err != nil {
			return nil, err
		}
		recs, err := parseIndex(idx, left)
		if err != nil {
			if err == errTooManyRecords {
				return nil, tooManyBlocks(maxBlocks)
			}
			return nil, err
		}
		nblocks += int64(len(recs))
		var blocks int64
		for _, r := range recs {
			blocks += (r.unpadded + 3) &^ 3
			if blocks > indexStart {
				return nil, ErrCorrupt
			}
		}
		start := indexStart - blocks - 12
		if start < 0 {
			return nil, ErrCorrupt
		}
		var h [12]byte
		if _, err := ra.ReadAt(h[:], start); err != nil {
			return nil, unexpected(err)
		}
		if !bytes.Equal(h[:6], headerMagic) {
			return nil, ErrFormat
		}
		if crc32.ChecksumIEEE(h[6:8]) != binary.LittleEndian.Uint32(h[8:]) || h[6] != f[8] || h[7] != f[9] {
			return nil, ErrCorrupt
		}
		// Streams are found last to first. Append this stream's blocks
		// last to first too and reverse the whole list once at the end:
		// prepending each stream would copy every block found so far,
		// once per stream, which is quadratic on hostile input.
		off := indexStart
		for i := len(recs) - 1; i >= 0; i-- {
			r := recs[i]
			padded := (r.unpadded + 3) &^ 3
			off -= padded
			if r.uncompressed > 0 {
				segs = append(segs, seekable.Segment{Off: off, Len: padded, UncLen: r.uncompressed})
				locs = append(locs, blockLoc{off: off, size: padded, check: chk})
			}
		}
		pos = start
	}
	slices.Reverse(segs)
	slices.Reverse(locs)
	var unc int64
	for i := range segs {
		segs[i].UncOff = unc
		unc += segs[i].UncLen
	}
	r, err := seekable.New(segs, func(i int) (io.Reader, error) {
		l := locs[i]
		z := &Reader{cr: &countReader{r: io.NewSectionReader(ra, l.off, l.size)}, chk: l.check, oneBlock: true, maxDict: maxDict}
		z.br = bufio.NewReaderSize(z.cr, 64<<10)
		return z, nil
	})
	if err != nil {
		return nil, ErrCorrupt
	}
	return &SeekableReader{r: r}, nil
}

// maxIndexSize returns the largest index, in bytes, that can list n
// records: the indicator and record count, two VLIs of at most 9 bytes per
// record, padding and the CRC32.
func maxIndexSize(n int64) int64 {
	if n > (math.MaxInt64-32)/18 {
		return math.MaxInt64
	}
	return 1 + 9 + 18*n + 3 + 4
}

func tooManyBlocks(max int64) error {
	return fmt.Errorf("xz: file has more than %d blocks: %w", max, ErrTooLarge)
}

func tooManyStreams(max int64) error {
	return fmt.Errorf("xz: file has more than %d streams: %w", max, ErrTooLarge)
}

// errTooManyRecords is parseIndex's report of an index over its record
// limit.
var errTooManyRecords = errors.New("xz: too many index records")

// readIndex reads the n-byte index at off. The footer can claim up to
// 2^34 bytes; the caller has checked that they fit in the file, and the
// index is read in chunks so that a source that does not hold them (a
// lying size) costs one chunk, not the claimed size. An index larger than
// an int can address (on 32-bit) is refused before anything is allocated.
func readIndex(ra io.ReaderAt, off, n int64) ([]byte, error) {
	if n < 0 || n > math.MaxInt {
		return nil, ErrCorrupt
	}
	const chunk = 1 << 20
	var b []byte
	for int64(len(b)) < n {
		k := int(min(n-int64(len(b)), chunk))
		b = slices.Grow(b, k)
		if _, err := ra.ReadAt(b[len(b):len(b)+k], off+int64(len(b))); err != nil {
			return nil, unexpected(err)
		}
		b = b[:len(b)+k]
	}
	return b, nil
}

// parseIndex parses a complete index, including its CRC32. An index of
// more than max records gives errTooManyRecords before the records are
// allocated.
func parseIndex(b []byte, max int64) ([]record, error) {
	if len(b) < 8 || b[0] != 0 {
		return nil, ErrCorrupt
	}
	body := b[:len(b)-4]
	if crc32.ChecksumIEEE(body) != binary.LittleEndian.Uint32(b[len(b)-4:]) {
		return nil, ErrCorrupt
	}
	p := body[1:]
	n, k, err := readVLI(p)
	if err != nil || n > uint64(len(p))/2 {
		return nil, ErrCorrupt
	}
	if n > uint64(max) {
		return nil, errTooManyRecords
	}
	p = p[k:]
	recs := make([]record, n)
	var total int64
	for i := range recs {
		u, k, err := readVLI(p)
		if err != nil || u == 0 || u > 1<<62 {
			return nil, ErrCorrupt
		}
		p = p[k:]
		c, k, err := readVLI(p)
		if err != nil || c > 1<<62 {
			return nil, ErrCorrupt
		}
		p = p[k:]
		total += int64(c)
		if total > 1<<62 {
			return nil, ErrCorrupt
		}
		recs[i] = record{int64(u), int64(c)}
	}
	if len(p) > 3 {
		return nil, ErrCorrupt
	}
	for _, c := range p {
		if c != 0 {
			return nil, ErrCorrupt
		}
	}
	return recs, nil
}
