//go:build go1.25

package player

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/demux"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// where describes a screen by the place of its pictures.
func where(s *subtitle.Screen) string {
	if s == nil {
		return ""
	}
	out := ""
	for _, p := range s.Pictures {
		out += fmt.Sprint(p.X, ",", p.Y, " ", p.Image.Rect.Dx(), "x", p.Image.Rect.Dy())
	}
	return out
}

func TestPictures(t *testing.T) {
	m := film{fps: 25, gop: 25, frames: 1500, sound: 60000, shows: []show{
		{from: 500, x: 100, y: 900, w: 300, h: 20}, {from: 1500}, {from: 2000, x: 7, y: 8, w: 9, h: 10},
		{from: 2500, x: 1, y: 2, w: 3, h: 4}, {from: 3000}, {from: 40000, x: 5, y: 5, w: 5, h: 5}, {from: 42000}}}
	play(t, m, nil, func(r *rig) {
		if s, stays := r.Pictures(); s != nil || stays != 0 {
			t.Error("a picture shows unasked")
		}
		if err := r.SetTrack(media.KindSubtitle, 5); err != nil {
			t.Fatal(err)
		}
		r.Play()
		start := time.Now()
		time.Sleep(time.Millisecond)
		var got []string
		var last *subtitle.Screen
		for time.Since(start) < 4*time.Second {
			s, stays := r.Pictures()
			if s != last {
				got, last = append(got, fmt.Sprint(time.Since(start).Round(100*time.Millisecond), " ", where(s))), s
			}
			if stays <= 0 {
				t.Fatal("nothing moves while it plays")
			}
			time.Sleep(stays)
		}
		want := "[500ms 100,900 300x20 1.5s  2s 7,8 9x10 2.5s 1,2 3x4 3s ]"
		if fmt.Sprint(got) != want {
			t.Errorf("got  %v\nwant %v", got, want)
		}
		if cues, _ := r.Cues(); len(cues) != 0 {
			t.Error("it has text too")
		}
		r.Pause()
		for _, c := range []struct {
			ms   int
			want string
		}{{40500, "5,5 5x5"}, {1000, "100,900 300x20"}, {2700, "1,2 3x4"}, {43000, ""}, {2100, "7,8 9x10"},
			// Without the packet that ends it, it must not stay for good.
			{30000, ""}} {
			r.Seek(time.Duration(c.ms) * time.Millisecond)
			time.Sleep(time.Second)
			if s, stays := r.Pictures(); where(s) != c.want || stays != 0 {
				t.Errorf("at %d ms: %q for %v, want %q", c.ms, where(s), stays, c.want)
			}
		}
		r.SetTrack(media.KindSubtitle, Off)
		if s, _ := r.Pictures(); s != nil {
			t.Error("it shows although it is off")
		}
	})
	// One that began long before the key frame of a seek.
	synctest.Test(t, func(t *testing.T) {
		m := film{fps: 25, gop: 25, frames: 500, shows: []show{{from: 5000, x: 1, y: 1, w: 9, h: 9}, {from: 12000}}}
		p := silentPlayer(&Options{Audio: Off, Subtitle: 5})
		p.decoder, p.can = (&numbers{}).open, true
		p.again = func() (media.Demuxer, error) { return m.demuxer(), nil }
		p, err := p.start(m.demuxer())
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		var told atomic.Int32
		defer p.Watch(func() {
			if s, _ := p.Pictures(); s != nil {
				told.Add(1)
			}
		})()
		p.Seek(10500 * time.Millisecond)
		time.Sleep(time.Second)
		if s, _ := p.Pictures(); where(s) != "1,1 9x9" || told.Load() == 0 {
			t.Errorf("%q shows after the seek, told %d times", where(s), told.Load())
		}
	})
}

// In a transport stream each segment is a packet, and those after the first
// have earlier times. Whatever is read when, the picture is whole.
func TestPictureInPieces(t *testing.T) {
	var ps []media.Packet
	pos := int64(0)
	for _, s := range []show{{from: 1000, x: 1, y: 1, w: 5, h: 5}, {from: 2000}, {from: 2500, x: 2, y: 2, w: 6, h: 6}} {
		for i, b := range s.segments() {
			ps = append(ps, media.Packet{Track: 1, Pos: pos, PTS: int64(s.from - i*10), Data: b})
			pos += 188
		}
	}
	for _, order := range [][2]int{{0, 0}, {4, 0}, {6, 4}, {5, 2}} { // read from the first on, then all
		x := newTexts([]media.Track{{ID: 1, Kind: media.KindSubtitle, Codec: media.CodecPGS, Timescale: 1000}})
		for _, p := range ps[order[0]:] {
			x.put(p)
		}
		x.screen(1, 3*time.Second)
		for _, p := range ps[order[1]:] {
			x.put(p)
		}
		for _, p := range ps {
			if x.put(p) != (p.Pos < ps[min(order[0], order[1])].Pos) {
				t.Errorf("%v: packet at %d is new, or isn't", order, p.Pos)
			}
		}
		for ms, want := range map[int]string{900: "", 1100: "1,1 5x5", 2100: "", 2600: "2,2 6x6"} {
			s, _, ok := x.screen(1, time.Duration(ms)*time.Millisecond)
			if where(s) != want || !ok {
				t.Errorf("%v: at %d ms %q, want %q", order, ms, where(s), want)
			}
		}
	}
}

