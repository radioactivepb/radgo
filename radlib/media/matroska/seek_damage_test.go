package matroska

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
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

// TestSeekBackHugeBlocks: going back, a block that claims to reach past
// the clusters still to look at is not read, once per cluster (#149).
func TestSeekBackHugeBlocks(t *testing.T) {
	const clusters, claim = 512, 4 << 20
	for name, id := range map[string]byte{"SimpleBlock": 0xA3, "BlockGroup": 0xA0} {
		b := videoClusters(clusters, second, func(i int, w *ElementWriter) {
			if i < clusters/2 {
				w.Buf = append(w.Buf, id, 0x10|claim>>24, claim>>16&0xff, claim>>8&0xff, claim&0xff)
				return
			}
			w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, 0, 'x'})
		})
		b = append(b, make([]byte, claim+1<<20)...)
		c := &countReader{Reader: bytes.NewReader(b)}
		r, err := NewReader(c)
		if err != nil {
			t.Fatal(err)
		}
		c.n = 0
		if err := r.Seek(1, (clusters-1)*time.Second); err != nil {
			t.Fatal(err)
		}
		// A buffer of 64 KiB per cluster at most, and no block.
		if limit := clusters * 64 << 10; c.n > limit {
			t.Errorf("%s: Seek read %d bytes of a %d byte file, want at most %d", name, c.n, len(b), limit)
		}
		if p, err := r.ReadPacket(); err != nil || p.PTS != second64(clusters-1) {
			t.Errorf("%s: got %d ms, %v; want the target", name, p.PTS, err)
		}
	}
}

// TestSeekBackUndecodableDamage: going back, a block of an undecodable
// track that reaches past the clusters still to look at is damage as any
// other, and no key frame before it is taken (#149).
func TestSeekBackUndecodableDamage(t *testing.T) {
	const clusters = 6
	var w ElementWriter
	w.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "matroska") })
	w.Master(idSegment, func(w *ElementWriter) {
		w.Master(idTracks, func(w *ElementWriter) {
			for i, codec := range []string{"V_VP8", "A_OPUS"} {
				w.Master(idTrackEntry, func(w *ElementWriter) {
					w.Uint(idTrackNumber, uint64(i+1))
					w.Uint(idTrackType, uint64(i+1))
					w.String(idCodecID, codec)
					if i == 1 {
						w.Master(idContentEncodings, func(w *ElementWriter) {
							w.Master(idContentEncoding, func(w *ElementWriter) {
								w.Master(idContentCompression, func(w *ElementWriter) {
									w.Uint(idContentCompAlgo, 1) // bzlib
								})
							})
						})
					}
				})
			}
		})
		for i := range clusters {
			w.Master(idCluster, func(w *ElementWriter) {
				w.Uint(idTimestamp, second(i))
				if i == 0 {
					w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, 0x80, 'k'})
				}
				w.Bytes(idSimpleBlock, []byte{0x81, 0, 1, 0, 'x'})
				if i == clusters-2 {
					// It ends in the middle of the target's block.
					w.Buf = append(w.Buf, 0xA3, 0x80|18, 0x82, 0, 0, 0)
				}
			})
		}
	})
	r := openMKV(t, w.Buf)
	if r.TrackErr(2) == nil {
		t.Fatal("track 2 can be decoded")
	}
	if err := r.Seek(1, (clusters-1)*time.Second+time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for {
		p, err := r.ReadPacket()
		var te *TrackError
		if errors.As(err, &te) {
			continue
		}
		if err != nil || p.PTS > second64(clusters-1)+1 {
			t.Fatalf("got %d ms, %v before the target", p.PTS, err)
		}
		if p.PTS == second64(clusters-1)+1 {
			break
		}
	}
}

// damagedVideo builds a file of videoClusters with two packets in each
// cluster, at its time and 100 ms later. key tells which clusters begin
// with a key frame, and the clusters in damaged end in junk.
func damagedVideo(n int, key func(i int) bool, junk []byte, damaged ...int) []byte {
	return videoClusters(n, second, func(i int, w *ElementWriter) {
		flags := byte(0)
		if key(i) {
			flags = 0x80
		}
		w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, flags, 'x'})
		w.Bytes(idSimpleBlock, []byte{0x81, 0, 100, 0, 'y'})
		if slices.Contains(damaged, i) {
			w.Buf = append(w.Buf, junk...)
		}
	})
}

