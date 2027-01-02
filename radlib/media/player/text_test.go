package player

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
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

// The styles of a text count, and not only its letters.
func TestManyRuns(t *testing.T) {
	dec, err := subtitle.NewDecoder(media.Track{ID: 1, Kind: media.KindSubtitle, Codec: media.CodecTTML, Timescale: 1})
	if err != nil {
		t.Fatal(err)
	}
	x := &texts{tracks: map[int]*textTrack{1: {dec: dec, seen: map[place]struct{}{}}}}
	var doc strings.Builder
	doc.WriteString(`<tt><body><div><p>`)
	for i := range 250 {
		fmt.Fprintf(&doc, `<span color="#%06x">x</span>`, i+1)
	}
	doc.WriteString(`</p>`)
	for i := range 4000 {
		fmt.Fprintf(&doc, `<p begin="%dms" dur="1ms">%d</p>`, i, i)
	}
	doc.WriteString(`</div></body></tt>`)
	n := 0
	for ; n < 5 && x.put(media.Packet{Track: 1, Pos: int64(n), Duration: 100, Data: []byte(doc.String())}); n++ {
	}
	if n != 1 {
		t.Errorf("%d packets of a million runs were kept", n)
	}
}
