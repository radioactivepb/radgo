package player

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/video"
)

// Theora in Ogg, whose seeks have to find a key frame, and Motion JPEG: each
// seek shows the picture of its time.
func TestTheoraAndMotionJPEG(t *testing.T) {
	light := func(f *video.Frame) (sum int) {
		for y := range f.Height {
			for x, v := range f.Planes[0][y*f.Stride[0]:][:f.Width] {
				sum += (x + 1) * int(v)
			}
		}
		return sum
	}
	for _, c := range []struct {
		file, decoder string
		seeks         []int
	}{
		{"theora.ogv", "radgo Theora", []int{17, 4, 31, 33, 15, 16, 39, 0}},
		{"theora.mkv", "radgo Theora", []int{17, 4, 23, 11, 12, 0}},
		{"mjpeg.mov", "radgo Motion JPEG", []int{7, 4, 11, 0}},
		{"mjpeg.avi", "radgo Motion JPEG", []int{7, 4, 11, 0}},
	} {
		t.Run(c.file, func(t *testing.T) {
			p, err := OpenFile("../../video/decode/testdata/"+c.file, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			frame := func(n int) time.Duration { return time.Duration(n) * time.Second / 30 }
			at := func(want time.Duration, step bool) int {
				for range 1000 {
					if f := p.Frame(); f != nil {
						n, now := light(f), f.Time
						f.Release()
						if now > want-2*time.Millisecond && now < want+2*time.Millisecond {
							return n
						}
						if step && now < want {
							p.Step()
						}
					}
					time.Sleep(5 * time.Millisecond)
				}
				t.Fatalf("no frame at %v: %v, %+v", want, p.Err(), p.Stats())
				return 0
			}
			last := 0
			for _, n := range c.seeks {
				last = max(last, n)
			}
			first := make([]int, last+1)
			for n := range first {
				first[n] = at(frame(n), true)
			}
			if name := p.Stats().Decoder.Name; name != c.decoder {
				t.Errorf("decoder %q", name)
			}
			for _, n := range c.seeks {
				if err := p.Seek(frame(n) + 3*time.Millisecond); err != nil {
					t.Fatal(err)
				}
				if got := at(frame(n), false); got != first[n] {
					t.Errorf("frame %d after a seek is another", n)
				}
			}
		})
	}
}
