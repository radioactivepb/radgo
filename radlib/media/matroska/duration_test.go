package matroska

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// TestReaderDuration (issue #148): Reader.Duration is the Info duration.
func TestReaderDuration(t *testing.T) {
	r, _ := openSmall(t)
	tr := r.Tracks()[0]
	if r.Duration < 3*time.Second || r.Duration > 3100*time.Millisecond {
		t.Fatalf("Duration %v", r.Duration)
	}
	if d := media.ToDuration(tr.Duration, tr.Timescale); d != r.Duration {
		t.Fatalf("Duration %v, track %v", r.Duration, d)
	}
}

// TestDurationTimebase: the segment duration in Info ticks becomes
// Reader.Duration and Track.Duration for any TimestampScale, and a
// duration whose nanoseconds do not fit an int64 (possible with a large
// TimestampScale) is unknown rather than an overflowed value.
func TestDurationTimebase(t *testing.T) {
	for _, c := range []struct {
		scale    int64
		duration float64
		want     time.Duration
	}{
		{1000000, 3050, 3050 * time.Millisecond},
		{11111, 90000, 90000 * 11111},
		{1e12, 1000, 1000 * 1000 * time.Second},
		{1e12, 1e14, 0},           // 1e26 ns
		{1000000, math.Inf(1), 0}, // not finite
		{1000000, math.NaN(), 0},  // not a number
		{1000000, -5, 0},          // negative
		{1, 1e15, 0},              // over the tick bound
	} {
		rd := &Reader{tsScale: c.scale, duration: c.duration, tracks: make([]media.Track, 1), tinfo: map[uint64]*trackInfo{1: {}}}
		rd.timebase()
		tr := rd.tracks[0]
		if rd.Duration != c.want {
			t.Errorf("scale %d duration %v: Duration %v, want %v", c.scale, c.duration, rd.Duration, c.want)
		}
		if d := media.ToDuration(tr.Duration, tr.Timescale); d != c.want || tr.Duration < 0 {
			t.Errorf("scale %d duration %v: Track.Duration %d ticks (%v), want %v", c.scale, c.duration, tr.Duration, d, c.want)
		}
	}
}

// TestDurationDelay (#148): the samples that are hidden at the start are in
// the segment's duration, but not in that of the track.
func TestDurationDelay(t *testing.T) {
	const ms = 1000000
	for _, c := range []struct {
		scale    int64
		duration float64
		delay    int64 // ns
		want     time.Duration
	}{
		{ms, 1006.5, 6500000, time.Second},
		{ms, 1006.8, 6500000, time.Second}, // to the nearest tick
		{ms, 1006.2, 6500000, time.Second},
		{11111, 90000, 22222, 89998 * 11111},
		{ms, 5, 5 * ms, 0},
		{ms, 5, 6 * ms, 0},
		{ms, 5, math.MaxInt64, 0},
		{1, 100, 1, 99},
		{1e12, 1000, 1, 999 * 1000 * time.Second},
	} {
		rd := &Reader{tsScale: c.scale, duration: c.duration, tracks: make([]media.Track, 2),
			tinfo: map[uint64]*trackInfo{1: {delay: c.delay}, 7: {idx: 1}}}
		rd.timebase()
		all := time.Duration(c.duration * float64(c.scale))
		if rd.Duration != all {
			t.Errorf("%v: Duration %v, want %v", c, rd.Duration, all)
		}
		tr := rd.tracks[0]
		if d := media.ToDuration(tr.Duration, tr.Timescale); d != c.want && !(c.scale == 1e12 && d > c.want && d < all) {
			t.Errorf("%v: Track.Duration %v, want %v", c, d, c.want)
		}
		if tr := rd.tracks[1]; (media.ToDuration(tr.Duration, tr.Timescale) - all).Abs() > time.Duration(c.scale)/2 {
			t.Errorf("%v: the other track has %d ticks", c, tr.Duration)
		}
	}
	// Through a file.
	f := &memWS{}
	w := NewWriter(f)
	id, err := w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 1, Timescale: 48000, CodecDelay: 960})
	if err != nil {
		t.Fatal(err)
	}
	for i := range int64(51) {
		if err := w.WritePacket(media.Packet{Track: id, PTS: i * 960, Duration: 960, Key: true, Data: []byte{0xf8, 0, 0}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rd, err := NewReader(bytes.NewReader(f.b))
	if err != nil {
		t.Fatal(err)
	}
	if tr := rd.Tracks()[0]; rd.Duration != 1020*time.Millisecond || tr.Duration != 1000 || tr.Timescale != 1000 {
		t.Errorf("Duration %v, track %d of %d", rd.Duration, tr.Duration, tr.Timescale)
	}
}

// TestSBRFrames: a packet of HE-AAC has 2048 samples at the rate that the
// track gives, which is the one with SBR.
func TestSBRFrames(t *testing.T) {
	number := func(id []byte, f float64) []byte {
		return binary.BigEndian.AppendUint64(append(id, 0x88), math.Float64bits(f))
	}
	core, out := number([]byte{0xb5}, 22050), number([]byte{0x78, 0xb5}, 44100)
	for want, b := range map[int64][]byte{1024: core, 2048: append(core, out...)} {
		tr := media.Track{Codec: media.CodecAAC}
		sbr := parseAudio(&tr, b)
		if n := frameSamples(tr, sbr)(nil); n != want || int64(tr.SampleRate) != want*22050/1024 {
			t.Errorf("%d samples at %d Hz, want %d", n, tr.SampleRate, want)
		}
	}
}
