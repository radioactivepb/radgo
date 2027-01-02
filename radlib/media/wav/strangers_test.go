package wav_test

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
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

// The 64-bit size of an RF64 file can be as large as it likes, and ADPCM
// holds more frames than a quarter of its bytes.
func TestLongLengthADPCM(t *testing.T) {
	le := binary.LittleEndian
	b := []byte("RF64\xff\xff\xff\xffWAVEds64\x1c\x00\x00\x00")
	b = le.AppendUint64(b, 1<<62)   // of the file
	b = le.AppendUint64(b, 1<<63-1) // of the data
	b = append(b, make([]byte, 12)...)
	b = append(b, "fmt \x14\x00\x00\x00"...)
	b = le.AppendUint16(b, 0x11) // IMA ADPCM
	b = le.AppendUint16(b, 1)
	b = le.AppendUint32(b, 8000)
	b = le.AppendUint32(b, 4000)
	b = le.AppendUint16(b, 65532) // bytes of a block
	b = le.AppendUint16(b, 4)
	b = le.AppendUint16(b, 2)
	b = le.AppendUint16(b, 0)
	b = append(b, "data\xff\xff\xff\xff"...)
	b = append(b, make([]byte, 100)...)
	r, err := wav.NewReader(struct{ io.Reader }{bytes.NewReader(b)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := r.Length(); n != -1 {
		t.Error("Length() =", n, "want -1")
	}
}
