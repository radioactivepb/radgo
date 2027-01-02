//go:build go1.25

package player

import (
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/dash"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

// broadcast is a film as a stream gives it: it can be a live one, and change
// its formats at turn.
type broadcast struct {
	*filmReader
	turn   time.Duration // 0 for never
	stereo bool          // the sound then has two channels, and else another rate
	told   map[int]bool  // whether the program knows the format behind turn, by track

	live   bool
	opened time.Time
	begin  time.Duration // and how much the server keeps
	nudge  chan struct{}
}

func newBroadcast(m film) *broadcast {
	return &broadcast{filmReader: m.demuxer().(*filmReader), told: map[int]bool{}}
}

func (b *broadcast) Window() (from, to time.Duration) {
	if !b.live {
		return 0, b.Duration()
	}
	if b.opened.IsZero() {
		b.opened = time.Now() // by the bubble's clock
	}
	from = time.Since(b.opened)
	return from, from + b.begin
}

func (b *broadcast) Interrupt() {
	select {
	case b.nudge <- struct{}{}:
	default:
	}
}

func (b *broadcast) Begin() time.Duration {
	b.nudge = make(chan struct{}, 1) // in the bubble
	return b.begin
}

func (b *broadcast) Duration() time.Duration {
	if b.live {
		return 0
	}
	return time.Duration(b.m.frames) * time.Second / time.Duration(b.m.fps)
}

func (b *broadcast) Seek(track int, t time.Duration) error {
	select {
	case <-b.nudge:
	default:
	}
	from, to := b.Window()
	return b.filmReader.Seek(1, min(max(t, from), to))
}

func (b *broadcast) ReadPacket() (media.Packet, error) {
	if b.next == len(b.packets) {
		return b.filmReader.ReadPacket()
	}
	p := b.packets[b.next]
	at := time.Duration(p.PTS) * time.Millisecond
	if b.live {
		if from, _ := b.Window(); at < from-time.Second { // not there any more
			b.Seek(1, from)
			return b.ReadPacket()
		}
		select {
		case <-b.nudge:
			return media.Packet{}, media.ErrInterrupted
		case <-time.After(time.Until(b.opened.Add(at - b.begin - 3*time.Second))):
		}
	}
	p.Pos = -1
	after := b.turn > 0 && at >= b.turn
	if after != b.told[p.Track] {
		b.told[p.Track] = after
		t := b.tracks[p.Track-1]
		if after {
			b.change(&t)
		}
		return media.Packet{}, &media.FormatChange{Track: t}
	}
	if b.next++; after && p.Track == 2 {
		var data []byte
		for i := 0; i < len(p.Data); i += 2 {
			if b.stereo {
				data = append(data, p.Data[i:i+2]...)
			}
			if b.stereo || i%4 == 0 {
				data = append(data, p.Data[i:i+2]...)
			}
		}
		p.Data = data
	}
	return p, nil
}

func (b *broadcast) change(t *media.Track) {
	switch {
	case t.Kind == media.KindVideo:
		t.Codec = "digits"
	case b.stereo:
		t.Channels = 2
	default:
		t.SampleRate /= 2
	}
}

// Picture and sound go on, in time, where their formats change, and after seeks
// over such a place.
func TestTurn(t *testing.T) {
	for _, stereo := range []bool{true, false} {
		dec := &numbers{depth: 2}
		b := newBroadcast(film{fps: 25, gop: 25, frames: 250, sound: 10000})
		b.turn, b.stereo = 5*time.Second, stereo
		playWith(t, b, dec, nil, func(r *rig) {
			var opened []string
			r.Player.decoder = func(t media.Track, o *decode.Options) (frameDecoder, error) {
				opened = append(opened, t.Codec)
				t.Codec = "numbers"
				return dec.open(t, o)
			}
			r.screen.reopen = func(t media.Track) (frameDecoder, error) { return r.Player.decoder(t, nil) }
			r.Play()
			time.Sleep(4 * time.Second)
			check := func(want int) {
				t.Helper()
				got := r.watch(60, 2*time.Second)
				if len(got) < 49 || len(got) > 52 || got[0].n < want-2 || got[0].n > want+1 {
					t.Errorf("%d pictures from %d on, want 50 from %d on", len(got), got[0].n, want)
				}
				if stereo {
					r.inTime(got, 25)
				}
			}
			check(100)
			if len(opened) != 1 || opened[0] != "digits" {
				t.Errorf("decoders of %v", opened)
			}
			heard := map[int]bool{}
			for _, h := range r.out.all() {
				heard[h.n] = true
			}
			missing := 0
			for n := 1; n < 5900; n++ {
				if !heard[n] && (stereo || n < 4900 || n > 5100 && n%2 == 0 && !heard[n-1] && !heard[n+1]) {
					missing++
				}
			}
			if missing > 1 {
				t.Errorf("%d frames of sound were not heard", missing)
			}
			for _, at := range []int{4, 7, 2} {
				r.Seek(time.Duration(at) * time.Second)
				time.Sleep(200 * time.Millisecond)
				r.out.mu.Lock()
				r.out.heard = nil
				r.out.mu.Unlock()
				check(at*25 + 5)
			}
			if s := r.Stats(); s.Gaps > 3 {
				t.Errorf("%+v", s)
			}
			r.Seek(8 * time.Second)
			if err := r.wait(); err != nil || r.Position() != 10*time.Second {
				t.Errorf("it ended at %v: %v", r.Position(), err)
			}
		})
	}
}

// A live stream begins near its newest moment and can go back to what the server
// has.
func TestLive(t *testing.T) {
	b := newBroadcast(film{fps: 25, gop: 25, frames: 25 * 400, sound: 400_000})
	b.live, b.begin = true, 15*time.Second
	for i := range b.tracks {
		b.tracks[i].Duration = 0
	}
	playWith(t, b, &numbers{depth: 2}, nil, func(r *rig) {
		near := func(want time.Duration) {
			t.Helper()
			got := r.watch(60, time.Second)
			if want < 30*time.Second { // the samples have numbers up to 32767
				r.inTime(got, 25)
			}
			p := r.Position()
			if p < want+800*time.Millisecond || p > want+1100*time.Millisecond {
				t.Errorf("after a second it is at %v, want a second past %v", p, want)
			}
			if at := time.Duration(got[len(got)-1].n) * 40 * time.Millisecond; at < p-60*time.Millisecond || at > p+60*time.Millisecond {
				t.Errorf("it shows %v at %v", at, p)
			}
		}
		if p := r.Position(); p != 15*time.Second || !r.CanSeek() || r.Duration() != 0 {
			t.Errorf("it begins at %v, %v long", p, r.Duration())
		}
		r.Play()
		near(15 * time.Second)
		time.Sleep(4 * time.Second)
		if from, to := r.Window(); from != 5*time.Second || to != 20*time.Second {
			t.Errorf("the window is %v to %v", from, to)
		}
		r.Seek(10 * time.Second)
		near(10 * time.Second)
		r.Seek(0) // what there is
		near(6 * time.Second)
		r.Seek(time.Hour)
		near(22 * time.Second)
		r.Pause()
		time.Sleep(10 * time.Second)
		r.Play()
		near(23 * time.Second)
		r.Pause()
		time.Sleep(2 * time.Minute)
		r.Play()
		from, _ := r.Window()
		near(from)
		if s := r.Stats(); s.Dropped > 105 || s.Gaps > 5 {
			t.Errorf("%+v", s)
		}
		if err := r.Err(); err != nil {
			t.Error(err)
		}
	})
}

type transport struct{ http.Handler }

func (h transport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	res := w.Result()
	res.Request = r
	return res, nil
}

// A tone goes on from AAC at 24 kHz to Opus and back.
func TestTurnCodecs(t *testing.T) {
	set := func(codecs, init, media string) string {
		return `<AdaptationSet mimeType="audio/mp4" codecs="` + codecs + `"><SegmentTemplate duration="2" initialization="` + init + `" media="` + media + `"/><Representation id="` + codecs + `"/></AdaptationSet>`
	}
	aac, opus := set("mp4a.40.2", "number/i2.mp4", "number/2-00$Number$.m4s"), set("opus", "vp9/i2.mp4", "vp9/2-$Number$.m4s")
	files := http.FileServer(http.Dir("../dash/testdata"))
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m.mpd" {
			io.WriteString(w, `<MPD type="static"><Period duration="PT6S">`+aac+`</Period><Period duration="PT4S">`+opus+`</Period><Period duration="PT6S">`+aac+`</Period></MPD>`)
			return
		}
		files.ServeHTTP(w, r)
	})
	synctest.Test(t, func(t *testing.T) {
		d, err := dash.Open(t.Context(), "http://example.org/m.mpd", &dash.Options{Client: &http.Client{Transport: transport{h}}})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		var out *speaker
		p := silentPlayer(nil)
		p.output, p.can = openSpeaker(&out), true
		if p, err = p.start(d); err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		// tone checks that it is heard for a while.
		tone := func(from time.Duration) {
			t.Helper()
			p.Play()
			p.Wait(t.Context())
			all := out.all()
			rate := out.src.Format().SampleRate
			if got := time.Duration(len(all)) * time.Second / time.Duration(rate); got < 16*time.Second-from-50*time.Millisecond || got > 16*time.Second-from+100*time.Millisecond {
				t.Errorf("from %v: %v of sound", from, got)
			}
			n := rate / 50
			for i := n; i+n < len(all)-5*n; i += n {
				sum, cross := 0.0, 0
				for k := i; k < i+n; k++ {
					sum += float64(all[k].n) * float64(all[k].n)
					if all[k].n >= 0 != (all[k-1].n >= 0) {
						cross++
					}
				}
				at := from + time.Duration(i)*time.Second/time.Duration(rate)
				if at > 5940*time.Millisecond && at < 6*time.Second {
					continue // the last packet of a period is there only if most of it is in it
				}
				if loud := math.Sqrt(sum / float64(n)); loud < 1500 || cross < 15 || cross > 20 {
					t.Errorf("at %v: loudness %.0f, %d crossings", at, loud, cross)
				}
			}
		}
		tone(0)
		for _, from := range []time.Duration{9 * time.Second, time.Second} {
			out.mu.Lock()
			out.heard = nil
			out.mu.Unlock()
			if err := p.Seek(from); err != nil {
				t.Fatal(err)
			}
			tone(from)
		}
	})
}

// Captions are read of what comes after a change too, if it can have any.
func TestTurnCaptions(t *testing.T) {
	plain, mpeg := media.Track{ID: 1, Kind: media.KindVideo, Timescale: 1000, Codec: media.CodecVP9}, media.Track{ID: 1, Kind: media.KindVideo, Timescale: 1000, Codec: media.CodecMPEG2}
	x := newTexts([]media.Track{plain})
	x.watch(&plain)
	if x.sources[1] != nil {
		t.Fatal("captions in VP9")
	}
	x.turn(mpeg)
	s := x.sources[1]
	if s == nil || s.off || s.inside == nil {
		t.Fatalf("none in MPEG-2: %+v", s)
	}
	dec := s.readers[byFeed].dec
	x.turn(plain)
	if !s.off {
		t.Error("they are still looked for")
	}
	x.decode(media.Packet{Track: 1}, byFeed)
	x.flush(byFeed)
	x.turn(mpeg)
	if x.sources[1] != s || s.off || s.readers[byFeed].dec == dec {
		t.Error("the old decoder goes on")
	}
}
