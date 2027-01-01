package sound

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
)

// counting is a source whose samples say where in it they are.
type counting struct{ at int }

func (c *counting) Format() audio.Format { return mono1k }

func (c *counting) ReadFloat32(dst []float32) (int, error) {
	copy(dst, ramp(c.at+1, len(dst)))
	c.at += len(dst)
	return len(dst), nil
}

// The window of a dsp.Tap before the Player's position is what was heard
// last, also after a seek with Do.
func TestPlayerWithTap(t *testing.T) {
	src := &counting{}
	tap, err := dsp.NewTap(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, f := playFake(t, tap, nil)
	d := f.last()
	window := make([]float32, 30)
	check := func(after string) {
		t.Helper()
		var mark int
		d.mu.Lock()
		mark = len(d.heard)
		d.mu.Unlock()
		for range 40 {
			eventually(t, "sound queued", func() bool { q, _, _ := d.snapshot(); return len(q) >= 7 })
			d.play(7)
		}
		_, heard, _ := d.snapshot()
		if len(heard)-mark < len(window) {
			t.Fatalf("%s: only %d frames", after, len(heard)-mark)
		}
		if n := tap.Window(window, p.Position()); n != len(window) || !slices.Equal(window, heard[len(heard)-n:]) {
			t.Fatalf("%s: position %d, window of %d from %v, heard up to %v", after, p.Position(), n,
				window[0]*65536, heard[len(heard)-1]*65536)
		}
	}
	check("at the start")
	if err := p.Do(func() error {
		src.at = 5000
		tap.Reset()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	check("after a seek")
}
