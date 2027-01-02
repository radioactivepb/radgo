package player

import (
	"fmt"
	"math/bits"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// pairs makes CEA-608 byte pairs of the first field.
type pairs []byte

var (
	load  = pairs{0x14, 0x20, 0x14, 0x70} // resume loading, bottom row
	flip  = pairs{0x14, 0x2f}             // show what was loaded
	erase = pairs{0x14, 0x2c}
)

func say(s string) pairs {
	if len(s)%2 != 0 {
		s += "\x00"
	}
	return pairs(s)
}

// captioned puts captions in the pictures of a film: those of each frame.
func captioned(m film, at map[int]pairs) *filmReader {
	d := m.demuxer().(*filmReader)
	d.tracks[0].Codec = media.CodecMPEG2
	frame := 0
	for i := range d.packets {
		p := &d.packets[i]
		if p.Track != 1 {
			continue
		}
		if cc := at[frame]; cc != nil {
			user := append([]byte{0, 0, 1, 0xb2}, "GA94\x03"...)
			user = append(user, 0x40|byte(len(cc)/2), 0xff)
			for k := 0; k < len(cc); k += 2 {
				user = append(user, 0xfc, cc[k], cc[k+1])
			}
			p.Data = append(slices.Clone(p.Data), user...)
		}
		frame++
	}
	return d
}

// add puts a packet of track 3 into a film, in the order of time.
func add(d *filmReader, at int, data []byte) {
	i := 0
	for i < len(d.packets) && d.packets[i].PTS < int64(at) {
		i++
	}
	d.packets = slices.Insert(d.packets, i, media.Packet{Track: 3, PTS: int64(at), DTS: int64(at), Key: true, Data: data, Pos: int64(1<<20 + at)})
}

// shows waits for the Player to read and returns what it shows at a place.
func (r *rig) shows(at time.Duration) string {
	r.Seek(at)
	time.Sleep(time.Second)
	return shown(r.Player)
}

func TestCaptions(t *testing.T) {
	// Frames are 40 ms. The words of the last caption are loaded before the
	// key frame of its second and shown after it.
	open := func() *filmReader {
		return captioned(film{fps: 25, gop: 25, frames: 500, sound: 20000}, map[int]pairs{
			2: slices.Concat(load, say("one")), 5: flip, 30: erase,
			60: slices.Concat(load, say("two")), 75: flip, 90: erase,
			370: slices.Concat(load, say("late")), 380: flip, 400: erase,
		})
	}
	playWith(t, open(), &numbers{depth: 2}, nil, func(r *rig) {
		r.again = func() (media.Demuxer, error) { return open(), nil }
		r.Play()
		time.Sleep(500 * time.Millisecond)
		tracks := r.Tracks()
		last := tracks[len(tracks)-1]
		if len(tracks) != 3 || last.Kind != media.KindSubtitle || last.Name != "CC1" || last.Codec != media.CodecCEA608 || last.ID != 3 {
			t.Fatalf("tracks %+v", tracks)
		}
		if id := r.Track(media.KindSubtitle); id != Off {
			t.Errorf("track %d shows unasked", id)
		}
		if err := r.SetTrack(media.KindSubtitle, last.ID); err != nil {
			t.Fatal(err)
		}
		var got []string
		for range 350 { // until 4 s
			if s := shown(r.Player); len(got) == 0 || got[len(got)-1] != s {
				got = append(got, s)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if want := []string{"one", "", "two", ""}; !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
		r.Pause()
		// Only the reader that looks back gets the words before the key
		// frame.
		if s := r.shows(15500 * time.Millisecond); s != "late" {
			t.Errorf("at 15.5 s: %q", s)
		}
		if s := r.shows(16500 * time.Millisecond); s != "" {
			t.Errorf("at 16.5 s: %q", s)
		}
		// What was read before isn't there twice.
		for _, c := range []struct {
			at   int
			want string
		}{{600, "one"}, {1500, ""}, {3100, "two"}, {15500, "late"}, {600, "one"}} {
			if s := r.shows(time.Duration(c.at) * time.Millisecond); s != c.want {
				t.Errorf("at %d ms: %q, want %q", c.at, s, c.want)
			}
		}
		if len(r.Tracks()) != 3 {
			t.Errorf("tracks %+v", r.Tracks())
		}
	})
}

func TestCaptionTrack(t *testing.T) {
	open := func() *filmReader {
		d := film{fps: 25, gop: 25, frames: 100, sound: 4000}.demuxer().(*filmReader)
		d.tracks = append(d.tracks, media.Track{ID: 3, Kind: media.KindSubtitle, Codec: media.CodecCEA608, Timescale: 1000})
		for _, c := range []struct {
			at int
			cc pairs
		}{{200, slices.Concat(load, say("one"), flip)}, {1500, erase}, {2000, slices.Concat(load, say("two"), flip)}} {
			box := append([]byte{0, 0, 0, byte(8 + len(c.cc)), 'c', 'd', 'a', 't'}, c.cc...)
			add(d, c.at, box)
		}
		return d
	}
	playWith(t, open(), &numbers{depth: 2}, &Options{Subtitle: 3}, func(r *rig) {
		r.again = func() (media.Demuxer, error) { return open(), nil }
		for _, c := range []struct {
			at   int
			want string
		}{{1000, "one"}, {1700, ""}, {3000, "two"}, {1000, "one"}} {
			if s := r.shows(time.Duration(c.at) * time.Millisecond); s != c.want {
				t.Errorf("at %d ms: %q, want %q", c.at, s, c.want)
			}
		}
		if len(r.Tracks()) != 3 {
			t.Errorf("tracks %+v", r.Tracks())
		}
	})
}

// teletext is the data of a packet that sends page 888 with a line of words,
// or erases it.
func teletext(words string) []byte {
	ham := func(d int) byte {
		d1, d2, d3, d4 := d&1, d>>1&1, d>>2&1, d>>3&1
		p1, p2, p3 := 1^d1^d3^d4, 1^d1^d2^d4, 1^d1^d2^d3
		p4 := 1 ^ p1 ^ d1 ^ p2 ^ d2 ^ p3 ^ d3 ^ d4
		return byte(p1 | d1<<1 | p2<<2 | d2<<3 | p3<<4 | d3<<5 | p4<<6 | d4<<7)
	}
	odd := func(c byte) byte {
		if bits.OnesCount8(c)%2 == 0 {
			c |= 0x80
		}
		return c
	}
	out := []byte{0x10}
	line := func(y int, data []byte) {
		out = append(out, 0x03, 0x2c, 0xe5, 0xe4) // magazine 8 is coded as 0
		for _, c := range append([]byte{ham((y & 1) << 3), ham(y >> 1)}, data...) {
			out = append(out, bits.Reverse8(c))
		}
	}
	text := func(s string) (d []byte) {
		for _, c := range []byte(s) {
			d = append(d, odd(c))
		}
		return d
	}
	// Page 88, erased, of subtitles.
	head := []byte{ham(8), ham(8), ham(0), ham(8), ham(0), ham(8), ham(0), ham(0)}
	line(0, append(head, text(fmt.Sprintf("%32s", ""))...))
	if words != "" {
		line(20, text(fmt.Sprintf("%-40s", "\x0b\x0b"+words+"\x0a\x0a")))
	}
	return out
}

func TestTeletext(t *testing.T) {
	open := func() *filmReader {
		d := film{fps: 25, gop: 25, frames: 100, sound: 4000}.demuxer().(*filmReader)
		d.tracks = append(d.tracks, media.Track{ID: 3, Kind: media.KindSubtitle, Codec: media.CodecTeletext, Timescale: 1000,
			CodecPrivate: []byte{2 << 3, 0x88}})
		add(d, 200, teletext("one"))
		add(d, 1500, teletext(""))
		add(d, 2000, teletext("two"))
		return d
	}
	playWith(t, open(), &numbers{depth: 2}, &Options{Subtitle: 3}, func(r *rig) {
		r.again = func() (media.Demuxer, error) { return open(), nil }
		for _, c := range []struct {
			at   int
			want string
		}{{1000, "one"}, {1700, ""}, {3000, "two"}, {1000, "one"}} {
			if s := r.shows(time.Duration(c.at) * time.Millisecond); s != c.want {
				t.Errorf("at %d ms: %q, want %q", c.at, s, c.want)
			}
		}
	})
}

// What was read stays small, and a reader that knows less of a place doesn't
// spoil it.
func TestLiveScreens(t *testing.T) {
	track := &textTrack{live: &live{}}
	reader := func() *reading { return &reading{before: map[*textTrack]time.Duration{}} }
	screen := func(r *reading, at int, words string) {
		s := subtitle.TextScreen{Start: time.Duration(at) * time.Second}
		if words != "" {
			s.Cues = []subtitle.Cue{{Start: s.Start, End: s.Start + 16*time.Second, Text: words}}
		}
		track.show(s, r, maxLiveBytes)
	}
	all := func() (s []string) {
		for _, c := range track.cues {
			s = append(s, fmt.Sprintf("%d-%d %s", c.Start/time.Second, c.End/time.Second, c.Text))
		}
		return s
	}
	first, second := reader(), reader()
	screen(first, 10, "up here")
	screen(first, 12, "up here and on")
	screen(first, 14, "")
	// Another reader began in between: it knows less.
	screen(second, 11, "on")
	screen(second, 12, "on")
	if got, want := all(), []string{"10-12 up here", "12-14 up here and on"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	// One that knows more is taken, and one reader may change its mind in
	// the same moment.
	screen(second, 12, "much more than up here and on")
	screen(second, 12, "less")
	if got, want := all(), []string{"10-12 up here", "12-14 less"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	r := reader()
	for i := range 3 * maxLiveScreens {
		screen(r, 100+i, "x")
	}
	if n := len(track.cues); n > maxLiveScreens || n < maxLiveScreens/2 || len(track.live.shown) > maxLiveScreens {
		t.Errorf("%d cues, %d screens are kept", n, len(track.live.shown))
	}
	screen(reader(), 1, "early") // after a seek far back
	if c := track.cues[0]; c.Text != "early" || len(track.cues) > maxLiveScreens {
		t.Errorf("the first cue of %d is %+v", len(track.cues), c)
	}
}

// After a seek back in a long film, which drops what was read far behind it,
// captions go on past the place where the kept ones end.
func TestLiveScreensAfterSeekBack(t *testing.T) {
	track := &textTrack{live: &live{}}
	play := func(from, to int) {
		r := &reading{before: map[*textTrack]time.Duration{}}
		for i := from; i < to; i++ {
			at := time.Duration(i) * time.Second
			track.show(subtitle.TextScreen{Start: at, Cues: []subtitle.Cue{{End: at + time.Second, Text: fmt.Sprint(i)}}}, r, maxCueBytes)
		}
	}
	play(100, 100+maxLiveScreens)
	play(0, 2*maxLiveScreens)
	if got, want := track.cues[len(track.cues)-1].Text, fmt.Sprint(2*maxLiveScreens-1); got != want {
		t.Errorf("the last caption is %s, want %s", got, want)
	}
}

// Screens with much in them are bounded by their size, not only their number.
func TestLiveScreensSize(t *testing.T) {
	track := &textTrack{live: &live{}}
	r := &reading{before: map[*textTrack]time.Duration{}}
	const budget = 1 << 20
	runs := make([]subtitle.Run, 2000)
	screen := func(at int) {
		s := subtitle.TextScreen{Start: time.Duration(at) * time.Second}
		s.Cues = []subtitle.Cue{{Start: s.Start, End: s.Start + 16*time.Second, Text: "full", Runs: runs}}
		track.show(s, r, budget)
	}
	kept := func() (n int) {
		for _, c := range track.cues {
			n += cueSize(c)
		}
		return n
	}
	for i := range 100 {
		screen(i)
		// A screen that says more takes the place of one of the same time.
		screen(i)
		if n := kept(); n > budget || n != track.live.bytes {
			t.Fatalf("%d bytes are kept after %d screens, counted as %d", n, i+1, track.live.bytes)
		}
		if last := track.cues[len(track.cues)-1]; last.Start != time.Duration(i)*time.Second {
			t.Fatalf("the screen at %d s is gone", i)
		}
	}
	screen(-100) // after a seek far back
	if n := kept(); n > budget || n != track.live.bytes || track.cues[0].Start != -100*time.Second {
		t.Errorf("%d bytes are kept, counted as %d, from %v", n, track.live.bytes, track.cues[0].Start)
	}
	// One screen is kept even if it alone is over.
	big := &textTrack{live: &live{}}
	big.show(subtitle.TextScreen{Cues: []subtitle.Cue{{Text: "all", Runs: runs}}}, r, 1)
	if len(big.cues) != 1 {
		t.Errorf("%d cues of a screen over the budget", len(big.cues))
	}
}
