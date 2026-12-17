package sevenzip

import (
	"errors"
	"io"
	"testing"
)

// issue453WS is an in-memory io.WriteSeeker that fails every Write after
// limit bytes and every Seek once failSeek is set.
type issue453WS struct {
	buf      []byte
	pos      int64
	limit    int
	failSeek bool
}

var errIssue453 = errors.New("disk full")

func (w *issue453WS) Write(p []byte) (int, error) {
	if len(w.buf)+len(p) > w.limit {
		return 0, errIssue453
	}
	if end := w.pos + int64(len(p)); end > int64(len(w.buf)) {
		w.buf = append(w.buf, make([]byte, end-int64(len(w.buf)))...)
	}
	copy(w.buf[w.pos:], p)
	w.pos += int64(len(p))
	return len(p), nil
}

func (w *issue453WS) Seek(off int64, whence int) (int64, error) {
	if w.failSeek {
		return 0, errIssue453
	}
	switch whence {
	case io.SeekStart:
		w.pos = off
	case io.SeekCurrent:
		w.pos += off
	case io.SeekEnd:
		w.pos = int64(len(w.buf)) + off
	}
	return w.pos, nil
}

// TestIssue453CloseErrorSticks checks that a Close that failed returns the
// same error when called again, instead of nil, which read as success.
func TestIssue453CloseErrorSticks(t *testing.T) {
	for _, tc := range []struct {
		name     string
		limit    int
		failSeek bool
	}{
		{"write", 40, false},
		{"seek", 1 << 20, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := &issue453WS{limit: 1 << 20}
			z, err := NewWriter(ws, nil)
			if err != nil {
				t.Fatal(err)
			}
			w, err := z.Create(&FileHeader{Name: "a.txt"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte("hello, hello, hello\n")); err != nil {
				t.Fatal(err)
			}
			ws.limit, ws.failSeek = tc.limit, tc.failSeek
			err1 := z.Close()
			if !errors.Is(err1, errIssue453) {
				t.Fatalf("first Close: %v, want %v", err1, errIssue453)
			}
			if err2 := z.Close(); err2 != err1 {
				t.Fatalf("second Close: %v, want %v", err2, err1)
			}
		})
	}
	// A Close that worked still returns nil again.
	ws := &issue453WS{limit: 1 << 20}
	z, err := NewWriter(ws, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatalf("second Close after success: %v", err)
	}
}
