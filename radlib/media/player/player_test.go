//go:build go1.25

package player

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
	"git.radon.win/radon/radgo/radlib/sys/sound"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

type rig struct {
	*Player
	t   *testing.T
	dec *numbers
	out *speaker
	d   media.Demuxer
}

// A decoder that takes time (cost) can't be used with seeks: the bubble's clock
// stands still while a goroutine waits for a mutex.

// play runs f with a Player of the film, in a bubble with a clock of its own.
func play(t *testing.T, m film, o *Options, f func(r *rig)) {
	t.Helper()
	playWith(t, m.demuxer(), &numbers{depth: 2}, o, f)
}

func playWith(t *testing.T, d media.Demuxer, dec *numbers, o *Options, f func(r *rig)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		r := &rig{t: t, dec: dec, d: d}
		p := silentPlayer(o)
		p.output, p.decoder = openSpeaker(&r.out), r.dec.open
		_, p.can = d.(media.Seeker)
		p, err := p.start(d)
		if err != nil {
			t.Fatal(err)
		}
		r.Player = p
		f(r)
		p.Close()
		if r.dec.wrong != nil {
			t.Error(r.dec.wrong)
		}
		if r.dec.out != 0 {
			t.Errorf("%d frames were not released", r.dec.out)
		}
	})
}

type seen struct {
	at time.Time
	n  int
}

// watch asks for frames as a display with hz does, for a while, and returns
// the changes.
func (r *rig) watch(hz int, d time.Duration) []seen {
	var out []seen
	last := -1
	start := time.Now()
	for i := 1; time.Since(start) < d; i++ {
		if f := r.Frame(); f != nil {
			if n := number(f); n != last {
				out = append(out, seen{time.Now(), n})
				last = n
			}
			f.Release()
		}
		time.Sleep(time.Until(start.Add(time.Duration(i) * time.Second / time.Duration(hz))))
	}
	return out
}

func (r *rig) wait() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return r.Wait(ctx)
}

// inTime checks that each frame was shown close to its sound.
func (r *rig) inTime(got []seen, fps int) {
	r.t.Helper()
	when := map[int]time.Time{}
	for _, h := range r.out.all() {
		when[h.n] = h.at
	}
	checked := 0
	for _, s := range got[1:] {
		at, ok := when[s.n*1000/fps+1]
		if !ok {
			continue
		}
		checked++
		if off := s.at.Sub(at); off < -30*time.Millisecond || off > 40*time.Millisecond {
			r.t.Errorf("frame %d was shown %v after its sound", s.n, off)
		}
	}
	if checked < len(got)/2 {
		r.t.Errorf("only %d of %d frames have sound", checked, len(got))
	}
}

func TestPlayToTheEnd(t *testing.T) {
	play(t, film{fps: 25, gop: 25, frames: 75, sound: 3000}, nil, func(r *rig) {
		if d := r.Duration(); d != 3*time.Second {
			t.Errorf("duration %v", d)
		}
		if f := r.watch(60, 100*time.Millisecond); len(f) != 1 || f[0].n != 0 {
			t.Errorf("paused at the start it shows %v", f)
		}
		r.Play()
		got := r.watch(60, 3100*time.Millisecond)
		if len(got) != 75 {
			t.Errorf("%d frames were shown, want all 75", len(got))
		}
		r.inTime(got, 25)
		if err := r.wait(); err != nil || r.State() != Ended {
			t.Errorf("%v, %v", err, r.State())
		}
		if p := r.Position(); p != 3*time.Second {
			t.Errorf("it ended at %v", p)
		}
		if s := r.Stats(); s.Shown != 75 || s.Dropped != 0 || s.Skipped != 0 || s.Gaps != 0 {
			t.Errorf("%+v", s)
		}
		r.Play() // again from the start
		if got := r.watch(60, 500*time.Millisecond); got[len(got)-1].n < 8 || got[len(got)-1].n > 13 {
			t.Errorf("played again, it shows frame %v after half a second", got[len(got)-1].n)
		}
	})
}

// At the display's own rate each frame is shown once, although the position of
// the sound moves in steps.
func TestSixtyOnSixty(t *testing.T) {
	play(t, film{fps: 60, gop: 60, frames: 300, sound: 5000}, nil, func(r *rig) {
		r.Play()
		time.Sleep(200 * time.Millisecond) // the clock settles
		got := r.watch(60, 4*time.Second)
		if n := len(got); n < 237 {
			t.Errorf("%d different frames in 4 s, want about 240: %+v", n, r.Stats())
		}
	})
}

