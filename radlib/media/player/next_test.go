//go:build go1.25

package player

import (
	"errors"
	"math/rand/v2"
	"testing"
	"testing/synctest"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/sys/sound"
)

// album opens the films as Players. out, if not nil, is set to the speaker that
// one of them has opened last.
func album(t *testing.T, out **speaker, ms ...film) []*rig {
	var rs []*rig
	for _, m := range ms {
		r := &rig{t: t, dec: &numbers{depth: 2}, d: m.demuxer()}
		p := silentPlayer(nil)
		p.output, p.decoder = openSpeaker(&r.out), r.dec.open
		if out != nil {
			p.output = openSpeaker(out)
		}
		_, p.can = r.d.(media.Seeker)
		p, err := p.start(r.d)
		if err != nil {
			t.Fatal(err)
		}
		r.Player = p
		rs = append(rs, r)
	}
	return rs
}

// joined checks that the samples that were played are those of songs of these
// lengths, one after the other with nothing in between.
func joined(t *testing.T, hs []heard, lengths ...int) {
	t.Helper()
	i := 0
	for i < len(hs) && hs[i].n == 0 {
		i++
	}
	for k, n := range lengths {
		for want := 1; want <= n; want++ {
			if i == len(hs) || hs[i].n != want {
				got := -1
				if i < len(hs) {
					got = hs[i].n
				}
				t.Fatalf("song %d: sample %d is %d", k, want, got)
			}
			if i > 0 && hs[i].at.Sub(hs[i-1].at) > 2*time.Millisecond {
				t.Fatalf("song %d: a gap of %v before sample %d", k, hs[i].at.Sub(hs[i-1].at), want)
			}
			i++
		}
	}
	if i != len(hs) && hs[i].n != 0 {
		t.Fatalf("after all songs there is %d", hs[i].n)
	}
}

func TestNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out *speaker
		lengths := []int{3017, 40, 2503, 5000} // one shorter than the output's queue
		var ms []film
		for _, n := range lengths {
			ms = append(ms, film{sound: n})
		}
		rs := album(t, &out, ms...)
		for i := range rs[1:] {
			if err := rs[i].SetNext(rs[i+1].Player); err != nil {
				t.Fatal(err)
			}
		}
		start := time.Now()
		rs[0].SetVolume(0.5)
		rs[0].Play()
		at := time.Duration(0)
		for i, r := range rs {
			length := time.Duration(lengths[i]) * time.Millisecond
			if length > 100*time.Millisecond {
				time.Sleep(time.Until(start.Add(at + length/2)))
				if p := r.Position(); (p-length/2).Abs() > 40*time.Millisecond || r.State() != Playing || r.Volume() != 0.5 {
					t.Errorf("song %d is at %v, not %v: %v, volume %v", i, p, length/2, r.State(), r.Volume())
				}
				if i > 0 && rs[i-1].State() != Ended {
					t.Errorf("song %d is %v", i-1, rs[i-1].State())
				}
				if i+1 < len(rs) && (rs[i+1].State() == Playing || rs[i+1].Position() != 0) {
					t.Errorf("song %d has begun", i+1)
				}
			}
			at += length
		}
		if err := rs[3].wait(); err != nil {
			t.Error(err)
		}
		if d := time.Since(start); d < at || d > at+100*time.Millisecond {
			t.Errorf("%v took %v", at, d)
		}
		joined(t, out.all(), lengths...)
		for i, r := range rs {
			if d := r.Duration(); d != time.Duration(lengths[i])*time.Millisecond || r.Stats().Gaps != 0 {
				t.Errorf("song %d is %v long, %+v", i, d, r.Stats())
			}
			r.Close()
		}
	})
}

