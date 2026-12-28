package decode_test

import (
	"runtime"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

// Every Mac decodes H.264, H.265 and VP9, so here they aren't skipped.
func TestMacCodecs(t *testing.T) {
	for _, c := range clips {
		if c.name == "av1.mp4" {
			continue // only Macs with an M3 or later
		}
		f := load(t, c)
		d, err := decode.Open(f.track, nil)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if i := d.Info(); i.Name != "VideoToolbox" {
			t.Errorf("%s: %+v", c.name, i)
		} else {
			t.Logf("%s: hardware %v", c.name, i.Hardware)
		}
		frames := 0
		for _, p := range f.packets {
			out, err := d.Decode(p)
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			for _, v := range out {
				if !decode.HasSurface(v) {
					t.Errorf("%s: a frame without an IOSurface", c.name)
				}
				v.Release()
				frames++
			}
		}
		if frames == 0 {
			t.Errorf("%s: nothing came out before Drain", c.name)
		}
		d.Close()
	}
}

// Sessions and pixel buffers are all given back, also those that the program
// forgot.
func TestMacGivesBack(t *testing.T) {
	zero := func() {
		t.Helper()
		var s, p, b int64
		for range 200 {
			runtime.GC()
			if s, p, b = decode.Live(); s == 0 && p == 0 && b == 0 {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%d sessions, %d pictures and %d inboxes are left", s, p, b)
	}
	zero() // what other tests forgot

	f := load(t, clips[0])
	var kept []*video.Frame
	for i := range 20 {
		d := open(t, f, nil)
		feed(t, d, f.packets[:12+i], func(v *video.Frame) {
			if i%2 == 0 {
				v.Release()
			} else {
				kept = append(kept, v)
			}
		})
		switch {
		case i%3 == 0:
			d.Close()
		case i%3 == 1:
			if err := d.Reset(); err != nil {
				t.Fatal(err)
			}
			d.Close()
		} // else forgotten
	}
	if _, p, _ := decode.Live(); p < int64(len(kept)) {
		t.Errorf("%d pictures for %d frames", p, len(kept))
	}
	for i, v := range kept {
		if i%2 == 0 {
			v.Release()
		}
	}
	kept = nil
	zero()
}
