package zstd

import (
	"encoding/binary"
	"errors"
	"io"

	"git.radon.win/radon/radlib-go/v2/compress/internal/seekable"
	"git.radon.win/radon/radlib-go/v2/hash/xxhash"
)

// The seekable format (zstd's contrib/seekable_format) is a series of
// independent frames followed by a skippable frame holding a seek table,
// so that any range can be decoded starting from the frame holding it.
// Readers that do not know the format decode it as ordinary zstd.

const (
	seekableMagic  = 0x8F92EAB1
	seekTableMagic = 0x184D2A5E // a skippable frame magic
	seekFooterSize = 9
	// SeekableMaxFrames is the most frames a seek table may list.
	SeekableMaxFrames = 0x8000000
)

// ErrSeekTable reports a missing or invalid seek table.
var ErrSeekTable = errors.New("zstd: no valid seek table")

// SeekableWriter writes the seekable format: it cuts the input into
// frames of FrameSize uncompressed bytes and appends the seek table on
// Close.
type SeekableWriter struct {
	w         io.Writer
	opt       WriterOptions
	frameSize int
	buf       []byte
	entries   []seekEntry
	err       error
	closed    bool
}

type seekEntry struct {
	comp, unc uint32
	sum       uint32
}

// NewSeekableWriter returns a SeekableWriter. frameSize is the
// uncompressed size of each frame, at most 1 GiB; smaller frames make
// random access cheaper and compression worse (64 KiB to 1 MiB is
// typical). opt may be nil.
func NewSeekableWriter(w io.Writer, frameSize int, opt *WriterOptions) (*SeekableWriter, error) {
	if frameSize <= 0 || frameSize > 1<<30 {
		return nil, errors.New("zstd: seekable frame size must be 1 byte to 1 GiB")
	}
	z := &SeekableWriter{w: w, frameSize: frameSize}
	if opt != nil {
		z.opt = *opt
	}
	if _, err := Encode(nil, &z.opt); err != nil {
		return nil, err
	}
	return z, nil
}

// Write implements io.Writer.
func (z *SeekableWriter) Write(p []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	if z.closed {
		return 0, errors.New("zstd: write after close")
	}
	n := len(p)
	for len(p) > 0 {
		k := min(len(p), z.frameSize-len(z.buf))
		z.buf = append(z.buf, p[:k]...)
		p = p[k:]
		if len(z.buf) == z.frameSize {
			if z.err = z.frame(); z.err != nil {
				return n - len(p), z.err
			}
		}
	}
	return n, nil
}

func (z *SeekableWriter) frame() error {
	if len(z.entries) == SeekableMaxFrames {
		return errors.New("zstd: too many seekable frames")
	}
	out, err := Encode(z.buf, &z.opt)
	if err != nil {
		return err
	}
	if uint64(len(out)) > 1<<32-1 {
		return errors.New("zstd: frame too large for the seek table")
	}
	if _, err := z.w.Write(out); err != nil {
		return err
	}
	z.entries = append(z.entries, seekEntry{uint32(len(out)), uint32(len(z.buf)), uint32(xxhash.Sum64(z.buf, 0))})
	z.buf = z.buf[:0]
	return nil
}

// Close writes the last frame and the seek table. It does not close the
// underlying writer.
func (z *SeekableWriter) Close() error {
	if z.closed {
		return z.err
	}
	z.closed = true
	if z.err != nil {
		return z.err
	}
	if len(z.buf) > 0 {
		if z.err = z.frame(); z.err != nil {
			return z.err
		}
	}
	size := len(z.entries)*12 + seekFooterSize
	t := make([]byte, 0, 8+size)
	t = binary.LittleEndian.AppendUint32(t, seekTableMagic)
	t = binary.LittleEndian.AppendUint32(t, uint32(size))
	for _, e := range z.entries {
		t = binary.LittleEndian.AppendUint32(t, e.comp)
		t = binary.LittleEndian.AppendUint32(t, e.unc)
		t = binary.LittleEndian.AppendUint32(t, e.sum)
	}
	t = binary.LittleEndian.AppendUint32(t, uint32(len(z.entries)))
	t = append(t, 0x80) // checksums present
	t = binary.LittleEndian.AppendUint32(t, seekableMagic)
	_, z.err = z.w.Write(t)
	return z.err
}

// SeekableReader gives random access to a seekable zstd file. It
// implements io.ReaderAt, io.ReadSeeker and io.Closer. Its methods may be
// called from several goroutines; they run one at a time. Read and Seek
// share one position.
type SeekableReader struct {
	r *seekable.Reader
}

// Read reads uncompressed bytes from the current position, decoding
// frames as needed, and returns io.EOF at the end of the data.
func (z *SeekableReader) Read(p []byte) (int, error) { return z.r.Read(p) }

// ReadAt reads len(p) uncompressed bytes from offset off, independent of
// the position Read and Seek use. It returns io.EOF if fewer bytes
// remain. ReadAt calls are serialized, so the source is never read
// concurrently, and the decoder of the frame read last is kept, so
// reading forward decodes each frame once; reading backward within a
// frame decodes it again from its start.
func (z *SeekableReader) ReadAt(p []byte, off int64) (int, error) { return z.r.ReadAt(p, off) }