// Films in parts: the picture of the next one begins with its sound.
func TestNextFilm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out *speaker
		a := film{fps: 25, gop: 25, frames: 50, sound: 1990}
		rs := album(t, &out, a, film{fps: 25, gop: 25, frames: 75, sound: 3000})
		rs[0].SetNext(rs[1].Player)
		rs[0].Play()
		got := rs[0].watch(100, 1950*time.Millisecond)
		if len(got) != 49 {
			t.Errorf("%d frames of the first one", len(got))
		}
		got = rs[1].watch(100, 3040*time.Millisecond)
		if len(got) != 75 {
			t.Errorf("%d frames of the second one", len(got))
		}
		hs := out.all()
		n := 0
		for i, h := range hs { // the second one's
			if h.n == 1 {
				n = i
			}
		}
		if hs[n-1].n != 0 || hs[n-11].n != 1990 { // silence up to the picture's end
			t.Errorf("before the second one there are %d and %d", hs[n-1].n, hs[n-11].n)
		}
		out.mu.Lock()
		out.heard = hs[n:]
		out.mu.Unlock()
		rs[1].out = out
		rs[1].inTime(got, 25)
		for _, r := range rs {
			r.Close()
			if r.dec.out != 0 {
				t.Errorf("%d frames were not released", r.dec.out)
			}
		}
	})
}

// What is done to one of the two while the sound of the next one was read
// already, but isn't heard yet.
func TestNextTakenBack(t *testing.T) {
	var current func() *speaker
	late := 2950 * time.Millisecond // of 3 s
	for name, c := range map[string]struct {
		do   func(a, b *rig)
		want func(t *testing.T, a, b *rig, out *speaker)
	}{
		"other next": {func(a, b *rig) { a.SetNext(nil) }, func(t *testing.T, a, b *rig, out *speaker) {
			if a.State() != Ended || b.State() != Paused || b.Position() != 0 {
				t.Errorf("%v, %v at %v", a.State(), b.State(), b.Position())
			}
			for _, h := range out.all()[2990:] {
				if h.n != 0 && h.n < 2900 {
					t.Fatalf("sample %d is heard", h.n)
				}
			}
			b.Play()
			time.Sleep(time.Second)
			if p := b.Position(); p < 900*time.Millisecond {
				t.Errorf("then it is at %v", p)
			}
		}},
		"seek in the next": {func(a, b *rig) { b.Seek(time.Second) }, func(t *testing.T, a, b *rig, out *speaker) {
			if a.State() != Ended || b.State() != Paused || b.Position() != time.Second {
				t.Errorf("%v, %v at %v", a.State(), b.State(), b.Position())
			}
		}},
		"seek back": {func(a, b *rig) { a.Seek(2 * time.Second) }, func(t *testing.T, a, b *rig, out *speaker) {
			hs := out.all()
			for i := len(hs) - 1; i > 0; i-- {
				if hs[i].n == 2001 {
					hs = hs[i:]
					break
				}
			}
			for i, h := range hs[:1500] {
				want := 2001 + i
				if want > 3000 {
					want -= 3000
				}
				if h.n != want {
					t.Fatalf("%d is heard, not %d", h.n, want)
				}
			}
			if b.State() != Playing {
				t.Error(b.State())
			}
		}},
		"pause": {func(a, b *rig) { a.Pause(); time.Sleep(time.Second); a.Play() }, func(t *testing.T, a, b *rig, out *speaker) {
			if a.State() != Ended || b.State() != Playing {
				t.Errorf("%v, %v", a.State(), b.State())
			}
		}},
		"close the next": {func(a, b *rig) { b.Close() }, func(t *testing.T, a, b *rig, out *speaker) {
			if a.State() != Ended {
				t.Error(a.State())
			}
		}},
		"close the first": {func(a, b *rig) { a.Close() }, func(t *testing.T, a, b *rig, out *speaker) {
			if b.State() != Paused || b.Position() != 0 {
				t.Errorf("%v at %v", b.State(), b.Position())
			}
			b.Play()
			time.Sleep(time.Second)
			synctest.Wait()
			b.out = current()
			if h, ok := b.hear(film{}); !ok || (h-b.Position()).Abs() > 40*time.Millisecond {
				t.Errorf("then it is at %v, and %v is heard", b.Position(), h)
			}
		}},
		"loop": {func(a, b *rig) { a.SetLoop(true) }, func(t *testing.T, a, b *rig, out *speaker) {
			if a.State() != Playing || b.State() != Paused || b.Position() != 0 {
				t.Errorf("%v, %v at %v", a.State(), b.State(), b.Position())
			}
		}},
		"device lost": {func(a, b *rig) {
			a.out.mu.Lock()
			a.out.dead = sound.ErrDeviceLost
			a.out.mu.Unlock()
		}, func(t *testing.T, a, b *rig, out *speaker) {
			if a.State() != Failed || b.State() != Paused || b.Position() != 0 {
				t.Errorf("%v, %v at %v", a.State(), b.State(), b.Position())
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var out *speaker
				current = func() *speaker { return out }
				rs := album(t, &out, film{sound: 3000}, film{sound: 4000})
				a, b := rs[0], rs[1]
				a.SetNext(b.Player)
				a.Play()
				time.Sleep(late)
				synctest.Wait()
				a.out, b.out = out, out
				b.mu.Lock()
				entered := b.entered
				b.mu.Unlock()
				if !entered {
					t.Fatal("the next one wasn't read yet")
				}
				c.do(a, b)
				time.Sleep(1700 * time.Millisecond)
				synctest.Wait()
				b.out = out
				c.want(t, a, b, out)
				a.Close()
				b.Close()
			})
		})
	}
}

