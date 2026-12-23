package matroska

import (
	"bytes"
	"math"
	"math/big"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

func TestRescale(t *testing.T) {
	for _, c := range [][4]int64{
		{25056689, 44100, 1e9, 1105}, // the delay ffmpeg writes for LAME
		{1105, 1e9, 44100, 25056689},
		{6500000, 48000, 1e9, 312}, // Opus
		{1, 1, 2, 1},
		{1, 1, 3, 0},
		{0, 44100, 1e9, 0},
		{math.MaxInt64, 1, 1, math.MaxInt64},
		{math.MaxInt64, math.MaxInt64, math.MaxInt64, math.MaxInt64},
		{math.MaxInt64, 1e9, 8000, math.MaxInt64},
		{math.MaxInt64, 44100, 1e9, 406750706825296},
	} {
		if got := rescale(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("rescale(%d, %d, %d) = %d, want %d", c[0], c[1], c[2], got, c[3])
		}
	}
	for v := int64(math.MaxInt64); v > 0; v = v/3 - 1 {
		for _, r := range [][2]int64{{44100, 1e9}, {1e9, 44100}, {7, 9999999}, {1e9, 1}} {
			// Half of den more, then rounded down.
			x := new(big.Int).Mul(big.NewInt(v), big.NewInt(r[0]))
			x.Add(x, big.NewInt(r[1]/2)).Quo(x, big.NewInt(r[1]))
			want := int64(math.MaxInt64)
			if x.IsInt64() {
				want = x.Int64()
			}
			if got := rescale(v, r[0], r[1]); got != want {
				t.Errorf("rescale(%d, %d, %d) = %d, want %d", v, r[0], r[1], got, want)
			}
		}
	}
}

// TestCodecDelay writes delays and reads them again: they are samples here
// and nanoseconds in the file, and must not change.
func TestCodecDelay(t *testing.T) {
	trip := func(codec string, rate int, delay int64) (int64, []byte) {
		t.Helper()
		var b bytes.Buffer
		w := NewWriter(&b)
		id, err := w.AddTrack(media.Track{Kind: media.KindAudio, Codec: codec, SampleRate: rate, Channels: 2, Timescale: 1000, CodecDelay: delay})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.WritePacket(media.Packet{Track: id, Key: true, Data: []byte{0xff, 0xfb, 0x90, 0}}); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := NewReader(bytes.NewReader(b.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		return r.Tracks()[0].CodecDelay, b.Bytes()
	}
	for _, rate := range []int{8000, 11025, 22050, 44100, 48000, 96000, 384000} {
		for _, delay := range []int64{1, 312, 529, 576, 1024, 1105, 2257, 3000, 123457, 1 << 31, 3e9} {
			if got, _ := trip(media.CodecMP3, rate, delay); got != delay {
				t.Errorf("%d Hz: %d samples became %d", rate, delay, got)
			}
		}
	}
	// Opus counts at 48 kHz, whatever the rate of its source was.
	for _, rate := range []int{0, 8000, 44100, 48000} {
		if got, _ := trip(media.CodecOpus, rate, 312); got != 312 {
			t.Errorf("Opus from %d Hz: %d", rate, got)
		}
	}
	// 25.056689 ms is what ffmpeg writes for 1105 samples.
	_, b := trip(media.CodecMP3, 44100, 1105)
	ns := []byte{0x56, 0xaa, 0x84, 0x01, 0x7e, 0x55, 0xb1}
	if !bytes.Contains(b, ns) {
		t.Errorf("no CodecDelay of 25056689 ns in the file")
	}
	// Longer than the format can say.
	for _, delay := range []int64{1 << 50, math.MaxInt64} {
		var got int64
		if got, b = trip(media.CodecMP3, 44100, delay); got != 406750706825296 {
			t.Errorf("%d samples became %d", delay, got)
		}
	}
	// A delay over an int64 is nonsense and does not count.
	at := bytes.Index(b, []byte{0x56, 0xaa, 0x88, 0x7f, 0xff})
	if at < 0 {
		t.Fatal("no CodecDelay of 8 bytes")
	}
	b[at+3] = 0xff
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if d := r.Tracks()[0].CodecDelay; d != 0 {
		t.Errorf("an impossible delay became %d", d)
	}
}
