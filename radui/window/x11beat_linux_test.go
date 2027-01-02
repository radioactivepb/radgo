package window

import (
	"testing"
	"time"
)

// TestNextBeat has frames come as often as the monitor shows them, whatever
// they take to draw.
func TestNextBeat(t *testing.T) {
	const interval = time.Second / 60
	start := time.Now()
	var beat time.Time
	now := start
	for i := range 600 {
		beat = nextBeat(beat, now, interval)
		if want := start.Add(time.Duration(i+1) * interval); !beat.Equal(want) {
			t.Fatalf("frame %d is due %v after the first, not %v", i+1, beat.Sub(start), want.Sub(start))
		}
		now = beat.Add(time.Duration(i*7%16) * time.Millisecond) // drawn and presented
	}
	// A frame that took too long leaves out a beat and keeps the rest.
	if got := nextBeat(beat, beat.Add(interval+time.Millisecond), interval); !got.Equal(beat.Add(2 * interval)) {
		t.Errorf("after a slow frame: %v", got.Sub(beat))
	}
	// After a rest, and with a clock that went back, a new beat begins.
	for _, now := range []time.Time{beat.Add(2 * interval), beat.Add(time.Hour), beat.Add(-time.Hour)} {
		if got := nextBeat(beat, now, interval); !got.Equal(now.Add(interval)) {
			t.Errorf("presented %v after the beat: %v", now.Sub(beat), got.Sub(now))
		}
	}
}