// What is kept has a bound, and it is the part around where the file is read.
func TestPicturesHeld(t *testing.T) {
	x := newTexts([]media.Track{{ID: 1, Kind: media.KindSubtitle, Codec: media.CodecPGS, Timescale: 1000},
		{ID: 2, Kind: media.KindSubtitle, Codec: media.CodecPGS, Timescale: 1000}})
	put := func(sec int) {
		for id := 1; id <= 2; id++ {
			s := show{from: sec * 1000, x: sec, y: 1, w: 3, h: 3}
			data := append(s.segments()[0], s.segments()[1]...)
			data = append(append(data, s.segments()[2]...), 0x80, 0, 0)
			data = append(data, 0x17, 0xff, 0xff)
			data = append(data, make([]byte, 0xffff)...) // a segment that says nothing
			x.put(media.Packet{Track: id, Pos: int64(sec*1000 + id), PTS: int64(sec * 1000), Data: data})
		}
	}
	at := func(sec int) string {
		s, _, _ := x.screen(1, time.Duration(sec)*time.Second)
		return where(s)
	}
	check := func(sec int) {
		t.Helper()
		sum := 0
		for _, k := range x.tracks {
			for _, h := range k.screens.packets {
				sum += h.size()
			}
			if len(k.screens.seen) != len(k.screens.packets) {
				t.Errorf("%d packets, %d are known", len(k.screens.packets), len(k.screens.seen))
			}
		}
		if sum != x.held || sum > maxHeld || sum < maxHeld/2 {
			t.Errorf("at %d s %d bytes are held, counted %d", sec, sum, x.held)
		}
		if got := at(sec); got != fmt.Sprintf("%d,1 3x3", sec) {
			t.Errorf("at %d s: %q", sec, got)
		}
	}
	for sec := range 1000 {
		put(sec)
		if got := at(sec); got != fmt.Sprintf("%d,1 3x3", sec) {
			t.Fatalf("at %d s: %q", sec, got)
		}
	}
	check(999)
	for sec := 100; sec < 600; sec++ {
		put(sec)
	}
	x.jump()
	check(599)
}

// DVB subtitles show like other pictures, and go when their page times out.
func TestDVBPictures(t *testing.T) {
	data, err := os.ReadFile("../subtitle/testdata/dvb.ts")
	if err != nil {
		t.Fatal(err)
	}
	f, err := demux.Open(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	x := newTexts(f.Tracks())
	id := f.Tracks()[0].ID
	for {
		p, err := f.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !x.put(p) {
			t.Fatalf("packet at %d is not taken", p.Pos)
		}
	}
	for ms, want := range map[int]string{500: "40,180 100x40", 1500: "", 2500: "40,180 100x40", 3500: ""} {
		s, _, ok := x.screen(id, time.Duration(ms)*time.Millisecond)
		if got := where(s); !ok || !strings.HasPrefix(got, want) || want == "" && got != "" {
			t.Errorf("at %d ms %q, want %q", ms, got, want)
		}
	}
}

// shelf is a list of screens of the program. Those at 3 seconds are damaged.
type shelf []subtitle.Screen

func (s shelf) Len() int                  { return len(s) }
func (s shelf) Start(i int) time.Duration { return s[i].Start }
func (s shelf) Screen(i int) (subtitle.Screen, error) {
	if s[i].Start == 3*time.Second {
		return subtitle.Screen{}, errors.New("damaged")
	}
	return s[i], nil
}

// Pictures that lie beside the video show as those in it do.
func TestAddLoadedPictures(t *testing.T) {
	at := func(from, to, x int) subtitle.Screen {
		return subtitle.Screen{Start: time.Duration(from) * time.Millisecond, End: time.Duration(to) * time.Millisecond,
			Pictures: []subtitle.Picture{{X: x, Image: image.NewNRGBA(image.Rect(0, 0, 2, 2))}}}
	}
	m := film{fps: 25, gop: 25, frames: 250}
	play(t, m, nil, func(r *rig) {
		id := r.AddLoaded(subtitle.Loaded{Language: "en", Label: "Signs", Forced: true,
			Pictures: shelf{at(500, 1000, 1), at(1500, 0, 2), at(2000, 0, 3), at(3000, 0, 4)}})
		tr := r.Tracks()[len(r.Tracks())-1]
		if tr.ID != id || tr.Name != "Signs" || tr.Language != "en" || !tr.Forced {
			t.Errorf("the track is %+v", tr)
		}
		if err := r.SetTrack(media.KindSubtitle, id); err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			ms   int
			want string
		}{{2500, "3,0 2x2"}, {0, ""}, {700, "1,0 2x2"}, {1200, ""}, {1700, "2,0 2x2"}, {3500, ""}} {
			r.Seek(time.Duration(c.ms) * time.Millisecond)
			time.Sleep(time.Second)
			if s, stays := r.Pictures(); where(s) != c.want || stays != 0 {
				t.Errorf("at %d ms: %q for %v, want %q", c.ms, where(s), stays, c.want)
			}
		}
		r.Seek(0)
		r.Play()
		time.Sleep(700 * time.Millisecond)
		if s, stays := r.Pictures(); where(s) != "1,0 2x2" || stays <= 0 || stays > 310*time.Millisecond {
			t.Errorf("playing: %q for %v", where(s), stays)
		}
	})
}
