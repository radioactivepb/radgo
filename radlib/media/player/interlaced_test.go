package player

import (
	"testing"
	"time"
)

// Of interlaced video both pictures of each frame are shown, each in its time,
// or with HalfRate only one.
func TestInterlaced(t *testing.T) {
	for _, half := range []bool{false, true} {
		const fps = 30 // what the track says is nothing, and the default 25
		dec := &numbers{tv: true, depth: 2}
		playWith(t, film{fps: fps, gop: 15, frames: 60, sound: 2000}.demuxer(), dec, &Options{HalfRate: half}, func(r *rig) {
			r.Play()
			start := time.Now()
			type picture struct {
				n     int
				later bool
			}
			var got []picture
			for i := 1; time.Since(start) < 2100*time.Millisecond; i++ {
				if f := r.Frame(); f != nil {
					p := picture{number(f), f.Later}
					if len(got) == 0 || p != got[len(got)-1] {
						got = append(got, p)
						want := time.Duration(p.n) * time.Second / fps
						if p.later {
							want += time.Second / fps / 2
						}
						if off := r.Position() - want; p.n > 1 && (off < -5*time.Millisecond || off > 20*time.Millisecond) {
							t.Errorf("half rate %v: %+v is shown %v late", half, p, off)
						}
					}
					f.Release()
				}
				time.Sleep(time.Until(start.Add(time.Duration(i) * time.Second / 120)))
			}
			want := 120
			if half {
				want = 60
			}
			if len(got) != want {
				t.Errorf("half rate %v: %d pictures, want %d", half, len(got), want)
			}
			if s := r.Stats(); s.Shown != int64(want) || s.Dropped != 0 {
				t.Errorf("half rate %v: %+v", half, s)
			}
			for i, p := range got {
				if !half && p != (picture{i / 2, i%2 == 1}) || half && p != (picture{i, false}) {
					t.Errorf("half rate %v: picture %d is %+v", half, i, p)
					break
				}
			}
			if half {
				return
			}
			// To a moment in the second half of a frame, and on by one.
			r.Pause()
			r.Seek(1020 * time.Millisecond)
			time.Sleep(time.Second)
			for _, want := range []picture{{30, true}, {31, false}, {31, true}} {
				f := r.Frame()
				if p := (picture{number(f), f.Later}); p != want {
					t.Errorf("%+v after the seek, want %+v", p, want)
				}
				f.Release()
				r.Step()
				time.Sleep(100 * time.Millisecond)
			}
		})
	}
}
