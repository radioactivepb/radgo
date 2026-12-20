package matroska

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// buildManyTracks assembles a file whose segment holds one Tracks
// element per entry of counts, each with that many valid subtitle
// TrackEntry elements numbered from 1 up across all of them.
func buildManyTracks(counts ...int) []byte {
	var w ElementWriter
	w.Master(idEBML, func(w *ElementWriter) {
		w.String(idDocType, "matroska")
	})
	w.Master(idSegment, func(w *ElementWriter) {
		num := uint64(1)
		for _, n := range counts {
			w.Master(idTracks, func(w *ElementWriter) {
				for i := 0; i < n; i++ {
					w.Master(idTrackEntry, func(w *ElementWriter) {
						w.Uint(idTrackNumber, num)
						w.Uint(idTrackType, 0x11)
						w.String(idCodecID, "S_TEXT/UTF8")
					})
					num++
				}
			})
		}
		w.Master(idCluster, func(w *ElementWriter) {
			w.Uint(idTimestamp, 0)
		})
	})
	return w.Buf
}

// TestMaxTracks: DefaultMaxTracks TrackEntry elements load; one more
// fails NewReader with ErrTooLarge, without parsing the rest.
func TestMaxTracks(t *testing.T) {
	if DefaultMaxTracks != 1024 {
		t.Fatalf("DefaultMaxTracks = %d, want 1024", DefaultMaxTracks)
	}
	r := openMKV(t, buildManyTracks(DefaultMaxTracks))
	if n := len(r.Tracks()); n != DefaultMaxTracks {
		t.Fatalf("got %d tracks, want %d", n, DefaultMaxTracks)
	}
	_, err := NewReader(bytes.NewReader(buildManyTracks(DefaultMaxTracks + 1)))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("DefaultMaxTracks+1: err = %v, want ErrTooLarge", err)
	}
	// A large count fails fast: the reader stops at entry 1025.
	b := buildManyTracks(200000)
	start := time.Now()
	_, err = NewReader(bytes.NewReader(b))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("200000 tracks: err = %v, want ErrTooLarge", err)
	}
	if d := time.Since(start); d > testutil.Scale(2*time.Second) {
		t.Errorf("200000 tracks took %v", d)
	}
}

// TestMaxTracksSplit: the cap counts the entries of every Tracks
// element together.
func TestMaxTracksSplit(t *testing.T) {
	r := openMKV(t, buildManyTracks(DefaultMaxTracks/2, DefaultMaxTracks/2))
	if n := len(r.Tracks()); n != DefaultMaxTracks {
		t.Fatalf("got %d tracks, want %d", n, DefaultMaxTracks)
	}
	_, err := NewReader(bytes.NewReader(buildManyTracks(DefaultMaxTracks/2, DefaultMaxTracks/2+1)))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("split DefaultMaxTracks+1: err = %v, want ErrTooLarge", err)
	}
	_, err = NewReader(bytes.NewReader(buildManyTracks(300, 300, 300, 300)))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("4x300: err = %v, want ErrTooLarge", err)
	}
	// Entries the reader skips (a repeated track number) count too.
	dup := make([]testTrack, DefaultMaxTracks+1)
	for i := range dup {
		dup[i] = testTrack{num: 1, codec: "S_TEXT/UTF8"}
	}
	_, err = NewReader(bytes.NewReader(buildMKV(dup, nil)))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("repeated numbers: err = %v, want ErrTooLarge", err)
	}
}

// TestMaxTracksNormal: an ordinary two-track file is unaffected.
func TestMaxTracksNormal(t *testing.T) {
	r := openMKV(t, buildManyTracks(2))
	if n := len(r.Tracks()); n != 2 {
		t.Fatalf("got %d tracks, want 2", n)
	}
}
