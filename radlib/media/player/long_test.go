//go:build go1.25

package player

import (
	"math/rand/v2"
	"runtime"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// hear returns the moment whose sound the speaker plays now, by the samples
// themselves, or false in a silence.
func (r *rig) hear(m film) (time.Duration, bool) {
	r.out.mu.Lock()
	defer r.out.mu.Unlock()
	if len(r.out.heard) == 0 {
		return 0, false
	}
	h := r.out.heard[len(r.out.heard)-1]
	if h.n == 0 {
		return 0, false
	}
	at := h.n - 1 + m.soundStart
	if m.soundWhen != nil {
		at = m.soundWhen(h.n - 1)
	}
	return time.Duration(at)*time.Millisecond + time.Since(h.at), true
}

// Hours of a file: picture and sound stay together, though the device's clock
// isn't the computer's, and nothing piles up.
func TestLong(t *testing.T) {
	long := 2 * time.Hour
	if testing.Short() {
		long = 10 * time.Minute
	}
	sec := int(long / time.Second)
	for _, pace := range []float64{1.0005, 0.9995} {
		// The numbers of the samples go around at 32000.
		m := film{fps: 5, gop: 25, frames: sec * 5, sound: sec * 1000}
		play(t, m, nil, func(r *rig) {
			r.Play()
			for r.out == nil {
				time.Sleep(time.Millisecond)
			}
			r.out.mu.Lock()
			r.out.pace, r.out.forget = pace, true
			r.out.mu.Unlock()
			r.SetSpeed(1)
			var before runtime.MemStats
			gs := 0
			worst := time.Duration(0)
			for i := 0; r.State() == Playing || i == 0; i++ {
				time.Sleep(137 * time.Millisecond)
				f := r.Frame()
				if f != nil {
					if i%50 == 0 && r.State() == Playing {
						r.out.mu.Lock()
						h := r.out.heard
						var n int
						var at time.Time
						if len(h) > 0 {
							n, at = h[len(h)-1].n, h[len(h)-1].at
						}
						r.out.mu.Unlock()
						if n > 0 {
							now := r.Position()
							heard := time.Duration(n-1)*time.Millisecond + time.Since(at)
							const round = 65536 * time.Millisecond
							off := (now - heard) % round
							if off > round/2 {
								off -= round
							} else if off < -round/2 {
								off += round
							}
							worst = max(worst, off.Abs())
						}
					}
					f.Release()
				}
				if i == 2000 {
					runtime.GC()
					runtime.ReadMemStats(&before)
					gs = runtime.NumGoroutine()
				}
			}
			var after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&after)
			t.Logf("pace %v: worst %v, heap %d kB to %d kB, goroutines %d to %d, %+v", pace, worst, before.HeapAlloc>>10, after.HeapAlloc>>10, gs, runtime.NumGoroutine(), r.Stats())
			if worst > 40*time.Millisecond {
				t.Errorf("pace %v: picture and sound were %v apart", pace, worst)
			}
			if s := r.Stats(); s.Gaps > 0 || s.Dropped > 0 || s.Skipped > 0 || s.Shown != int64(m.frames) {
				t.Errorf("%+v", s)
			}
			if after.HeapAlloc > before.HeapAlloc+4<<20 || runtime.NumGoroutine() > gs {
				t.Errorf("it grows")
			}
		})
	}
}

// unrest is how many files TestUnrest plays.
const unrest = 40

// Whatever is done in whatever order, the Player ends up where it was told.
func TestUnrest(t *testing.T) {
	n := uint64(unrest)
	if testing.Short() {
		n = 6
	}
	for seed := range n {
		rnd := rand.New(rand.NewPCG(seed, 1))
		m := film{fps: 25, gop: 1 + rnd.IntN(60), frames: 1000, sound: 20000 + rnd.IntN(30000), apart: rnd.IntN(1500) - 700}
		play(t, m, nil, func(r *rig) {
			var log []any
			note := func(a ...any) { log = append(log, a...) }
			bad := func(a ...any) {
				t.Helper()
				t.Fatalf("seed %d: %v\nafter %v", seed, a, log[max(0, len(log)-30):])
			}
			for range 120 {
				switch rnd.IntN(12) {
				case 0, 1, 2:
					at := time.Duration(rnd.IntN(41000)) * time.Millisecond
					note("seek", at)
					r.Seek(at)
				case 3:
					at := time.Duration(rnd.IntN(41000)) * time.Millisecond
					note("key", at)
					r.SeekKey(at)
				case 4, 5:
					note("play")
					r.Play()
				case 6:
					note("pause")
					r.Pause()
				case 7:
					v := []float64{0.25, 0.5, 1, 1, 1.5, 2, 4}[rnd.IntN(7)]
					note("speed", v)
					r.SetSpeed(v)
				case 8:
					note("step")
					r.Step()
				case 9:
					id := []int{Off, 2, 2}[rnd.IntN(3)]
					note("sound", id)
					r.SetTrack(media.KindAudio, id)
				case 10:
					note("loop")
					r.SetLoop(!r.Loop())
				case 11:
					note("volume")
					r.SetVolume(rnd.Float64())
				}
				if rnd.IntN(3) > 0 {
					d := time.Duration(rnd.IntN(700)) * time.Millisecond
					note(d)
					time.Sleep(d)
				}
				if f := r.Frame(); f != nil {
					f.Release()
				}
			}
			// Paused, at a place.
			r.SetLoop(false)
			r.SetSpeed(1)
			r.SetVolume(1)
			r.SetTrack(media.KindAudio, 2)
			r.Pause()
			at := time.Duration(rnd.IntN(39000)) * time.Millisecond
			note("last seek", at)
			r.Seek(at)
			time.Sleep(2 * time.Second)
			f := r.Frame()
			if f == nil {
				bad("no picture", r.State(), r.Err())
			}
			if got, want := number(f), int(at/time.Millisecond)*25/1000; got != want || r.Position() != at || r.State() != Paused {
				bad("frame", got, "want", want, "at", r.Position(), r.State())
			}
			f.Release()
			// It plays from there.
			r.Play()
			time.Sleep(500 * time.Millisecond)
			if now := r.Position(); now < at+350*time.Millisecond || now > at+520*time.Millisecond {
				bad("it is at", now, "after half a second from", at)
			}
			if at < time.Duration(m.sound-1000)*time.Millisecond && at > time.Second {
				h, ok := r.hear(m)
				if off := (r.Position() - h).Abs() % (65536 * time.Millisecond); !ok || off > 40*time.Millisecond {
					bad("the sound is of", h, ok, "at", r.Position())
				}
			}
			r.Seek(38 * time.Second)
			if err := r.wait(); err != nil || r.State() != Ended {
				bad(err, r.State())
			}
		})
	}
}
