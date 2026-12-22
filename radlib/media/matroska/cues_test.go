package matroska

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// buildManyCues assembles a file with one subtitle track and elems Cues
// elements of per CuePoints each, before the first Cluster, or after it
// when after is set. Cue times cycle through 0..250.
func buildManyCues(elems, per int, after bool) []byte {
	var w ElementWriter
	w.Master(idEBML, func(w *ElementWriter) {
		w.String(idDocType, "matroska")
	})
	w.Master(idSegment, func(w *ElementWriter) {
		w.Master(idTracks, func(w *ElementWriter) {
			w.Master(idTrackEntry, func(w *ElementWriter) {
				w.Uint(idTrackNumber, 1)
				w.Uint(idTrackType, 0x11)
				w.String(idCodecID, "S_TEXT/UTF8")
			})
		})
		cluster := func() {
			w.Master(idCluster, func(w *ElementWriter) {
				w.Uint(idTimestamp, 0)
				w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, 0x80, 'x'})
			})
		}
		if after {
			cluster()
		}
		tm := uint64(0)
		for i := 0; i < elems; i++ {
			w.Master(idCues, func(w *ElementWriter) {
				for j := 0; j < per; j++ {
					w.Master(idCuePoint, func(w *ElementWriter) {
						w.Uint(idCueTime, tm%251)
						w.Master(idCueTrackPositions, func(w *ElementWriter) {
							w.Uint(idCueTrack, 1)
							w.Uint(idCueClusterPosition, 0)
						})
					})
					tm++
				}
			})
		}
		if !after {
			cluster()
		}
	})
	return w.Buf
}

// TestManyCuesElements: the cues of many Cues elements are sorted once,
// not once per element (security R3: 100,000 one-cue elements, 1.8 MB,
// took 70 s), and the result is ordered by time, stable.
func TestManyCuesElements(t *testing.T) {
	const n = 100000
	b := buildManyCues(n, 1, false)
	start := time.Now()
	r := openMKV(t, b)
	t.Logf("%d Cues elements, %d bytes: %v", n, len(b), time.Since(start))
	if r.cueSorts != 1 {
		t.Errorf("cues sorted %d times, want 1", r.cueSorts)
	}
	if len(r.cues) != n {
		t.Fatalf("%d cues, want %d", len(r.cues), n)
	}
	for i := 1; i < n; i++ {
		if r.cues[i].time < r.cues[i-1].time {
			t.Fatalf("cue %d out of order", i)
		}
	}
}

// TestMaxCues: maxCues entries load, across Cues elements and within
// one CuePoint; one more fails NewReader with ErrTooLarge.
func TestMaxCues(t *testing.T) {
	if DefaultMaxCues != 1<<21 || maxCues != DefaultMaxCues {
		t.Fatalf("DefaultMaxCues = %d, maxCues = %d, want %d", DefaultMaxCues, maxCues, 1<<21)
	}
	defer func(v int) { maxCues = v }(maxCues)
	maxCues = 1000
	if r := openMKV(t, buildManyCues(10, 100, false)); len(r.cues) != 1000 {
		t.Fatalf("%d cues, want 1000", len(r.cues))
	}
	for _, b := range [][]byte{buildManyCues(1001, 1, false), buildManyCues(1, 1001, false)} {
		_, err := NewReader(bytes.NewReader(b))
		if !errors.Is(err, ErrTooLarge) {
			t.Fatalf("1001 cues: err = %v, want ErrTooLarge", err)
		}
		if want := "matroska: more than 1000 cues: element too large"; err.Error() != want {
			t.Errorf("error %q, want %q", err, want)
		}
	}
	// One CuePoint with many positions stops at the cap too.
	var w ElementWriter
	w.Master(idCuePoint, func(w *ElementWriter) {
		for i := 0; i < 5000; i++ {
			w.Master(idCueTrackPositions, func(w *ElementWriter) {
				w.Uint(idCueTrack, 1)
				w.Uint(idCueClusterPosition, 0)
			})
		}
	})
	r := Reader{maxCues: maxCues}
	if err := r.parseCues(w.Buf); !errors.Is(err, ErrTooLarge) || r.cues != nil {
		t.Errorf("5000 positions in one CuePoint: %v, %d cues kept", err, len(r.cues))
	}
}

