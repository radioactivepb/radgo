package matroska

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/iotest"
	"time"
)

type seekCounter struct {
	countReader
	seeks int
}

func (s *seekCounter) Seek(off int64, whence int) (int64, error) {
	s.seeks++
	return s.countReader.Seek(off, whence)
}

// TestSeekTinyClusters: the scan of a file without Cues steps back a few
// bytes in most tiny clusters, which must not read the buffer again each
// time (#184).
func TestSeekTinyClusters(t *testing.T) {
	const clusters = 50000
	for name, cluster := range map[string][]byte{
		"size 0":                 {0x1F, 0x43, 0xB6, 0x75, 0x80},
		"size 0, then Timestamp": {0x1F, 0x43, 0xB6, 0x75, 0x80, 0xE7, 0x81, 0},
		"no Timestamp":           {0x1F, 0x43, 0xB6, 0x75, 0x86, 0xA3, 0x84, 0x81, 0, 0, 0},
		"unknown size":           {0x1F, 0x43, 0xB6, 0x75, 0xFF, 0xE7, 0x81, 0},
		"unknown size, empty":    {0x1F, 0x43, 0xB6, 0x75, 0xFF},
	} {
		t.Run(name, func(t *testing.T) {
			b := videoClusters(0, second, nil)
			// The Segment is given an unknown size, to hold what follows.
			var w ElementWriter
			w.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "matroska") })
			n := len(w.Buf)
			_, l, _ := vint(b[n+4:])
			b = append(append(append([]byte(nil), b[:n+4]...), 0xFF), b[n+4+l:]...)
			b = append(b, bytes.Repeat(cluster, clusters)...)
			c := &seekCounter{countReader: countReader{Reader: bytes.NewReader(b)}}
			r, err := NewReader(c)
			if err != nil {
				t.Fatal(err)
			}
			c.n, c.seeks = 0, 0
			if err := r.Seek(1, time.Hour); err != nil {
				t.Fatal(err)
			}
			// The scan, the last cluster and, as there is no key frame,
			// going back over the clusters before it.
			if limit := 3*len(b) + 1<<20; c.n > limit {
				t.Errorf("Seek read %d bytes of a %d byte file, want at most %d", c.n, len(b), limit)
			}
			if c.seeks > 64 {
				t.Errorf("Seek called the source's Seek %d times, want at most 64", c.seeks)
			}
		})
	}
}

// TestSeekToBack: a short step back uses the buffer of a seekable source;
// a stream still refuses it, and after a read error the source is sought.
func TestSeekToBack(t *testing.T) {
	b := make([]byte, 1<<20)
	for i := range b {
		b[i] = byte(i % 251)
	}
	b[20], b[21] = 0xEC, 0x80 // an element header, for Next
	read := func(er *ElementReader, off int64, n int) {
		t.Helper()
		p := make([]byte, n)
		if err := er.ReadFull(p); err != nil || !bytes.Equal(p, b[off:off+int64(n)]) {
			t.Fatalf("read of %d at %d: %x, %v", n, off, p, err)
		}
	}
	back := func(er *ElementReader, off int64) {
		t.Helper()
		if err := er.SeekTo(off); err != nil {
			t.Fatal(err)
		}
	}

	c := &seekCounter{countReader: countReader{Reader: bytes.NewReader(b)}}
	er := NewElementReader(c)
	c.seeks = 0
	for off := int64(0); off < 200<<10; off += 7 {
		read(er, off, 20)
		back(er, off+7)
	}
	if c.seeks != 0 || c.n > len(b) {
		t.Errorf("%d seeks and %d bytes read", c.seeks, c.n)
	}
	// Past what is kept, and after a read too long to be kept.
	read(er, er.Pos(), 100)
	back(er, er.Pos()-100)
	read(er, er.Pos(), 100<<10)
	back(er, er.Pos()-4)
	read(er, er.Pos(), 4)
	if c.seeks != 2 {
		t.Errorf("%d seeks, want 2", c.seeks)
	}

	er = NewElementReader(iotest.OneByteReader(bytes.NewReader(b)))
	read(er, 0, 20)
	if err := er.SeekTo(10); err == nil {
		t.Error("stepped back in a stream")
	}
	read(er, 20, 20)

	// A stream that is a bufio.Reader of the caller loses just what is read.
	br := bufio.NewReaderSize(struct{ io.Reader }{bytes.NewReader(b)}, 64<<10)
	er = NewElementReader(br)
	read(er, 0, 20)
	if _, err := er.Next(); err != nil {
		t.Fatal(err)
	}
	if c, err := br.ReadByte(); err != nil || c != b[er.Pos()] {
		t.Errorf("the caller's next byte: %d, %v; want %d", c, err, b[er.Pos()])
	}

	bad := errors.New("bad sector")
	f := &failOnce{seekCounter: seekCounter{countReader: countReader{Reader: bytes.NewReader(b)}}}
	er = NewElementReader(f)
	read(er, 0, 20)
	f.err, f.seeks = bad, 0
	if err := er.ReadFull(make([]byte, 100<<10)); err != bad {
		t.Fatalf("got %v", err)
	}
	pos := er.Pos()
	read(er, pos, 8)
	back(er, pos)
	read(er, pos, 8)
	if f.seeks != 1 {
		t.Errorf("after an error: %d seeks, want 1", f.seeks)
	}
}

// failOnce returns err from its next Read.
type failOnce struct {
	seekCounter
	err error
}

func (f *failOnce) Read(p []byte) (int, error) {
	if err := f.err; err != nil {
		f.err = nil
		return 0, err
	}
	return f.seekCounter.Read(p)
}

var _ io.ReadSeeker = (*failOnce)(nil)
