package media

import (
	"testing"
	"time"
)

func TestKindString(t *testing.T) {
	for k, want := range map[Kind]string{
		KindUnknown:  "unknown",
		KindAudio:    "audio",
		KindVideo:    "video",
		KindSubtitle: "subtitle",
		KindData:     "data",
		Kind(200):    "unknown",
	} {
		if got := k.String(); got != want {
			t.Errorf("Kind(%d) = %q, want %q", k, got, want)
		}
	}
}

func TestToDuration(t *testing.T) {
	for _, c := range []struct {
		name             string
		ticks, timescale int64
		want             time.Duration
	}{
		{"zero", 0, 90000, 0},
		{"one second", 90000, 90000, time.Second},
		{"one tick at 90 kHz", 1, 90000, 11111 * time.Nanosecond},
		{"audio frame", 1024, 48000, 21333333 * time.Nanosecond},
		{"milliseconds", 1500, 1000, 1500 * time.Millisecond},
		{"nanosecond base", 1234567890, 1000000000, 1234567890 * time.Nanosecond},
		{"negative", -3000, 1000, -3 * time.Second},
		{"negative fraction", -1500, 1000, -1500 * time.Millisecond},
		{"zero timescale", 5, 0, 0},
		{"negative timescale", 5, -1, 0},
		{"ten hours at 90 kHz", 36000 * 90000, 90000, 10 * time.Hour},
		// Seconds near the Duration limit must not overflow the way
		// ticks*1e9 would.
		{"large", 100 * 365 * 86400 * 90000, 90000, 100 * 365 * 24 * time.Hour},
	} {
		if got := ToDuration(c.ticks, c.timescale); got != c.want {
			t.Errorf("%s: ToDuration(%d, %d) = %v, want %v", c.name, c.ticks, c.timescale, got, c.want)
		}
	}
}

func TestFromDuration(t *testing.T) {
	for _, c := range []struct {
		name      string
		d         time.Duration
		timescale int64
		want      int64
	}{
		{"zero", 0, 90000, 0},
		{"one second", time.Second, 90000, 90000},
		{"half second", 500 * time.Millisecond, 48000, 24000},
		{"rounds down", 999 * time.Nanosecond, 1000, 0},
		{"just under a tick", 1999999 * time.Nanosecond, 1000, 1},
		{"negative whole", -2 * time.Second, 1000, -2000},
		{"negative rounds toward minus infinity", -1 * time.Nanosecond, 1000, -1},
		{"negative fraction", -1500 * time.Millisecond, 1000, -1500},
		{"zero timescale", time.Second, 0, 0},
		{"negative timescale", time.Second, -5, 0},
		{"long", 100 * 365 * 24 * time.Hour, 90000, 100 * 365 * 86400 * 90000},
	} {
		if got := FromDuration(c.d, c.timescale); got != c.want {
			t.Errorf("%s: FromDuration(%v, %d) = %d, want %d", c.name, c.d, c.timescale, got, c.want)
		}
	}
}

func TestDurationRoundTrip(t *testing.T) {
	// Going to ticks and back never gains time, and loses less than one
	// tick, for the time bases containers use.
	for _, ts := range []int64{1000, 8000, 44100, 48000, 90000, 1000000} {
		tick := time.Second / time.Duration(ts)
		for _, d := range []time.Duration{0, 1, 999, time.Millisecond, 33333333, time.Second + 1, time.Hour + 17*time.Millisecond, -time.Second - 5} {
			back := ToDuration(FromDuration(d, ts), ts)
			if back > d || d-back > tick+1 {
				t.Errorf("timescale %d: %v -> %v", ts, d, back)
			}
		}
	}
}
