package player

import (
	"cmp"
	"runtime"
	"slices"
	"strconv"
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

// Cues can come in any order, and all of them backwards.
func TestLateCues(t *testing.T) {
	tr := &textTrack{}
	x := &texts{tracks: map[int]*textTrack{1: tr}}
	n := 0
	add := func(at time.Duration) {
		tr.add(subtitle.Cue{Start: at * time.Second, End: time.Hour, Text: strconv.Itoa(n)})
		n++
	}
	order := func() string {
		cues, _ := x.at(1, time.Hour-1)
		var s []string
		for _, c := range cues {
			s = append(s, c.Text)
		}
		return strings.Join(s, " ")
	}
	for _, at := range []time.Duration{5, 9, 3, 5, 1, 9, 3} {
		add(at)
	}
	if got, want := order(), "4 2 6 0 3 1 5"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	add(4)
	add(10)
	if got, want := order(), "4 2 6 7 0 3 1 5 8"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	// This takes a minute if each is put in its place by itself.
	for i := range maxCues / 2 {
		add(-time.Duration(i))
	}
	x.at(1, 0)
	if !slices.IsSortedFunc(tr.cues, func(a, b subtitle.Cue) int { return cmp.Compare(a.Start, b.Start) }) || len(tr.cues) != n {
		t.Errorf("%d cues of %d are not in order", len(tr.cues), n)
	}
}

// What is kept of a packet is counted, and the rest of it let go.
func TestKeptBytes(t *testing.T) {
	blanks := strings.Repeat(" ", 1<<18)
	for name, c := range map[string]struct{ codec, data string }{
		"ASS":         {media.CodecASS, "0,0,Default,,0,0,0,,x" + blanks},
		"ASS font":    {media.CodecASS, `0,0,Default,,0,0,0,,{\fnA}x` + blanks},
		"text":        {media.CodecText, blanks + "x"},
		"text font":   {media.CodecText, "<font face=A>x</font>" + blanks},
		"WebVTT":      {media.CodecWebVTT, blanks + "<b>x</b>"},
		"many styles": {media.CodecText, strings.Repeat("<b>x</b>y", 1<<15)},
		"many fonts":  {media.CodecASS, "0,0,Default,,0,0,0,," + strings.Repeat(`{\fn`+strings.Repeat("a", 200)+`}x{\fnb}y`, 1<<10)},
	} {
		x := newTexts([]media.Track{{ID: 1, Kind: media.KindSubtitle, Codec: c.codec, Timescale: 1000, CodecPrivate: []byte("[Script Info]\n")}})
		var a, b runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&a)
		for i := range 20 {
			if !x.put(media.Packet{Track: 1, Pos: int64(i), PTS: int64(i), Duration: 10, Data: []byte(c.data)}) {
				t.Errorf("%s: no cue", name)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&b)
		if kept := int(b.HeapAlloc) - int(a.HeapAlloc); kept > 2*x.bytes+1<<20 {
			t.Errorf("%s: %d bytes are kept, counted as %d", name, kept, x.bytes)
		}
		runtime.KeepAlive(x)
	}
}