func TestSeek(t *testing.T) {
	for _, apart := range []int{0, 700, -700} {
		play(t, film{fps: 25, gop: 50, frames: 250, sound: 10000, apart: apart}, nil, func(r *rig) {
			r.Seek(5500 * time.Millisecond)
			if p := r.Position(); p != 5500*time.Millisecond {
				t.Errorf("at once the position is %v", p)
			}
			time.Sleep(200 * time.Millisecond)
			if f := r.watch(60, 100*time.Millisecond); len(f) != 1 || f[0].n != 137 {
				t.Errorf("paused, it shows %v, want 137", f)
			}
			r.Play()
			time.Sleep(200 * time.Millisecond)
			r.Seek(2020 * time.Millisecond)
			time.Sleep(200 * time.Millisecond)
			got := r.watch(60, time.Second)
			r.inTime(got, 25)
			if n := got[0].n; n < 50 || n > 56 {
				t.Errorf("after the second seek it shows %d", n)
			}
			// All sound from the place on was heard, and none of before.
			first := 0
			for i, h := range r.out.all() {
				if h.n < 5000 {
					first = i
					break
				}
			}
			if n := r.out.all()[first].n; n < 2018 || n > 2023 {
				t.Errorf("the sound began at %d, want 2021", n)
			}
			r.SeekKey(7 * time.Second)
			time.Sleep(100 * time.Millisecond)
			if p := r.Position(); p < 6*time.Second || p > 6200*time.Millisecond {
				t.Errorf("the key frame before 7 s is at 6 s, but the position is %v", p)
			}
			r.Seek(time.Hour)
			if err := r.wait(); err != nil {
				t.Error(err)
			}
			if f := r.Frame(); f == nil || number(f) != 249 {
				t.Error("past the end the last frame isn't shown")
			} else {
				f.Release()
			}
		})
	}
}

// A seek bar that is dragged asks for many places; only the last one counts.
// Where a file leaves frames out, the one before is what a moment shows.
func TestSeekBetweenFrames(t *testing.T) {
	d := film{fps: 25, gop: 50, frames: 250, sound: 10000}.demuxer().(*filmReader)
	d.packets = slices.DeleteFunc(d.packets, func(p media.Packet) bool { return p.Track == 1 && p.PTS >= 4800 && p.PTS < 5600 })
	playWith(t, d, &numbers{depth: 2}, nil, func(r *rig) {
		for _, c := range []struct{ at, want int }{{4760, 119}, {4800, 119}, {5040, 119}, {5599, 119}, {5600, 140}, {5610, 140}} {
			r.Seek(time.Duration(c.at) * time.Millisecond)
			time.Sleep(200 * time.Millisecond)
			if f := r.watch(60, 100*time.Millisecond); len(f) != 1 || f[0].n != c.want {
				t.Errorf("at %d ms it shows %v, want %d", c.at, f, c.want)
			}
		}
		r.Seek(5040 * time.Millisecond)
		time.Sleep(200 * time.Millisecond)
		r.watch(60, 100*time.Millisecond)
		r.Step()
		if f := r.watch(60, 100*time.Millisecond); len(f) != 1 || f[0].n != 140 {
			t.Errorf("a step on it shows %v, want 140", f)
		}
	})
}

func TestScrub(t *testing.T) {
	play(t, film{fps: 25, gop: 50, frames: 1000, sound: 30000}, nil, func(r *rig) {
		r.Play()
		for i := range 200 {
			r.Seek(time.Duration(i*100) * time.Millisecond)
			if i%3 == 0 {
				time.Sleep(time.Duration(i%7) * time.Millisecond)
			}
		}
		time.Sleep(300 * time.Millisecond)
		if p := r.Position(); p < 19900*time.Millisecond || p > 20300*time.Millisecond {
			t.Errorf("it is at %v", p)
		}
	})
}

func TestPauseAndStep(t *testing.T) {
	play(t, film{fps: 25, gop: 25, frames: 100, sound: 4000}, nil, func(r *rig) {
		r.Play()
		r.watch(60, time.Second)
		r.Pause()
		time.Sleep(50 * time.Millisecond)
		at := r.Position()
		n := r.watch(60, time.Second)
		if len(n) != 1 || r.Position() != at || r.State() != Paused {
			t.Errorf("paused: %v, %v then %v, %v", n, at, r.Position(), r.State())
		}
		r.Step()
		r.Step()
		time.Sleep(50 * time.Millisecond)
		m := r.watch(60, 100*time.Millisecond)
		if m[0].n != n[0].n+2 || r.Position() != time.Duration(m[0].n*40)*time.Millisecond {
			t.Errorf("two steps from %d is %d at %v", n[0].n, m[0].n, r.Position())
		}
		r.Play()
		time.Sleep(100 * time.Millisecond)
		r.inTime(r.watch(60, time.Second), 25)
	})
}