// readFrom reads the packets of the clusters from first to n-1 of a
// damagedVideo file.
func readFrom(t *testing.T, r *Reader, first, n int) error {
	t.Helper()
	for i := first; i < n; i++ {
		for _, want := range []int64{second64(i), second64(i) + 100} {
			p, err := r.ReadPacket()
			if err != nil || p.PTS != want {
				return fmt.Errorf("got %d ms, %v; want %d ms", p.PTS, err, want)
			}
		}
	}
	return nil
}

func second64(i int) int64 { return int64(second(i)) }

// TestSeekKeyBeforeDamage: Seek keeps a key frame it found before damage
// in the target's cluster, and ReadPacket reports the damage after the
// packets before it (#149).
func TestSeekKeyBeforeDamage(t *testing.T) {
	b := damagedVideo(1, func(int) bool { return true }, []byte{0, 0, 0, 0}, 0)
	r := openMKV(t, b)
	if err := r.Seek(1, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := readFrom(t, r, 0, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadPacket(); !errors.Is(err, ErrFormat) {
		t.Errorf("after the packets: %v, want ErrFormat", err)
	}
}

// TestSeekBackAtDamage: going back, Seek takes no key frame from before
// damage, so the target stays reachable, but takes one from after it, as
// with key frames at 0 and 7 s, cluster 6 damaged and a Seek to 9 s (#149).
func TestSeekBackAtDamage(t *testing.T) {
	const clusters = 12
	for name, junk := range map[string][]byte{
		"no element ID":   {0, 0, 0, 0},
		"unknown size":    {0xEC, 0xFF},
		"past the file":   {0xEC, 0x01, 0, 0, 0, 0x10, 0, 0, 0},
		"past the blocks": {0xA3, 0x01, 0, 0, 0, 0x10, 0, 0, 0},
	} {
		// k is a second key frame besides the first, d and e are damaged.
		for k := range clusters {
			for d := range clusters {
				for e := d; e < clusters; e++ {
					b := damagedVideo(clusters, func(i int) bool { return i == 0 || i == k }, junk, d, e)
					r := openMKV(t, b)
					for s := e + 1; s < clusters; s++ {
						want := 0 // the cluster Seek lands on
						if k <= s {
							want = k
						}
						if want <= e {
							want = s // no key frame after the damage
						}
						if err := r.Seek(1, time.Duration(s)*time.Second); err != nil {
							t.Fatalf("%s, key %d, damage %d and %d: Seek to %d s: %v", name, k, d, e, s, err)
						}
						if err := readFrom(t, r, want, clusters); err != nil {
							t.Fatalf("%s, key %d, damage %d and %d: Seek to %d s: %v", name, k, d, e, s, err)
						}
					}
				}
			}
		}
	}
}

// TestSeekSkippingDamage: junk that makes reading skip into the next
// cluster, with or without an error, never keeps the target from being
// reached (#149).
func TestSeekSkippingDamage(t *testing.T) {
	const clusters = 12
	for size := range byte(100) {
		for d := range clusters {
			// A Void element of size bytes.
			b := damagedVideo(clusters, func(i int) bool { return i == 0 || i == 7 }, []byte{0xEC, 0x80 | size}, d)
			r := openMKV(t, b)
			for s := d + 1; s < clusters; s++ {
				if err := r.Seek(1, time.Duration(s)*time.Second); err != nil {
					continue // damage that Seek meets before the target
				}
				for {
					p, err := r.ReadPacket()
					if err != nil || p.PTS > second64(s) {
						// The skip may swallow the target itself.
						if readsTo(t, b, second64(s)) {
							t.Errorf("Void of %d in cluster %d: Seek to %d s: got %d ms, %v", size, d, s, p.PTS, err)
						}
						break
					}
					if p.PTS == second64(s) {
						break
					}
				}
			}
		}
	}
}

// readsTo reports whether reading b from the start gets to the packet at ms.
func readsTo(t *testing.T, b []byte, ms int64) bool {
	r := openMKV(t, b)
	for {
		p, err := r.ReadPacket()
		if err != nil {
			return false
		}
		if p.PTS == ms {
			return true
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

// seekPastDamage seeks to 15 s in a file of 16 clusters, with cluster 2
// damaged at its end and a key frame in cluster 7. body writes the blocks
// of the clusters before that one.
func seekPastDamage(t *testing.T, body func(i int, w *ElementWriter)) {
	t.Helper()
	const clusters, damaged, key = 16, 2, 7
	b := videoClusters(clusters, second, func(i int, w *ElementWriter) {
		switch {
		case i < key:
			body(i, w)
		case i == key:
			w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, 0x80, 'k'})
		default:
			w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, 0, 'x'})
		}
		if i == damaged {
			w.Buf = append(w.Buf, 0, 0, 0, 0)
		}
	})
	r, err := NewReaderOptions(bytes.NewReader(b), &ReaderOptions{MaxPacket: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Seek(1, (clusters-1)*time.Second); err != nil {
		t.Fatal(err)
	}
	if p, err := r.ReadPacket(); err != nil || p.PTS != second64(key) || !p.Key {
		t.Errorf("got %d ms, key %v, %v; want the key frame at %d ms", p.PTS, p.Key, err, second64(key))
	}
}

// TestSeekBackDamageBytes: going back, the bytes of packets dropped at
// damage do not count towards the bound of those held (#149).
func TestSeekBackDamageBytes(t *testing.T) {
	old := minAlign
	minAlign = 1 << 20
	defer func() { minAlign = old }()
	seekPastDamage(t, func(i int, w *ElementWriter) {
		// A block counts twice, as element and as packet: 900 KiB up to
		// the damage and 400 KiB from there to the key frame.
		size := 150 << 10
		if i > 2 {
			size = 50 << 10
		}
		p := make([]byte, size)
		p[0] = 0x81
		w.Bytes(idSimpleBlock, p)
	})
}

// TestSeekBackDamagePackets: going back, packets dropped at damage do not
// count towards the 1<<14 that alignKey takes (#149).
func TestSeekBackDamagePackets(t *testing.T) {
	seekPastDamage(t, func(i int, w *ElementWriter) {
		n := 5400 // 16200 up to the damage
		if i > 2 {
			n = 100
		}
		for range n {
			w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, 0, 'x'})
		}
	})
}

// TestSeekBackManyDamaged: with damage in every cluster of the longest
// try, where the bounds of alignKey start anew each time, going back
// still reads the file once at most (#149).
func TestSeekBackManyDamaged(t *testing.T) {
	old := minAlign
	minAlign = 1 << 20
	defer func() { minAlign = old }()
	// The last try takes the clusters before 128; damage in a later one
	// would end the search before it.
	const clusters, key, size = 256, 127, 256 << 10
	b := videoClusters(clusters, second, func(i int, w *ElementWriter) {
		p := make([]byte, size)
		p[0] = 0x81
		if i == key {
			p[3] = 0x80
		}
		w.Bytes(idSimpleBlock, p)
		if i < key {
			w.Buf = append(w.Buf, 0, 0, 0, 0)
		}
	})
	c := &countReader{Reader: bytes.NewReader(b)}
	r, err := NewReaderOptions(c, &ReaderOptions{MaxPacket: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	c.n = 0
	if err := r.Seek(1, (clusters-1)*time.Second); err != nil {
		t.Fatal(err)
	}
	// As in TestSeekBackReadsOnce.
	if limit := len(b) * 3 / 2; c.n > limit {
		t.Errorf("Seek read %d bytes of a %d byte file, want at most %d", c.n, len(b), limit)
	}
	// The key frame after all the damage shows that it was all read.
	if p, err := r.ReadPacket(); err != nil || p.PTS != second64(key) || !p.Key {
		t.Errorf("got %d ms, key %v, %v; want the key frame at %d ms", p.PTS, p.Key, err, second64(key))
	}
}
