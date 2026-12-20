// Package seekable gives random access to formats made of independently
// decodable segments, such as multi-block xz files and seekable zstd.
package seekable

import (
	"errors"
	"io"
	"sort"
	"sync"
)

// Segment is one independently decodable piece: its compressed bytes and
// the range of the uncompressed stream it produces.
type Segment struct {
	Off, Len       int64 // compressed
	UncOff, UncLen int64 // uncompressed
}

// ErrCorrupt reports a segment that decoded to the wrong length.
var ErrCorrupt = errors.New("seekable: segment size does not match the index")

// Reader implements io.ReaderAt and io.ReadSeeker over segments. It keeps
// the decoder of the segment read last, so sequential reads decode each
// segment once. ReadAt calls are serialized.
type Reader struct {
	segs []Segment
	open func(i int) (io.Reader, error)
	size int64

	mu     sync.Mutex
	off    int64 // Read/Seek position
	cur    io.Reader
	curSeg int
	curPos int64 // uncompressed position of cur within its segment
}

// New returns a Reader. Segments must be sorted, contiguous from
// uncompressed offset 0, and non-empty; open returns a decoder for
// segment i.
func New(segs []Segment, open func(i int) (io.Reader, error)) (*Reader, error) {
	var next int64
	for _, s := range segs {
		if s.UncOff != next || s.UncLen <= 0 || s.Len <= 0 || s.UncLen > 1<<62-next {
			return nil, errors.New("seekable: invalid segment table")
		}
		next += s.UncLen
	}
	return &Reader{segs: segs, open: open, size: next, curSeg: -1}, nil
}

// Size returns the uncompressed size.
func (r *Reader) Size() int64 { return r.size }

// Segments returns the number of segments.
func (r *Reader) Segments() int { return len(r.segs) }

// ReadAt implements io.ReaderAt.
func (r *Reader) ReadAt(p []byte, off int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.readAt(p, off)
}

func (r *Reader) readAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("seekable: negative offset")
	}
	n := 0
	for len(p) > 0 {
		if off >= r.size {
			return n, io.EOF
		}
		i := sort.Search(len(r.segs), func(i int) bool { return r.segs[i].UncOff+r.segs[i].UncLen > off })
		s := r.segs[i]
		within := off - s.UncOff
		if r.curSeg != i || r.curPos > within {
			r.drop()
			d, err := r.open(i)
			if err != nil {
				return n, err
			}
			r.cur, r.curSeg, r.curPos = d, i, 0
		}
		if skip := within - r.curPos; skip > 0 {
			m, err := io.CopyN(io.Discard, r.cur, skip)
			r.curPos += m
			if err != nil {
				r.drop()
				return n, segErr(err)
			}
		}
		k := int(min(int64(len(p)), s.UncLen-within))
		m, err := io.ReadFull(r.cur, p[:k])
		r.curPos += int64(m)
		n += m
		off += int64(m)
		p = p[m:]
		if err != nil {
			r.drop()
			return n, segErr(err)
		}
		if r.curPos == s.UncLen {
			// Read to the decoder's end so it verifies its checksum, and
			// make sure the segment holds no more data than the index says.
			var one [1]byte
			if m, err := io.ReadFull(r.cur, one[:]); m != 0 || err != io.EOF {
				r.drop()
				if err == nil || err == io.ErrUnexpectedEOF {
					err = ErrCorrupt
				}
				return n, err
			}
			r.drop()
		}
	}
	return n, nil
}

// drop forgets the current decoder, closing it if it is an io.Closer.
func (r *Reader) drop() {
	if c, ok := r.cur.(io.Closer); ok {
		c.Close()
	}
	r.cur, r.curSeg = nil, -1
}

// Close releases the current decoder.
func (r *Reader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.drop()
	return nil
}

func segErr(err error) error {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return ErrCorrupt
	}
	return err
}

// Read implements io.Reader.
func (r *Reader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.off >= r.size {
		return 0, io.EOF
	}
	if int64(len(p)) > r.size-r.off {
		p = p[:r.size-r.off]
	}
	n, err := r.readAt(p, r.off)
	r.off += int64(n)
	if err == io.EOF && n > 0 {
		err = nil
	}
	return n, err
}

// Seek implements io.Seeker.
func (r *Reader) Seek(offset int64, whence int) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch whence {
	case io.SeekCurrent:
		offset += r.off
	case io.SeekEnd:
		offset += r.size
	case io.SeekStart:
	default:
		return 0, errors.New("seekable: invalid whence")
	}
	if offset < 0 {
		return 0, errors.New("seekable: negative position")
	}
	r.off = offset
	return offset, nil
}
