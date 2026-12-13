package matroska

import (
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/media"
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
		rd := &Reader{tsScale: c.scale, duration: c.duration, tracks: make([]media.Track, 1)}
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