func TestSpeed(t *testing.T) {
	play(t, film{fps: 25, gop: 25, frames: 500, sound: 20000}, nil, func(r *rig) {
		r.Play()
		r.SetSpeed(2)
		start := time.Now()
		r.watch(60, 3*time.Second)
		if d := r.Position() - 2*time.Since(start); d < -250*time.Millisecond || d > 100*time.Millisecond {
			t.Errorf("at twice the speed it is at %v after 3 s", r.Position())
		}
		at := r.Position()
		r.SetSpeed(0.5)
		r.watch(60, 2*time.Second)
		if d := r.Position() - at; d < 900*time.Millisecond || d > 1250*time.Millisecond {
			t.Errorf("at half the speed 2 s are %v", d)
		}
	})
}

// Without a device the computer's clock counts.
func TestNoDevice(t *testing.T) {
	for _, sounds := range []int{0, 2000, 4000} {
		synctest.Test(t, func(t *testing.T) {
			p := silentPlayer(nil)
			dec := &numbers{}
			p.output = func(context.Context, audio.Source, *sound.PlayOptions) (output, error) { return nil, sound.ErrNoDevice }
			p.decoder, p.can = dec.open, true
			p, err := p.start(film{fps: 25, gop: 25, frames: 75, sound: sounds}.demuxer())
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			r := &rig{Player: p, t: t}
			start := time.Now()
			p.Play()
			go func() {
				if err := r.wait(); err != nil {
					t.Error(err)
				}
				if d := time.Since(start); d < 2900*time.Millisecond || d > 3200*time.Millisecond {
					t.Errorf("3 s took %v", d)
				}
			}()
			if got := r.watch(60, 4*time.Second); len(got) != 75 {
				t.Errorf("%d frames", len(got))
			}
			if sounds > 0 && !errors.Is(p.Stats().AudioErr, sound.ErrNoDevice) {
				t.Errorf("AudioErr is %v", p.Stats().AudioErr)
			}
		})
	}
}

func TestDeviceLost(t *testing.T) {
	play(t, film{fps: 25, gop: 25, frames: 75, sound: 3000}, nil, func(r *rig) {
		r.Play()
		r.watch(60, time.Second)
		r.out.mu.Lock()
		r.out.dead = sound.ErrDeviceLost
		r.out.mu.Unlock()
		if got := r.watch(60, 1500*time.Millisecond); len(got) < 35 {
			t.Errorf("%d frames in 1.5 s after the device was lost", len(got))
		}
		if err := r.wait(); err != nil || !errors.Is(r.Stats().AudioErr, sound.ErrDeviceLost) {
			t.Errorf("%v, %+v", err, r.Stats())
		}
	})
}

