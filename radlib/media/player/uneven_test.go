//go:build go1.25

package player

import (
	"testing"
	"time"
)

// Files whose times aren't even. Each frame shows at its own time, and with it
// the sound of that time.
func TestUneven(t *testing.T) {
	jumps := func(at, by int, f func(int) int) func(int) int {
		return func(i int) int {
			if v := f(i); v < at {
				return v
			} else {
				return v + by
			}
		}
	}
	even := func(i int) int { return i * 40 }
	same := func(i int) int { return i }
	for name, m := range map[string]film{
		"variable rate": {frames: 300, sound: 14000, when: func(i int) int { return i*40 + i/10*50 + i%3*5 }},
		"screen film":   {frames: 20, sound: 40000, when: func(i int) int { return i * i * 100 }}, // up to 3.7 s for a frame
		"late picture":  {frames: 100, sound: 9000, when: func(i int) int { return 3000 + i*40 }},
		"picture ends":  {frames: 50, sound: 9000, when: even},
		"sound ends":    {frames: 250, sound: 4000, when: even},
		"both late":     {frames: 100, sound: 4000, when: func(i int) int { return 5000 + i*40 }, soundWhen: func(i int) int { return 5100 + i }},
		"before zero":   {frames: 100, sound: 4000, when: func(i int) int { return i*40 - 200 }},
		"picture gap":   {frames: 200, sound: 12000, when: jumps(3000, 4000, even)},
		"sound gap":     {frames: 300, sound: 9000, when: even, soundWhen: jumps(3000, 3000, same)},
		"both gap":      {frames: 200, sound: 8000, when: jumps(3000, 5000, even), soundWhen: jumps(3000, 5000, same)},
		"long gap":      {frames: 1500, sound: 30000, when: even, soundWhen: jumps(3000, 30000, same)},
		"sound jumps":   {frames: 1500, sound: 60000, when: even, soundWhen: jumps(3000, 5000000, same)},
		"sound slow":    {frames: 2500, sound: 99000, when: even, soundWhen: func(i int) int { return i + i/200 }},
		"sound fast":    {frames: 2500, sound: 100400, when: even, soundWhen: func(i int) int { return i - i/250 }},
	} {
		m.fps, m.gop = 25, 25
		when, soundWhen := m.when, m.soundWhen
		if soundWhen == nil {
			soundWhen = same
		}
		first := 0 // of the frames that are shown
		for when(first+1) <= 0 {
			first++
		}
		t.Run(name, func(t *testing.T) {
			play(t, m, nil, func(r *rig) {
				t := r.t
				check := func(got []seen, first int) {
					t.Helper()
					heard := map[int]time.Time{} // when the sound of a moment was
					last := when(first)
					for _, h := range r.out.all() {
						n := h.n // which goes around at 65536
						for n != 0 && n < last-32768 {
							n += 65536
						}
						if n != 0 {
							last = n
						}
						if n > 0 {
							for v := soundWhen(n - 1); v < soundWhen(n) && v < soundWhen(n-1)+3; v++ {
								heard[v] = h.at
							}
						}
					}
					bad, worst := 0, time.Duration(0)
					for i, s := range got {
						if s.n != first+i {
							t.Fatalf("frame %d is followed by %d", first+i-1, s.n)
						}
						if at, ok := heard[when(s.n)]; ok && i > 0 {
							if off := s.at.Sub(at); off < -40*time.Millisecond || off > 40*time.Millisecond {
								if bad++; bad == 1 {
									t.Errorf("frame %d, of %d ms, was shown %v after its sound", s.n, when(s.n), off)
								}
								worst = max(worst, off.Abs())
							}
						}
					}
					if bad > 0 {
						t.Errorf("%d frames weren't in time, by up to %v", bad, worst)
					}
				}
				r.Play()
				start := time.Now()
				got := r.watch(100, 110*time.Second)
				if err := r.wait(); err != nil || r.State() != Ended {
					t.Fatal(err, r.State())
				}
				if len(got) != m.frames-first {
					t.Fatalf("%d frames of %d", len(got), m.frames)
				}
				check(got, first)
				for _, s := range got[1:] { // by the clock too, where there is no sound; the first one shows at once
					want := max(time.Duration(when(s.n))*time.Millisecond, 0)
					if d := s.at.Sub(start) - want; d < -100*time.Millisecond-want/200 || d > 150*time.Millisecond+want/200 {
						t.Errorf("frame %d came at %v, not at %v", s.n, s.at.Sub(start), want)
						break
					}
				}
				// Seeks to the middle of what is shown.
				for _, n := range []int{m.frames - 2, m.frames / 2, m.frames * 3 / 4, 1} {
					r.Pause()
					at := time.Duration(when(n)+1) * time.Millisecond
					if at < 0 {
						continue
					}
					r.Seek(at)
					time.Sleep(time.Second)
					f := r.Frame()
					if f == nil || number(f) != n || r.Position() != at {
						t.Errorf("after a seek to frame %d there is %v at %v, not %v", n, f != nil && number(f) == n, r.Position(), at)
					}
					if f != nil {
						f.Release()
					}
					r.out.mu.Lock()
					r.out.heard = nil
					r.out.mu.Unlock()
					r.Play()
					check(r.watch(100, 2*time.Second), n)
				}
			})
		})
	}
}