// Seek sets the position for the next Read, in uncompressed bytes, as
// io.Seeker does. Seeking past the end is allowed; Read there returns
// io.EOF. Nothing is decoded until the next Read.
func (z *SeekableReader) Seek(offset int64, whence int) (int64, error) {
	return z.r.Seek(offset, whence)
}

// Close releases the open frame decoder. It does not close the source.
// The reader stays usable: a later read opens a decoder again.
func (z *SeekableReader) Close() error { return z.r.Close() }

// Size returns the uncompressed size in bytes.
func (z *SeekableReader) Size() int64 { return z.r.Size() }

// Segments returns the number of non-empty frames, the units that are
// decoded independently.
func (z *SeekableReader) Segments() int { return z.r.Segments() }

// NewSeekableReader reads the seek table at the end of the size bytes of
// ra. Frames are decoded on demand, with dicts if they need one; per-frame
// checksums in the table are verified when a frame is read to its end.
func NewSeekableReader(ra io.ReaderAt, size int64, dicts ...*Dict) (*SeekableReader, error) {
	return newSeekableReader(ra, size, maxWindowSize, dicts)
}

// NewSeekableReaderOptions is NewSeekableReader with the window limit and
// dictionaries in opt; a nil opt is the zero ReaderOptions. It reads the
// seek table at once and fails if opt is invalid (MaxWindow out of
// range), with ErrSeekTable for a missing or malformed table, or with an
// error from ra.
//
// Frames are decoded on demand. Reading from one whose window exceeds
// opt.MaxWindow (for a Single_Segment frame, as NewSeekableWriter
// writes, its decompressed size) fails with an error matching
// ErrWindowTooLarge. Other read errors are those NewReaderOptions lists,
// plus ErrChecksum for a seek-table checksum mismatch.
//
// ra, opt.Dicts and its dictionaries are kept, not copied, for the
// reader's lifetime; opt itself is not. Calls are serialized, so ra is
// never read concurrently; Read and Seek share one position, so
// goroutines that both use it must agree on its order. Close releases the
// open frame decoder. The window
// limit bounds the memory that decoder keeps, not the size of what is
// read.
func NewSeekableReaderOptions(ra io.ReaderAt, size int64, opt *ReaderOptions) (*SeekableReader, error) {
	mw, err := opt.maxWindow()
	if err != nil {
		return nil, err
	}
	return newSeekableReader(ra, size, mw, opt.dicts())
}

func newSeekableReader(ra io.ReaderAt, size int64, maxWindow int, dicts []*Dict) (*SeekableReader, error) {
	if size < 8+seekFooterSize {
		return nil, ErrSeekTable
	}
	var f [seekFooterSize]byte
	if _, err := ra.ReadAt(f[:], size-seekFooterSize); err != nil {
		return nil, err
	}
	if binary.LittleEndian.Uint32(f[5:]) != seekableMagic || f[4]&0x7C != 0 {
		return nil, ErrSeekTable
	}
	n := int64(binary.LittleEndian.Uint32(f[:]))
	hasSum := f[4]&0x80 != 0
	esize := int64(8)
	if hasSum {
		esize = 12
	}
	tsize := n * esize
	if n > SeekableMaxFrames || tsize+seekFooterSize+8 > size {
		return nil, ErrSeekTable
	}
	t := make([]byte, 8+tsize)
	if _, err := ra.ReadAt(t, size-seekFooterSize-tsize-8); err != nil {
		return nil, err
	}
	if binary.LittleEndian.Uint32(t) != seekTableMagic || int64(binary.LittleEndian.Uint32(t[4:])) != tsize+seekFooterSize {
		return nil, ErrSeekTable
	}
	t = t[8:]
	var segs []seekable.Segment
	var sums []uint32
	var off, unc int64
	limit := size - seekFooterSize - tsize - 8
	for i := int64(0); i < n; i++ {
		e := t[i*esize:]
		c := int64(binary.LittleEndian.Uint32(e))
		u := int64(binary.LittleEndian.Uint32(e[4:]))
		if c == 0 || off+c > limit {
			return nil, ErrSeekTable
		}
		if u > 0 {
			segs = append(segs, seekable.Segment{Off: off, Len: c, UncOff: unc, UncLen: u})
			if hasSum {
				sums = append(sums, binary.LittleEndian.Uint32(e[8:]))
			}
		}
		off += c
		unc += u
	}
	if off != limit {
		return nil, ErrSeekTable
	}
	r, err := seekable.New(segs, func(i int) (io.Reader, error) {
		s := segs[i]
		d := newReader(io.NewSectionReader(ra, s.Off, s.Len), maxWindow, dicts)
		if !hasSum {
			return d, nil
		}
		return &sumReader{r: d, want: sums[i], h: xxhash.New64(0)}, nil
	})
	if err != nil {
		return nil, ErrSeekTable
	}
	return &SeekableReader{r: r}, nil
}

// sumReader checks a frame's seek-table checksum at its end.
type sumReader struct {
	r    io.ReadCloser
	h    *xxhash.Digest64
	want uint32
}

func (s *sumReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.h.Write(p[:n])
	if err == io.EOF && uint32(s.h.Sum64()) != s.want {
		return n, ErrChecksum
	}
	return n, err
}

func (s *sumReader) Close() error { return s.r.Close() }