// The sound comes back with a device, but a file with sound only waits for the
// user.
func TestDeviceBack(t *testing.T) {
	for _, frames := range []int{500, 0} {
		synctest.Test(t, func(t *testing.T) {
			r := &rig{t: t, dec: &numbers{}}
			p := silentPlayer(nil)
			var gone atomic.Bool
			plug := make(chan []sound.Device)
			var waits atomic.Bool
			open := openSpeaker(&r.out)
			p.output = func(ctx context.Context, src audio.Source, o *sound.PlayOptions) (output, error) {
				if gone.Load() {
					return nil, sound.ErrNoDevice
				}
				return open(ctx, src, o)
			}
			p.devices = func(ctx context.Context, fn func([]sound.Device)) error {
				fn(nil)
				waits.Store(true)
				defer waits.Store(false)
				for {
					select {
					case ds := <-plug:
						fn(ds)
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			}
			p.decoder, p.can = r.dec.open, true
			m := film{fps: 25, gop: 25, frames: frames, sound: 20000}
			p, err := p.start(m.demuxer())
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			r.Player = p
			p.Play()
			time.Sleep(2 * time.Second)
			synctest.Wait()
			gone.Store(true)
			r.out.mu.Lock()
			r.out.dead = sound.ErrDeviceLost
			r.out.mu.Unlock()
			time.Sleep(3 * time.Second)
			at := p.Position()
			if frames == 0 {
				if p.State() != Failed || !errors.Is(p.Err(), sound.ErrDeviceLost) || at < 1900*time.Millisecond || at > 2100*time.Millisecond {
					t.Errorf("without a device: %v, %v at %v", p.State(), p.Err(), at)
				}
				p.Play()
				time.Sleep(time.Second)
				if p.State() != Failed || !errors.Is(p.Err(), sound.ErrNoDevice) || p.Position() != at {
					t.Errorf("still without a device: %v, %v at %v", p.State(), p.Err(), p.Position())
				}
				gone.Store(false)
				p.Play()
			} else {
				if p.State() != Playing || at < 4900*time.Millisecond {
					t.Errorf("without a device: %v at %v", p.State(), at)
				}
				gone.Store(false)
				plug <- []sound.Device{{ID: "a"}}
			}
			time.Sleep(time.Second)
			synctest.Wait()
			if h, ok := r.hear(m); !ok || (h-p.Position()).Abs() > 40*time.Millisecond || p.State() != Playing || p.Err() != nil || p.Stats().AudioErr != nil {
				t.Errorf("with a device again: %v at %v, the sound is of %v, %v; %v", p.State(), p.Position(), h, ok, p.Stats().AudioErr)
			}
			if d := p.Position() - at; d < 800*time.Millisecond || d > 1100*time.Millisecond {
				t.Errorf("it went on by %v in a second", d)
			}
			if waits.Load() {
				t.Error("it still waits for a device")
			}
			if err := r.wait(); err != nil {
				t.Error(err)
			}
		})
	}
}

// Sound that begins later or is shorter than the picture.
func TestShortSound(t *testing.T) {
	play(t, film{fps: 25, gop: 25, frames: 100, sound: 1000, soundStart: 500}, nil, func(r *rig) {
		r.Play()
		got := r.watch(60, 4100*time.Millisecond)
		if len(got) != 100 {
			t.Errorf("%d frames", len(got))
		}
		start := time.Time{}
		for _, h := range r.out.all() {
			if h.n > 0 {
				start = h.at
				break
			}
		}
		for _, s := range got {
			if s.n == 12 { // at 480 ms
				if d := start.Sub(s.at); d < -20*time.Millisecond || d > 50*time.Millisecond {
					t.Errorf("the sound of 500 ms came %v after the picture of 480", d)
				}
			}
		}
		if err := r.wait(); err != nil || r.State() != Ended {
			t.Error(err, r.State())
		}
		// A seek to before and to behind the sound.
		r.Seek(200 * time.Millisecond)
		time.Sleep(100 * time.Millisecond)
		n := len(r.out.all())
		r.Play()
		time.Sleep(time.Second)
		for i, h := range r.out.all()[n:] {
			if h.n > 0 {
				if i < 280 || i > 320 {
					t.Errorf("after a seek to 200 ms the sound begins %d ms later", i)
				}
				break
			}
		}
		r.Seek(3 * time.Second)
		if err := r.wait(); err != nil {
			t.Error(err)
		}
	})
}

// Frames that nobody asks for don't stop the rest.
func TestHidden(t *testing.T) {
	play(t, film{fps: 25, gop: 25, frames: 100, sound: 4000}, nil, func(r *rig) {
		r.Play()
		time.Sleep(3 * time.Second)
		got := r.watch(60, 500*time.Millisecond)
		if len(got) < 11 {
			t.Errorf("%d frames in half a second", len(got))
		}
		r.inTime(got[1:], 25)
		if err := r.wait(); err != nil {
			t.Error(err)
		}
	})
}

// A computer that is too slow keeps up by leaving frames out.
func TestTooSlow(t *testing.T) {
	d := film{fps: 25, gop: 25, frames: 500, sound: 20000}.demuxer()
	playWith(t, d, &numbers{cost: 60 * time.Millisecond, depth: 1}, nil, func(r *rig) {
		r.Play()
		r.watch(60, 5*time.Second)
		for range 10 {
			f := r.Frame()
			if lag := r.Position() - f.Time; lag > 1200*time.Millisecond {
				t.Errorf("the picture is %v behind", lag)
			}
			f.Release()
			r.watch(60, 500*time.Millisecond)
		}
		if s := r.Stats(); s.Skipped == 0 || s.Shown < 50 || s.Gaps != 0 {
			t.Errorf("%+v", s)
		}
	})
}

func TestDecoderLost(t *testing.T) {
	play(t, film{fps: 25, gop: 25, frames: 125, sound: 5000}, nil, func(r *rig) {
		r.Play()
		r.watch(60, 1500*time.Millisecond)
		r.dec.mu.Lock()
		r.dec.fail = decode.ErrLost
		r.dec.mu.Unlock()
		r.watch(60, 500*time.Millisecond)
		got := r.watch(60, time.Second)
		if len(got) < 24 || r.dec.opened != 2 {
			t.Errorf("%d frames, opened %d times", len(got), r.dec.opened)
		}
		r.inTime(got, 25)
		if err := r.wait(); err != nil {
			t.Error(err)
		}
	})
}

func TestReadError(t *testing.T) {
	d := film{fps: 25, gop: 25, frames: 50, sound: 2000}.demuxer().(*filmReader)
	bad := errors.New("the disk is gone")
	d.fail = bad
	playWith(t, d, &numbers{}, nil, func(r *rig) {
		r.Play()
		if err := r.wait(); !errors.Is(err, bad) || r.State() != Failed {
			t.Errorf("%v, %v", err, r.State())
		}
	})
}

// A stall of the file stops picture and sound together.
func TestStall(t *testing.T) {
	for _, sounds := range []int{0, 10000} {
		d := film{fps: 25, gop: 25, frames: 250, sound: sounds}.demuxer().(*filmReader)
		n := 0
		d.stall = func() {
			if n++; n == 200 {
				time.Sleep(5 * time.Second)
			}
		}
		playWith(t, d, &numbers{}, nil, func(r *rig) {
			r.Play()
			got := r.watch(60, 16*time.Second)
			if err := r.wait(); err != nil {
				t.Error(err)
			}
			if len(got) < 230 {
				t.Errorf("sound %d: %d of 250 frames, %+v", sounds, len(got), r.Stats())
			}
		})
	}
}

func TestLoop(t *testing.T) {
	play(t, film{fps: 25, gop: 25, frames: 25, sound: 1000}, nil, func(r *rig) {
		r.SetLoop(true)
		r.Play()
		if got := r.watch(60, 4*time.Second); len(got) < 80 {
			t.Errorf("%d frames in 4 s", len(got))
		}
		r.SetLoop(false)
		if err := r.wait(); err != nil {
			t.Error(err)
		}
	})
}

func TestTracks(t *testing.T) {
	play(t, film{fps: 25, gop: 25, frames: 250, sound: 10000}, &Options{Audio: Off}, func(r *rig) {
		r.Play()
		r.watch(60, 2*time.Second)
		if r.out != nil {
			t.Error("there is sound")
		}
		if err := r.SetTrack(media.KindAudio, 2); err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
		got := r.watch(60, time.Second)
		if got[0].n < 55 || got[0].n > 65 {
			t.Errorf("it went on at %d", got[0].n)
		}
		r.inTime(got, 25)
		r.SetTrack(media.KindVideo, Off)
		time.Sleep(100 * time.Millisecond)
		if f := r.Frame(); f != nil {
			t.Error("there is a picture")
		}
		at := r.Position()
		time.Sleep(time.Second)
		if d := r.Position() - at; d < 900*time.Millisecond || d > 1100*time.Millisecond {
			t.Errorf("in a second the sound went on by %v", d)
		}
		if err := r.SetTrack(media.KindAudio, 7); err == nil {
			t.Error("there is no track 7")
		}
	})
}

func shown(p *Player) string {
	cues, _ := p.Cues()
	var s []string
	for _, c := range cues {
		s = append(s, c.Text)
	}
	return strings.Join(s, "|")
}

func TestSubtitles(t *testing.T) {
	m := film{fps: 25, gop: 25, frames: 500, sound: 20000, texts: []text{
		{500, 1500, "one"}, {1000, 2000, "two"}, {3010, 3500, "<i>three</i>"}, {15000, 16000, "late"}}}
	play(t, m, nil, func(r *rig) {
		if id := r.Track(media.KindSubtitle); id != Off {
			t.Errorf("track %d shows unasked", id)
		}
		if err := r.SetTrack(media.KindSubtitle, 4); !errors.Is(err, ErrUnsupported) {
			t.Errorf("subtitles that are pictures: %v", err)
		}
		if err := r.SetTrack(media.KindSubtitle, 2); err == nil {
			t.Error("sound was taken for subtitles")
		}
		if err := r.SetTrack(media.KindSubtitle, 3); err != nil {
			t.Fatal(err)
		}
		if n := len(r.Chapters()); n != 2 {
			t.Errorf("%d chapters", n)
		}
		r.Play()
		start := time.Now()
		time.Sleep(time.Millisecond) // for it to begin
		// Asking only when Cues says so must bring each change in time.
		type change struct {
			at int64
			s  string
		}
		var got []change
		last := ""
		for time.Since(start) < 4*time.Second {
			cues, stays := r.Cues()
			if s := shown(r.Player); s != last {
				got, last = append(got, change{time.Since(start).Milliseconds(), s}), s
			}
			if len(cues) == 1 && cues[0].Text == "three" && (cues[0].Runs == nil || !cues[0].Runs[0].Italic) {
				t.Error("the style is lost")
			}
			if stays <= 0 {
				t.Fatal("nothing moves while it plays")
			}
			time.Sleep(stays)
		}
		want := []change{{500, "one"}, {1000, "one|two"}, {1500, "two"}, {2000, ""}, {3010, "three"}, {3500, ""}}
		if len(got) != len(want) {
			t.Fatalf("got %v", got)
		}
		for i, w := range want {
			if d := got[i].at - w.at; got[i].s != w.s || d < -30 || d > 60 {
				t.Errorf("got %v, want %v", got[i], w)
			}
		}
		r.Pause()
		news := make(chan struct{}, 1)
		defer r.Watch(func() {
			if shown(r.Player) == "late" {
				select {
				case news <- struct{}{}:
				default:
				}
			}
		})()
		r.Seek(15500 * time.Millisecond)
		select {
		case <-news:
		case <-time.After(time.Second):
			t.Error("nobody told of the subtitle at the place of the seek")
		}
		if _, stays := r.Cues(); stays != 0 {
			t.Errorf("paused, it stays %v", stays)
		}
		// What was read before isn't there twice.
		r.Seek(1200 * time.Millisecond)
		time.Sleep(time.Second)
		if s := shown(r.Player); s != "one|two" {
			t.Errorf("after a seek back: %q", s)
		}
		s, err := subtitle.Parse(strings.NewReader("1\n00:00:01,000 --> 00:00:09,000\nbeside\n"))
		if err != nil {
			t.Fatal(err)
		}
		before := r.Tracks()
		id := r.AddSubtitles(s, "film.srt", "de")
		if id != 5 || len(r.Tracks()) != len(before)+1 {
			t.Errorf("the script is track %d of %v", id, r.Tracks())
		}
		if err := r.SetTrack(media.KindSubtitle, id); err != nil {
			t.Fatal(err)
		}
		if s := shown(r.Player); s != "beside" {
			t.Errorf("of the script: %q", s)
		}
		r.SetTrack(media.KindSubtitle, Off)
		if s := shown(r.Player); s != "" {
			t.Errorf("switched off: %q", s)
		}
	})
	// One that began long before the key frame of a seek.
	for _, late := range []bool{false, true} { // the subtitles are switched on after
		synctest.Test(t, func(t *testing.T) {
			m := m
			m.texts = []text{{5000, 11000, "long"}}
			p := silentPlayer(&Options{Audio: Off, Subtitle: 3})
			p.decoder, p.can = (&numbers{}).open, true
			p.again = func() (media.Demuxer, error) { return m.demuxer(), nil }
			p, err := p.start(m.demuxer())
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if late {
				p.SetTrack(media.KindSubtitle, Off)
			}
			p.Seek(10500 * time.Millisecond)
			time.Sleep(time.Second)
			if late {
				p.SetTrack(media.KindSubtitle, 3)
				time.Sleep(time.Second)
			}
			if s := shown(p); s != "long" {
				t.Errorf("late %v: %q shows after the seek", late, s)
			}
		})
	}
	m.forced = true
	play(t, m, nil, func(r *rig) {
		if id := r.Track(media.KindSubtitle); id != 3 {
			t.Errorf("forced ones: track %d", id)
		}
	})
	play(t, m, &Options{Subtitle: Off}, func(r *rig) {
		if id := r.Track(media.KindSubtitle); id != Off {
			t.Errorf("track %d although it is off", id)
		}
	})
}

func TestReadAhead(t *testing.T) {
	for _, noPos := range []bool{false, true} {
		m := film{fps: 25, gop: 25, frames: 1000, sound: 40000, noPos: noPos}
		play(t, m, &Options{ReadAhead: 20 * time.Second}, func(r *rig) {
			d := r.d.(*filmReader)
			r.Play()
			r.watch(60, time.Second)
			if b := r.Buffered(); b < 19*time.Second || b > 23*time.Second {
				t.Errorf("read up to %v", b)
			}
			n := d.seeks
			check := func(to time.Duration, seeks int) {
				t.Helper()
				r.Seek(to)
				time.Sleep(100 * time.Millisecond)
				got := r.watch(60, time.Second)
				r.inTime(got, 25)
				if at := time.Duration(got[0].n) * time.Second / 25; at < to || at > to+300*time.Millisecond {
					t.Errorf("a seek to %v went to %v", to, at)
				}
				if d.seeks-n != seeks {
					t.Errorf("to %v took %d seeks in the file, want %d", to, d.seeks-n, seeks)
				}
				n = d.seeks
			}
			check(9300*time.Millisecond, 0) // what is there already will do
			check(15*time.Second, 0)
			more := 1
			if !noPos {
				more = 3 // for the picture, for the sound, and to the first of them
			}
			check(3*time.Second, more)
		})
	}
}

func TestNoSeek(t *testing.T) {
	play(t, film{fps: 25, gop: 25, frames: 50, sound: 2000, noSeek: true}, nil, func(r *rig) {
		if r.CanSeek() || !errors.Is(r.Seek(0), ErrNotSeekable) || !errors.Is(r.SetTrack(media.KindAudio, Off), ErrNotSeekable) {
			t.Error("it says it can seek")
		}
		r.Play()
		if got := r.watch(60, 2100*time.Millisecond); len(got) != 50 {
			t.Errorf("%d frames", len(got))
		}
		if err := r.wait(); err != nil {
			t.Error(err)
		}
	})
}

// A file with all the sound behind the picture needs a second reader.
func TestApart(t *testing.T) {
	m := film{fps: 25, gop: 25, frames: 200, sound: 8000, apart: 1 << 20, size: 2 << 20}
	for _, again := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			r := &rig{t: t, dec: &numbers{}}
			p := silentPlayer(nil)
			p.output, p.decoder, p.can = openSpeaker(&r.out), r.dec.open, true
			if again {
				p.again = func() (media.Demuxer, error) { return m.demuxer(), nil }
			}
			p, err := p.start(m.demuxer())
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			r.Player = p
			p.Play()
			if !again {
				if s := p.Stats(); !errors.Is(s.AudioErr, media.ErrTooLarge) {
					t.Errorf("%+v", s)
				}
				return
			}
			time.Sleep(time.Second)
			got := r.watch(60, 3*time.Second)
			if len(got) < 74 {
				t.Errorf("%d frames in 3 s", len(got))
			}
			r.inTime(got, 25)
			r.Seek(time.Second)
			time.Sleep(100 * time.Millisecond)
			r.inTime(r.watch(60, time.Second), 25)
		})
	}
}

