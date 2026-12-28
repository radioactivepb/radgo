package wav_test

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// TestTrackMadeUpSilence reads a file of 64 KB whose times leave a gap of
// 2^20 frames after each byte.
func TestTrackMadeUpSilence(t *testing.T) {
	f, err := os.Open("testdata/gaps.mov.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	d, err := mp4.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	r, err := wav.NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]int32, 1<<18)
	for total := 0; ; {
		n, err := r.ReadInt32(buf)
		if total += n; total > 1<<30 {
			t.Fatal("silence without a limit")
		}
		if err == io.EOF {
			return
		}
		if err != nil && !errors.Is(err, audio.ErrDamaged) {
			t.Fatal(err)
		}
	}
}

// TestTrackLongLength asks for the length of 5 and 100 hours of sound.
func TestTrackLongLength(t *testing.T) {
	for _, hours := range []int64{5, 100} {
		p := numbered(48000, 48000, 10, 0)
		p.track.Duration = hours * 3600 * 48000
		r, err := wav.NewTrackReader(p, 1, nil)
		if err != nil {
			t.Fatal(err)
		}
		if n := r.Length(); n != p.track.Duration {
			t.Errorf("%d hours: %d frames", hours, n)
		}
	}
}