// TestMaxCuesAfterClusters: too many cues found while reading packets
// drop the index without ending the stream.
func TestMaxCuesAfterClusters(t *testing.T) {
	defer func(v int) { maxCues = v }(maxCues)
	maxCues = 1000
	r := openMKV(t, buildManyCues(1, 1001, true))
	n := 0
	for {
		_, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("ReadPacket: %v", err)
		}
		n++
	}
	if n != 1 || !r.cuesRead || r.cues != nil {
		t.Errorf("%d packets, cuesRead %v, %d cues; want 1, true, 0", n, r.cuesRead, len(r.cues))
	}
}

// TestRawCodecPrivateBudget: CodecPrivate stored without encoding is
// charged to the same budget as decoded CodecPrivate (1024 tracks x
// 1 MiB retained 1 GiB); the track that goes over fails with ErrTooLarge
// and a nil CodecPrivate.
func TestRawCodecPrivateBudget(t *testing.T) {
	defer func(v int64) { maxPrivateTotal = v }(maxPrivateTotal)
	maxPrivateTotal = 1000
	var tracks []testTrack
	for i := uint64(1); i <= 3; i++ {
		tracks = append(tracks, testTrack{num: i, codec: "S_TEXT/UTF8", private: make([]byte, 400)})
	}
	r := openMKV(t, buildMKV(tracks, nil))
	for i, tr := range r.Tracks() {
		err := r.TrackErr(tr.ID)
		if i < 2 && (err != nil || len(tr.CodecPrivate) != 400) {
			t.Errorf("track %d: %v, %d bytes", tr.ID, err, len(tr.CodecPrivate))
		}
		if i == 2 {
			if !errors.Is(err, ErrTooLarge) || tr.CodecPrivate != nil {
				t.Fatalf("track %d: %v, %d bytes", tr.ID, err, len(tr.CodecPrivate))
			}
			want := "matroska: track 3: CodecPrivate: all tracks together over 1000 bytes: element too large"
			if err.Error() != want {
				t.Errorf("error %q, want %q", err, want)
			}
		}
	}
	if r.cpBudget != 200 {
		t.Errorf("budget left %d, want 200", r.cpBudget)
	}
}

// TestErrorPrefix: wrapped errors carry the package prefix once, at the
// start.
func TestErrorPrefix(t *testing.T) {
	_, err := NewReader(bytes.NewReader(buildManyTracks(DefaultMaxTracks + 1)))
	if want := "matroska: more than 1024 tracks: element too large"; err == nil || err.Error() != want {
		t.Errorf("error %q, want %q", err, want)
	}
	for _, e := range []error{
		&TrackError{Track: 2, Err: wrapf(wrapf(ErrFormat, "inner"), "outer")},
		pkgError(wrapf(io.ErrUnexpectedEOF, "no Segment")),
		pkgError(ErrFormat),
	} {
		if s := e.Error(); !strings.HasPrefix(s, "matroska: ") || strings.Count(s, "matroska:") != 1 {
			t.Errorf("error %q", s)
		}
	}
}

// TestSeekManyCuesOtherTrack: Seek on a track with no cues of its own
// looks for the track's cues once, not once per cue (200,000 cues took
// 43 s).
func TestSeekManyCuesOtherTrack(t *testing.T) {
	var w ElementWriter
	w.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "matroska") })
	w.Master(idSegment, func(w *ElementWriter) {
		w.Master(idTracks, func(w *ElementWriter) {
			for _, n := range []uint64{1, 2} {
				w.Master(idTrackEntry, func(w *ElementWriter) {
					w.Uint(idTrackNumber, n)
					w.Uint(idTrackType, 0x11)
					w.String(idCodecID, "S_TEXT/UTF8")
				})
			}
		})
		w.Master(idCues, func(w *ElementWriter) {
			for i := 0; i < 200000; i++ {
				w.Master(idCuePoint, func(w *ElementWriter) {
					w.Uint(idCueTime, 0)
					w.Master(idCueTrackPositions, func(w *ElementWriter) {
						w.Uint(idCueTrack, 1)
						w.Uint(idCueClusterPosition, 0)
					})
				})
			}
		})
		w.Master(idCluster, func(w *ElementWriter) {
			w.Uint(idTimestamp, 0)
			w.Bytes(idSimpleBlock, []byte{0x82, 0, 0, 0x80, 'x'})
		})
	})
	r := openMKV(t, w.Buf)
	if err := r.Seek(2, time.Second); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	if r.hasCuesCalls != 1 {
		t.Errorf("hasCues ran %d times over %d cues, want 1", r.hasCuesCalls, len(r.cues))
	}
}