func TestWatch(t *testing.T) {
	play(t, film{fps: 25, gop: 25, frames: 50, sound: 2000}, nil, func(r *rig) {
		var n atomic.Int64
		stop := r.Watch(func() { n.Add(1); r.State() })
		r.Play()
		time.Sleep(time.Second)
		if n.Load() == 0 {
			t.Error("nothing was told of Play")
		}
		r.Pause()
		time.Sleep(time.Second)
		n.Store(0)
		r.Seek(0)
		time.Sleep(time.Second)
		if n.Load() == 0 {
			t.Error("nothing was told of Seek")
		}
		stop()
		n.Store(0)
		r.Play()
		time.Sleep(time.Second)
		if n.Load() != 0 {
			t.Error("told after stop")
		}
	})
}

func TestCloseWhilePlaying(t *testing.T) {
	play(t, film{fps: 25, gop: 25, frames: 50, sound: 2000}, nil, func(r *rig) {
		r.Play()
		r.watch(60, 300*time.Millisecond)
		done := make(chan error)
		go func() { done <- r.wait() }()
		time.Sleep(time.Millisecond)
		r.Close()
		if err := <-done; !errors.Is(err, ErrClosed) {
			t.Errorf("Wait returned %v", err)
		}
		if r.Frame() != nil {
			t.Error("a frame after Close")
		}
	})
}

