package opc

import (
	"archive/zip"
	"io"
	"sync"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// ErrTotal reports parts that together decompress past the total limit of a
// reader: see Total. It wraps ErrBudget, and so ErrTooLarge.
var ErrTotal = errs.Kind("opc: the parts of the file together decompress past MaxTotalSize", ErrBudget)

// Total limits what the parts read from one ZIP file may decompress to
// together. It counts the bytes that come out, not the sizes the file
// states. A part read again counts only for what it gives beyond the most
// read from it before, so each byte of the file counts once.
//
// A nil Total has no limit. A Total may be used by several goroutines; with
// a limit, they decompress one at a time, so that together they cannot pass
// it.
type Total struct {
	mu   sync.Mutex
	left int64
	read map[*zip.File]int64 // the most bytes read from each part
	err  error
}

// NewTotal returns a Total of limit bytes, or nil, which has no limit, for
// 0 or less.
func NewTotal(limit int64) *Total {
	if limit <= 0 {
		return nil
	}
	return &Total{left: limit, read: map[*zip.File]int64{}}
}

// Err returns ErrTotal once a part was refused, or nil.
func (t *Total) Err() error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

// Open opens a part. Reading past the total returns ErrTotal.
func (t *Total) Open(f *zip.File) (io.ReadCloser, error) {
	rc, err := f.Open()
	if err != nil || t == nil {
		return rc, err
	}
	return &totalReader{ReadCloser: rc, t: t, f: f}, nil
}

type totalReader struct {
	io.ReadCloser
	t   *Total
	f   *zip.File
	pos int64
	err error
}

func (r *totalReader) Read(p []byte) (int, error) {
	if r.err != nil || len(p) == 0 {
		return 0, r.err
	}
	t := r.t
	t.mu.Lock()
	defer t.mu.Unlock()
	again := max(t.read[r.f]-r.pos, 0) // counted before
	if again == 0 && t.left == 0 {
		// The part may end right here.
		var one [1]byte
		n, err := io.ReadFull(r.ReadCloser, one[:])
		if n > 0 {
			err = ErrTotal
			t.err = err
		}
		r.err = err
		return 0, err
	}
	if n := int64(len(p)); n > again && n-again > t.left {
		p = p[:again+t.left]
	}
	n, err := r.ReadCloser.Read(p)
	r.pos += int64(n)
	if more := r.pos - t.read[r.f]; more > 0 {
		t.left -= more
		t.read[r.f] = r.pos
	}
	return n, err
}
