package matroska

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestTrackNamesTotal (#103): one Tracks element is bounded by MaxHeader,
// but a file can hold many, and the names of all tracks stay in memory.
func TestTrackNamesTotal(t *testing.T) {
	build := func(n int, nums ...uint64) []byte {
		var w ElementWriter
		w.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "matroska") })
		w.Master(idSegment, func(w *ElementWriter) {
			for i := 1; i <= n; i++ {
				num := uint64(i)
				if len(nums) > 0 {
					num = nums[0]
				}
				w.Master(idTracks, func(w *ElementWriter) {
					w.Master(idTrackEntry, func(w *ElementWriter) {
						w.Uint(idTrackNumber, num)
						w.Uint(idTrackType, 0x11)
						w.String(idCodecID, strings.Repeat("c", 100))
						w.String(idName, strings.Repeat("n", 500))
						w.String(idLanguage, strings.Repeat("l", 400))
					})
				})
			}
			w.Master(idCluster, func(w *ElementWriter) { w.Uint(idTimestamp, 0) })
		})
		return w.Buf
	}
	opt := &ReaderOptions{MaxHeader: 10000}
	r, err := NewReaderOptions(bytes.NewReader(build(10)), opt)
	if err != nil || len(r.Tracks()) != 10 {
		t.Fatalf("names of 10000 bytes: %v", err)
	}
	if _, err := NewReaderOptions(bytes.NewReader(build(11)), opt); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("names of 11000 bytes: %v, want ErrTooLarge", err)
	}
	// Tracks that repeat a number are not kept.
	if r, err := NewReaderOptions(bytes.NewReader(build(20, 7)), opt); err != nil || len(r.Tracks()) != 1 {
		t.Fatalf("one track repeated: %v", err)
	}
}

// TestSeekReadAheadTotal (#103): Seek read up to 16384 packets ahead,
// each bounded, their sum not: a file of a few MB whose blocks inflate
// could take gigabytes.
func TestSeekReadAheadTotal(t *testing.T) {
	old := minAlign
	minAlign = 1 << 20
	defer func() { minAlign = old }()
	const frame, blocks = 64 << 10, 200
	z := deflate(t, make([]byte, frame))
	var bs []testBlock
	for i := 0; i < blocks; i++ {
		bs = append(bs, testBlock{1, int16(i), z})
	}
	tr := []testTrack{{num: 1, codec: "V_AV1", encodings: compression(0, 1, 0, nil)}}
	for _, key := range []bool{false, true} {
		flags := byte(0)
		if key {
			flags = 0x80
		}
		r, err := NewReaderOptions(bytes.NewReader(buildMKVFlags(tr, bs, flags)), &ReaderOptions{MaxPacket: 1 << 10})
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Seek(1, blocks/2*time.Millisecond); err != nil {
			t.Fatal(err)
		}
		held := 0
		for _, p := range r.queue {
			held += len(p.Data)
		}
		if held > 1<<20+2*frame {
			t.Errorf("key %v: Seek holds %d bytes", key, held)
		}
		p, err := r.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		// With key frames the bound does not matter: the ones before are
		// dropped on the way. Without, reading starts at the cluster.
		want := int64(0)
		if key {
			want = blocks / 2
		}
		if p.PTS != want {
			t.Errorf("key %v: first packet at %d, want %d", key, p.PTS, want)
		}
		n := 1
		for ; err == nil; n++ {
			_, err = r.ReadPacket()
		}
		if n-1 != blocks-int(want) {
			t.Errorf("key %v: %d packets after Seek, want %d", key, n-1, blocks-int(want))
		}
	}
}
