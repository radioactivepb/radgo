package matroska

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"
)

// videoClusters builds a file without Cues: one VP8 track and n clusters,
// one second apart, each written by body after its Timestamp, which ts
// gives in milliseconds.
func videoClusters(n int, ts func(i int) uint64, body func(i int, w *ElementWriter)) []byte {
	var w ElementWriter
	w.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "matroska") })
	w.Master(idSegment, func(w *ElementWriter) {
		w.Master(idTracks, func(w *ElementWriter) {
			w.Master(idTrackEntry, func(w *ElementWriter) {
				w.Uint(idTrackNumber, 1)
				w.Uint(idTrackType, 1)
				w.String(idCodecID, "V_VP8")
			})
		})
		for i := range n {
			w.Master(idCluster, func(w *ElementWriter) {
				w.Uint(idTimestamp, ts(i))
				body(i, w)
			})
		}
	})
	return w.Buf
}

func second(i int) uint64 { return uint64(i) * 1000 }

type countReader struct {
	*bytes.Reader
	n int
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n += n
	return n, err
}

// TestSeekBackReadsOnce: going back for a key frame, a try does not read
// again what the try before found to have none (#149).
func TestSeekBackReadsOnce(t *testing.T) {
	const clusters, size = 200, 256 << 10
	b := videoClusters(clusters, second, func(i int, w *ElementWriter) {
		p := make([]byte, size)
		p[0] = 0x81
		if i == 0 {
			p[3] = 0x80
		}
		w.Bytes(idSimpleBlock, p)
	})
	c := &countReader{Reader: bytes.NewReader(b)}
	r, err := NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	c.n = 0
	if err := r.Seek(1, (clusters-1)*time.Second); err != nil {
		t.Fatal(err)
	}
	if p, err := r.ReadPacket(); err != nil || p.PTS != 0 || !p.Key {
		t.Fatalf("got %d ms, key %v, %v; want the key frame at 0", p.PTS, p.Key, err)
	}
	// The scan reads a buffer per cluster (a quarter of the file here),
	// and going back reads the file once.
	if limit := len(b) * 3 / 2; c.n > limit {
		t.Errorf("Seek read %d bytes of a %d byte file, want at most %d", c.n, len(b), limit)
	}
}

// TestSeekKeyBeforeDamage: Seek keeps a key frame it found before damage,
// and ReadPacket reports the damage after the packets before it (#149).
func TestSeekKeyBeforeDamage(t *testing.T) {
	for name, tc := range map[string]struct {
		damaged  int // the cluster that ends in damage
		clusters int
	}{
		"in the target cluster": {0, 1},
		"going back":            {0, 3},
	} {
		b := videoClusters(tc.clusters, second, func(i int, w *ElementWriter) {
			flags := byte(0)
			if i == 0 {
				flags = 0x80
			}
			w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, flags, 'x'})
			w.Bytes(idSimpleBlock, []byte{0x81, 0, 100, 0, 'y'})
			if i == tc.damaged {
				w.Buf = append(w.Buf, 0, 0, 0, 0) // not an element ID
			}
		})
		r := openMKV(t, b)
		if err := r.Seek(1, time.Duration(tc.clusters)*time.Second); err != nil {
			t.Errorf("%s: Seek: %v", name, err)
			continue
		}
		for _, want := range []int64{0, 100} {
			if p, err := r.ReadPacket(); err != nil || p.PTS != want {
				t.Fatalf("%s: got %d ms, %v; want %d ms", name, p.PTS, err, want)
			}
		}
		if _, err := r.ReadPacket(); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: after the packets: %v, want ErrFormat", name, err)
		}
	}
}

// TestSeekHugeTimestamp: without Cues, one cluster with a damaged, too
// large Timestamp does not hide the clusters after it, also when Seek goes
// back over it for a key frame (#149).
func TestSeekHugeTimestamp(t *testing.T) {
	const clusters = 24
	for _, bad := range []int{0, 1, 5, 12, clusters - 2, clusters - 1} {
		for _, gop := range []int{1, 3, 6, 11, clusters} {
			key := func(i int) bool { return i%gop == 0 }
			b := videoClusters(clusters, func(i int) uint64 {
				if i == bad {
					return 1 << 40
				}
				return second(i)
			}, func(i int, w *ElementWriter) {
				flags := byte(0)
				if key(i) {
					flags = 0x80
				}
				w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, flags, 'x'})
			})
			r := openMKV(t, b)
			for i := range clusters {
				k := i // the last key frame at or before i with a good time
				for k >= 0 && (!key(k) || k == bad) {
					k--
				}
				if k < 0 {
					continue
				}
				if err := r.Seek(1, time.Duration(i)*time.Second); err != nil {
					t.Fatal(err)
				}
				if p, err := r.ReadPacket(); err != nil || p.PTS != int64(second(k)) {
					t.Errorf("bad cluster %d, a key frame every %d: Seek to %d s gives %d ms, want %d s, %v", bad, gop, i, p.PTS, k, err)
				}
			}
		}
	}
}

// TestSeekSmallTimestamp: a damaged, too small Timestamp right after the
// first cluster past the target is not taken for the target's cluster.
func TestSeekSmallTimestamp(t *testing.T) {
	b := videoClusters(12, func(i int) uint64 {
		if i == 6 {
			return 0
		}
		return second(i)
	}, func(i int, w *ElementWriter) {
		w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, 0x80, 'x'})
	})
	r := openMKV(t, b)
	if err := r.Seek(1, 4500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if p, err := r.ReadPacket(); err != nil || p.PTS != 4000 {
		t.Errorf("got %d ms, %v; want 4000", p.PTS, err)
	}
}

// TestSeekStopsPastTarget: without Cues, the scan still ends soon after
// the target, not at the end of the file.
func TestSeekStopsPastTarget(t *testing.T) {
	const clusters, size = 200, 256 << 10
	b := videoClusters(clusters, second, func(i int, w *ElementWriter) {
		p := make([]byte, size)
		p[0], p[3] = 0x81, 0x80
		w.Bytes(idSimpleBlock, p)
	})
	c := &countReader{Reader: bytes.NewReader(b)}
	r, err := NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	c.n = 0
	if err := r.Seek(1, 10*time.Second); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if c.n > 20*size {
		t.Errorf("Seek to cluster 10 of %d read %d bytes", clusters, c.n)
	}
}