// Without a common output the next one is started at the end.
func TestNextWithoutSound(t *testing.T) {
	picture := film{fps: 25, gop: 25, frames: 50}
	both := picture
	both.sound = 2000
	stream := film{sound: 2000, noSeek: true}
	for i, c := range [][2]film{{picture, both}, {both, picture}, {picture, picture}, {both, stream}} {
		synctest.Test(t, func(t *testing.T) {
			var out *speaker
			rs := album(t, &out, c[0], c[1])
			rs[0].SetNext(rs[1].Player)
			rs[0].Play()
			time.Sleep(3 * time.Second)
			if p := rs[1].Position(); rs[0].State() != Ended || rs[1].State() != Playing || p < 900*time.Millisecond || p > 1050*time.Millisecond {
				t.Errorf("%d: %v, %v at %v", i, rs[0].State(), rs[1].State(), p)
			}
			if err := rs[1].wait(); err != nil {
				t.Error(err)
			}
			rs[0].Close()
			rs[1].Close()
			if err := rs[0].SetNext(rs[1].Player); !errors.Is(err, ErrClosed) {
				t.Error(err)
			}
		})
	}
}

// Two Players in turn, with everything done to them at any time.
func TestNextUnrest(t *testing.T) {
	for seed := range uint64(unrest) {
		rnd := rand.New(rand.NewPCG(seed, 2))
		synctest.Test(t, func(t *testing.T) {
			var ms []film
			for range 3 {
				m := film{sound: 200 + rnd.IntN(2000)}
				if rnd.IntN(3) == 0 {
					m.fps, m.gop, m.frames = 25, 10, 5+rnd.IntN(60)
				}
				ms = append(ms, m)
			}
			rs := album(t, nil, ms...)
			for range 150 {
				r := rs[rnd.IntN(3)]
				switch rnd.IntN(10) {
				case 0, 1, 2:
					r.SetNext(rs[rnd.IntN(3)].Player)
				case 3:
					r.SetNext(nil)
				case 4, 5:
					r.Play()
				case 6:
					r.Pause()
				case 7:
					r.Seek(time.Duration(rnd.IntN(2200)) * time.Millisecond)
				case 8:
					r.SetSpeed(1 + float64(rnd.IntN(3)))
				case 9:
					r.SetTrack(media.KindAudio, []int{Off, 2, 2}[rnd.IntN(3)])
				}
				time.Sleep(time.Duration(rnd.IntN(400)) * time.Millisecond)
			}
			for _, r := range rs {
				r.SetNext(nil)
				r.Pause()
				r.SetTrack(media.KindAudio, 2)
				r.SetSpeed(1)
				r.Seek(0)
			}
			time.Sleep(time.Second)
			synctest.Wait()
			rs[0].SetNext(rs[1].Player)
			rs[1].SetNext(rs[2].Player)
			rs[0].Play()
			if err := rs[0].wait(); err != nil {
				t.Errorf("seed %d: %v", seed, err)
			}
			for i, r := range rs[1:] {
				if err := r.wait(); err != nil || r.State() != Ended {
					t.Errorf("seed %d: song %d: %v, %v", seed, i+1, err, r.State())
				}
			}
			for _, r := range rs {
				r.Close()
				if r.dec.out != 0 {
					t.Errorf("seed %d: %d frames were not released", seed, r.dec.out)
				}
			}
		})
	}
}