// TestCuePointMalformedChild: a CuePoint with a malformed child keeps
// its time and position, and later CuePoints are still read (only
// ErrTooLarge stops the Cues walk). Round 1 of the cue cap dropped the
// time of the damaged CuePoint and every CuePoint after it.
func TestCuePointMalformedChild(t *testing.T) {
	var w ElementWriter
	for _, c := range []struct {
		time, pos uint64
		junk      bool
	}{{0, 10, false}, {50, 20, true}, {100, 30, false}} {
		w.Master(idCuePoint, func(w *ElementWriter) {
			w.Uint(idCueTime, c.time)
			w.Master(idCueTrackPositions, func(w *ElementWriter) {
				w.Uint(idCueTrack, 1)
				w.Uint(idCueClusterPosition, c.pos)
			})
			if c.junk {
				w.Buf = append(w.Buf, 0x00) // not a valid element ID
			}
		})
	}
	r := Reader{maxCues: DefaultMaxCues}
	if err := r.parseCues(w.Buf); err != nil {
		t.Fatalf("parseCues: %v", err)
	}
	want := []cue{{time: 0, track: 1, pos: 10}, {time: 50, track: 1, pos: 20}, {time: 100, track: 1, pos: 30}}
	if len(r.cues) != len(want) {
		t.Fatalf("cues %+v, want %+v", r.cues, want)
	}
	for i := range want {
		if r.cues[i] != want[i] {
			t.Errorf("cue %d = %+v, want %+v", i, r.cues[i], want[i])
		}
	}
}

// TestSeekClusterCRC: without Cues, Seek finds the cluster also when its
// Timestamp is not its first child. ffmpeg puts a CRC-32 there (#129).
func TestSeekClusterCRC(t *testing.T) {
	const clusters, blocks = 10, 5
	for _, unknown := range []bool{false, true} {
		for name, before := range map[string]func(w *ElementWriter){
			"nothing":      func(w *ElementWriter) {},
			"CRC-32":       func(w *ElementWriter) { w.Bytes(idCRC32, []byte{1, 2, 3, 4}) },
			"CRC-32, Void": func(w *ElementWriter) { w.Bytes(idCRC32, []byte{1, 2, 3, 4}); w.Void(40) },
		} {
			var w ElementWriter
			w.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "matroska") })
			w.Master(idSegment, func(w *ElementWriter) {
				w.Master(idTracks, func(w *ElementWriter) {
					w.Master(idTrackEntry, func(w *ElementWriter) {
						w.Uint(idTrackNumber, 1)
						w.Uint(idTrackType, 0x11)
						w.String(idCodecID, "S_TEXT/UTF8")
					})
				})
				for i := range clusters {
					var c ElementWriter
					before(&c)
					c.Uint(idTimestamp, uint64(i)*1000)
					for k := range blocks {
						ms := k * 200
						c.Bytes(idSimpleBlock, []byte{0x81, byte(ms >> 8), byte(ms), 0x80, 'x'})
					}
					if unknown {
						w.Buf = append(appendSize(appendID(w.Buf, idCluster), -1, 0), c.Buf...)
					} else {
						w.Bytes(idCluster, c.Buf)
					}
				}
			})
			r := openMKV(t, w.Buf)
			for ms := int64(0); ms < clusters*1000; ms += 100 {
				if err := r.Seek(1, time.Duration(ms)*time.Millisecond); err != nil {
					t.Fatal(err)
				}
				if p, err := r.ReadPacket(); err != nil || p.PTS != ms/200*200 {
					t.Fatalf("%s first, unknown sizes %v: Seek to %d ms gives %d, %v", name, unknown, ms, p.PTS, err)
				}
			}
		}
	}
}

