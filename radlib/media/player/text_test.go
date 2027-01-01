package player

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// A file with thousands of cues at one moment, or one of megabytes, must not
// have them all laid out.
func TestShownBounded(t *testing.T) {
	tr := &textTrack{}
	tr.add(subtitle.Cue{Start: 0, End: time.Hour, Text: strings.Repeat("a", maxShownText+1)})
	for range 5000 {
		tr.add(subtitle.Cue{Start: time.Second, End: time.Hour, Text: "b"})
	}
	x := &texts{tracks: map[int]*textTrack{1: tr}}
	if cues, _ := x.at(1, 0); len(cues) != 0 {
		t.Errorf("a cue of %d bytes is shown", len(cues[0].Text))
	}
	if cues, _ := x.at(1, 2*time.Second); len(cues) != maxShown {
		t.Errorf("%d cues, want %d", len(cues), maxShown)
	}
}
