package player

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/video"
)

// An Xvid file in AVI has packets of two pictures, others without one, and no
// times for the B frames. Each seek must show the picture of its time, which
// here is known by how bright it is as a whole when it is played from the start.
func TestXvid(t *testing.T) {
	const file = "../../video/decode/testdata/xvid.avi"
	light := func(f *video.Frame) (sum int) {
		for y := range f.Height {
			for _, v := range f.Planes[0][y*f.Stride[0]:][:f.Width] {
				sum += int(v)
			}
		}
		return sum
	}
	at := func(p *Player, want time.Duration, step bool) int {
		for range 1000 {
			if f := p.Frame(); f != nil {
				n, now := light(f), f.Time
				f.Release()
				if now > want-time.Millisecond && now < want+time.Millisecond {
					return n
				}
				if step && now < want {
					p.Step() // nothing if the next one isn't decoded yet
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("no frame at %v: %v, %+v", want, p.Err(), p.Stats())
		return 0
	}
	p, err := OpenFile(file, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	frame := func(n int) time.Duration { return time.Duration(n) * time.Second / 30 }
	// Step by step, without a seek.
	first := map[int]int{0: at(p, 0, false)}
	for n := 3; n < 20; n++ {
		first[n] = at(p, frame(n), true)
	}
	if name := p.Stats().Decoder.Name; name != "radgo MPEG-4" {
		t.Errorf("decoder %q", name)
	}
	for _, n := range []int{17, 4, 14, 15, 3, 19, 0} {
		if err := p.Seek(frame(n) + time.Millisecond); err != nil {
			t.Fatal(err)
		}
		if got := at(p, frame(n), false); got != first[n] {
			t.Errorf("frame %d after a seek: light %d, want %d", n, got, first[n])
		}
	}
}