func TestUnsupported(t *testing.T) {
	d := &filmReader{tracks: []media.Track{{ID: 1, Kind: media.KindVideo, Codec: "x"}, {ID: 2, Kind: media.KindAudio, Codec: "y"}}}
	if _, err := New(d, nil); !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("%v", err)
	}
	if _, err := Open(io.LimitReader(zeros{}, 1000), nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("%v", err)
	}
	if _, err := Open(io.LimitReader(zeros{}, 0), nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("%v", err)
	}
}

type zeros struct{}

func (zeros) Read(b []byte) (int, error) { clear(b); return len(b), nil }

// TestFile plays real files at their own pace, without a window, and says how
// that went: RADLIB_PLAYER_CLIP=FILE go test -v -run TestFile
func TestFile(t *testing.T) {
	name := os.Getenv("RADLIB_PLAYER_CLIP")
	if name == "" {
		t.Skip("no RADLIB_PLAYER_CLIP")
	}
	p, err := OpenFile(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	r := &rig{Player: p, t: t}
	var last time.Duration = -1
	changes, late := 0, time.Duration(0)
	ctx, cancel := context.WithCancel(context.Background())
	p.Play()
	go func() {
		defer cancel()
		if err := r.wait(); err != nil {
			t.Error(err)
		}
	}()
	start := time.Now()
	for i := 1; ctx.Err() == nil; i++ {
		if f := p.Frame(); f != nil {
			if f.Time != last {
				changes++
				last = f.Time
				late = max(late, p.Position()-f.Time)
			}
			f.Release()
		}
		time.Sleep(time.Until(start.Add(time.Duration(i) * time.Second / 60)))
	}
	t.Logf("%v in %v: %d frames, at most %v late, %+v", p.Duration(), time.Since(start), changes, late, p.Stats())
}

// A frame may stay on the graphics card unless the program says otherwise.
func TestKeepOnCard(t *testing.T) {
	for _, own := range []*decode.Options{nil, {}, {OnlySoftware: true, KeepOnCard: true}} {
		p := silentPlayer(&Options{Decode: own})
		want := decode.Options{KeepOnCard: true}
		if own != nil {
			want = *own
		}
		n := 0
		p.decoder = func(tr media.Track, o *decode.Options) (frameDecoder, error) {
			if o == nil || o.KeepOnCard != want.KeepOnCard || o.OnlySoftware != want.OnlySoftware {
				t.Errorf("of %+v the decoder gets %+v", own, o)
			}
			n++
			return (&numbers{}).open(tr, o)
		}
		p, err := p.start(film{fps: 25, gop: 25, frames: 5}.demuxer())
		if err != nil {
			t.Fatal(err)
		}
		p.Close()
		if n != 1 {
			t.Errorf("%d decoders", n)
		}
	}
}

// The clip has 75 frames, whose grey is 16 plus twice their number, in AV1, and
// a tone of 440 Hz in Opus; made with ffmpeg and SVT-AV1 for this test.
func TestClip(t *testing.T) {
	p, err := OpenFile("testdata/clip.mkv", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, n := range []int{0, 60, 7, 74, 33} {
		if err := p.Seek(time.Duration(n)*40*time.Millisecond + time.Millisecond); err != nil {
			t.Fatal(err)
		}
		for i := 0; ; i++ {
			f := p.Frame()
			if f != nil && f.Time.Round(40*time.Millisecond) == time.Duration(n)*40*time.Millisecond {
				if err := f.Load(); err != nil {
					t.Fatal(err)
				}
				if got := int(f.Planes[0][f.Stride[0]*30+30]); got < 16+2*n-2 || got > 16+2*n+2 {
					t.Errorf("frame %d has grey %d", n, got)
				}
				f.Release()
				break
			}
			if f != nil {
				f.Release()
			}
			if i == 1000 {
				t.Fatalf("frame %d doesn't come: %v, %+v", n, p.Err(), p.Stats())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// Seeks, pauses and other tracks with real decoders, for the race detector.
func TestClipUnrest(t *testing.T) {
	var out *speaker
	f, err := os.Open("testdata/clip.mkv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, err := openContainer([]byte("\x1a\x45\xdf\xa3"), f)
	if err != nil {
		t.Fatal(err)
	}
	p := silentPlayer(nil)
	p.output, p.can = openSpeaker(&out), true
	if p, err = p.start(d); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	audio := p.Track(media.KindAudio)
	p.Play()
	for i := range 150 {
		switch i % 10 {
		case 3:
			p.Toggle()
		case 5:
			p.Step()
		case 6:
			p.SetSpeed(1 + float64(i%3)/2)
		case 7:
			p.SetTrack(media.KindAudio, []int{Off, audio}[i/10%2])
		case 8:
			p.SeekKey(time.Duration(i*37%3000) * time.Millisecond)
		default:
			p.Seek(time.Duration(i*71%3000) * time.Millisecond)
		}
		if f := p.Frame(); f != nil {
			f.Release()
		}
		p.NextFrame()
		p.Stats()
		time.Sleep(time.Duration(i%5) * time.Millisecond)
	}
	p.SetTrack(media.KindAudio, audio)
	p.SetSpeed(1)
	p.Seek(2500 * time.Millisecond)
	p.Play()
	if err := (&rig{Player: p}).wait(); err != nil || p.State() != Ended {
		t.Errorf("%v, %v, %+v", err, p.State(), p.Stats())
	}
}

// A sound track that is turned on while the file is being read begins where the
// file does. The packet that is being read then is from the middle of it, and
// must not be taken for the track's first one.
func TestSoundOnDuringRead(t *testing.T) {
	m := film{fps: 25, gop: 25, frames: 1000, sound: 40000}
	d := m.demuxer().(*filmReader)
	var gate atomic.Pointer[chan struct{}]
	d.stall = func() {
		if c := gate.Load(); c != nil {
			<-*c
		}
	}
	playWith(t, d, &numbers{}, nil, func(r *rig) {
		r.Play()
		time.Sleep(time.Second)
		r.SetTrack(media.KindAudio, Off)
		time.Sleep(time.Second)
		read := make(chan struct{})
		gate.Store(&read)
		time.Sleep(5 * time.Second) // all that was read ahead has been shown
		synctest.Wait()             // so the next read is under way
		r.SetTrack(media.KindAudio, 2)
		// The read ends only when the new lane is there.
		for lanes := 0; lanes < 2; runtime.Gosched() {
			r.feed.mu.Lock()
			lanes = len(r.feed.lanes)
			r.feed.mu.Unlock()
		}
		gate.Store(nil)
		close(read)
		time.Sleep(time.Second)
		synctest.Wait() // for the new output
		h, ok := r.hear(m)
		if off := (r.Position() - h).Abs(); !ok || off > 40*time.Millisecond {
			t.Errorf("the sound is of %v (%v) at %v", h, ok, r.Position())
		}
	})
}