// TestSeekDamagedCluster: without Cues, a cluster whose first child is
// damaged does not hide the clusters after it, nor is it taken for one
// before the target (#129).
func TestSeekDamagedCluster(t *testing.T) {
	const clusters, bad = 10, 4
	for name, first := range map[string][]byte{
		"child larger than the cluster": appendSize(appendID(nil, idCRC32), 1<<20, 0),
		"no element ID":                 {0, 0, 0, 0},
		"Timestamp of 9 bytes":          append(appendSize(appendID(nil, idTimestamp), 9, 0), make([]byte, 9)...),
	} {
		readable := first[0] == 0xBF // Seek reads on into the cluster
		var w ElementWriter
		w.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "matroska") })
		w.Master(idSegment, func(w *ElementWriter) {
			w.Master(idTracks, func(w *ElementWriter) {
				w.Master(idTrackEntry, func(w *ElementWriter) {
					w.Uint(idTrackNumber, 1)
					w.Uint(idTrackType, 0x11)
					w.String(idCodecID, "S_TEXT/UTF8")
				})
			})
			for i := range clusters {
				w.Master(idCluster, func(w *ElementWriter) {
					if i == bad {
						w.Buf = append(w.Buf, first...)
					}
					w.Uint(idTimestamp, uint64(i)*1000)
					w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, 0x80, 'x'})
				})
			}
		})
		r := openMKV(t, w.Buf)
		for i := range int64(clusters) {
			if i == bad || i == bad-1 && !readable {
				continue
			}
			if err := r.Seek(1, time.Duration(i)*time.Second); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if p, err := r.ReadPacket(); err != nil || p.PTS != i*1000 {
				t.Errorf("%s: Seek to %d s gives %d ms, %v", name, i, p.PTS, err)
			}
		}
	}
}

// TestSeekClusterSizeZero: without Cues, a cluster whose size was never
// filled in is still placed by its time (#129).
func TestSeekClusterSizeZero(t *testing.T) {
	const clusters = 6
	for name, zero := range map[string]func(i int) bool{
		"all":    func(int) bool { return true },
		"middle": func(i int) bool { return i == 3 },
		"last":   func(i int) bool { return i == clusters-1 },
	} {
		var w ElementWriter
		w.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "matroska") })
		w.Master(idSegment, func(w *ElementWriter) {
			w.Master(idTracks, func(w *ElementWriter) {
				w.Master(idTrackEntry, func(w *ElementWriter) {
					w.Uint(idTrackNumber, 1)
					w.Uint(idTrackType, 0x11)
					w.String(idCodecID, "S_TEXT/UTF8")
				})
			})
			for i := range clusters {
				var c ElementWriter
				c.Uint(idTimestamp, uint64(i)*1000)
				for _, ms := range []int{0, 500} {
					c.Bytes(idSimpleBlock, []byte{0x81, byte(ms >> 8), byte(ms), 0x80, 'x'})
				}
				size := int64(len(c.Buf))
				if zero(i) {
					size = 0
				}
				w.Buf = append(appendSize(appendID(w.Buf, idCluster), size, 0), c.Buf...)
			}
		})
		r := openMKV(t, w.Buf)
		for ms := int64(0); ms < clusters*1000; ms += 500 {
			if err := r.Seek(1, time.Duration(ms)*time.Millisecond); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if p, err := r.ReadPacket(); err != nil || p.PTS > ms {
				t.Errorf("%s: Seek to %d ms gives %d, %v", name, ms, p.PTS, err)
			}
		}
	}
}

// TestSeekClusterBetweenKeys: without Cues, Seek goes back to an earlier
// cluster when the one before the target starts between key frames (#146).
func TestSeekClusterBetweenKeys(t *testing.T) {
	const clusters = 700 // more than are kept
	for _, tc := range []struct{ gop, first int }{{1, 0}, {3, 0}, {10, 0}, {200, 0}, {clusters, 0}, {clusters, 2}} {
		key := func(i int) bool { return i >= tc.first && (i-tc.first)%tc.gop == 0 }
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
			for i := range clusters {
				w.Master(idCluster, func(w *ElementWriter) {
					w.Uint(idTimestamp, uint64(i)*1000)
					flags := byte(0)
					if key(i) {
						flags = 0x80
					}
					w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, flags, 'x'})
				})
			}
		})
		r := openMKV(t, w.Buf)
		for _, i := range []int{0, 1, 2, 3, 5, 9, 10, 199, 200, 411, 599, clusters - 1} {
			if err := r.Seek(1, time.Duration(i)*time.Second); err != nil {
				t.Fatal(err)
			}
			k := i // the last key frame at or before i, or -1
			for k >= 0 && !key(k) {
				k--
			}
			p, err := r.ReadPacket()
			far := k < 0 || i-k >= maxBack // then it may stay at i
			if at := p.PTS / 1000; err != nil || at != int64(k) && !(far && at == int64(i)) {
				t.Errorf("a key frame every %d s from %d: Seek to %d s gives %d ms, want %d s, %v", tc.gop, tc.first, i, p.PTS, k, err)
			}
		}
	}
}
