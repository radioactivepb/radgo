package decode_test

import (
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

// The video unit of a virtual Mac, as GitHub's runners with Apple's chips are,
// now and then fails a picture with kIOReturnError, about one session in 600,
// also with one picture at a time, and never with OnlySoftware. Or a session
// stops answering (-19092).
func init() {
	runnerFault = func(err error) string {
		virtual, _ := syscall.SysctlUint32("kern.hv_vmm_present")
		if err == nil || virtual != 1 || !strings.Contains(err.Error(), "OSStatus -536870212") &&
			!strings.Contains(err.Error(), "OSStatus -19092") {
			return ""
		}
		return "the virtual machine's video unit failed: " + err.Error()
	}
}

// Every Mac decodes H.264 and H.265, and Apple's own chips VP9 too, so there
// they aren't skipped.
func TestMacCodecs(t *testing.T) {
	for _, c := range clips {
		if c.name == "av1.mp4" {
			continue // only Macs with an M3 or later
		}
		own := false // radgo's own decoders do these on every Mac
		for _, name := range []string{"vp8", "mpeg", "theora", "mjpeg", "xvid"} {
			own = own || strings.HasPrefix(c.name, name)
		}
		if own {
			continue
		}
		if strings.HasPrefix(c.name, "vp9") && runtime.GOARCH != "arm64" {
			continue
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
		frames, fault := 0, false
		for _, p := range f.packets {
			out, err := d.Decode(p)
			if why := runnerFault(err); why != "" {
				t.Log(why)
				fault = true
				break
			}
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
		if frames == 0 && !fault {
			t.Errorf("%s: nothing came out before Drain", c.name)
		}
		d.Close()
	}
}

// A session that stops answering fails every picture from then on, so it is
// given up at the first and the next key frame begins another.
func TestMacStalledSession(t *testing.T) {
	var f *file
	for _, c := range clips {
		if c.name == "h264.mp4" {
			f = load(t, c)
		}
	}
	d, err := decode.Open(f.track, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	failed, again, frames := false, false, 0
	for i, p := range f.packets {
		if i == 2 {
			decode.FailNext(d, -19092)
		}
		again = again || failed && p.Key
		out, err := d.Decode(p)
		first := !failed && i >= 2 && err != nil && strings.Contains(err.Error(), "OSStatus -19092")
		switch {
		case first:
			failed = true
		case err != nil:
			if why := runnerFault(err); why != "" {
				t.Skip(why)
			}
			t.Fatalf("packet %d: %v", i, err)
		case failed && !again && len(out) > 0:
			t.Fatalf("packet %d: a frame from the session that stalled", i)
		}
		if again {
			frames += len(out)
		}
		for _, v := range out {
			v.Release()
		}
	}
	out, err := d.Drain()
	if why := runnerFault(err); why != "" {
		t.Skip(why)
	}
	if err != nil {
		t.Fatal(err)
	}
	frames += len(out)
	for _, v := range out {
		v.Release()
	}
	if !failed || !again || frames == 0 {
		t.Errorf("failed: %v, a key frame after: %v, frames from it on: %d", failed, again, frames)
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
		// Not open, whose Cleanup would hold on to it.
		d, err := decode.Open(f.track, nil)
		if err != nil {
			t.Fatal(err)
		}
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

// The pixel aspect ratio is the container's, or else the stream's.
func TestMacPixelShape(t *testing.T) {
	f := load(t, clip{name: "h264-sar.mp4"})
	for _, fromContainer := range []bool{true, false} {
		track := f.track
		if !fromContainer {
			track.DisplayWidth, track.DisplayHeight = 0, 0
		} else if track.DisplayWidth != 170 {
			t.Fatalf("the track is shown %d wide", track.DisplayWidth)
		}
		d, err := decode.Open(track, nil)
		if err != nil {
			t.Fatal(err)
		}
		var frames []*video.Frame
		feed(t, d, f.packets, func(v *video.Frame) { frames = append(frames, v) })
		drain(t, d, func(v *video.Frame) { frames = append(frames, v) })
		d.Close()
		if len(frames) != 4 {
			t.Fatalf("%d frames", len(frames))
		}
		for _, v := range frames {
			if w, h := v.DisplaySize(); w < 170 || w > 171 || h != 96 {
				t.Errorf("from the container %v: shown at %d x %d", fromContainer, w, h)
			}
			v.Release()
		}
	}
}
