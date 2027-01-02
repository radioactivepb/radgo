package sound

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// The program's processes are captured, and what they start, also after
// the one in between has ended.
func TestCaptureTargets(t *testing.T) {
	parents := map[int]int{10: 1, 11: 10, 12: 11, 20: 1}
	reused := false
	c := captureTargets{root: 10, parent: func(pid int) int { return parents[pid] }, reused: func() bool { return reused }}
	if got := c.update(map[uint32]int{5: 20}); len(got) != 0 {
		t.Errorf("another program: %v", got)
	}
	all := map[uint32]int{5: 20, 9: 10, 7: 12}
	if got := c.update(all); !slices.Equal(got, []uint32{7, 9}) {
		t.Errorf("got %v", got)
	}
	parents[12] = 1
	delete(all, 9)
	if got := c.update(all); !slices.Equal(got, []uint32{7}) {
		t.Errorf("after its parent ended: %v", got)
	}
	// An object ID that is used again, as after the sound service was
	// started again, is another process.
	if got := c.update(map[uint32]int{7: 20}); len(got) != 0 {
		t.Errorf("a used object ID: %v", got)
	}
	// Another program got the number of the one that was captured.
	reused = true
	if got := c.update(map[uint32]int{8: 10, 9: 11}); len(got) != 0 {
		t.Errorf("a used process ID: %v", got)
	}
}

// A process ID is that of the captured program as long as the process that
// has it was started when the program was.
func TestReusedPID(t *testing.T) {
	pid := os.Getpid()
	if reusedPID(pid)() {
		t.Error("this process is another one")
	}
	if !startedOtherThan(pid, startOf(pid).Add(-time.Hour))() {
		t.Error("a process that was started later is the same")
	}
	if reusedPID(0x7FFFFFF0)() {
		t.Error("nobody has the number")
	}
}

// Taps that never last are an outage, however often one can be made.
func TestCaptureOutage(t *testing.T) {
	var o outage
	now := time.Now()
	if o.tooLong(now) || o.tooLong(now.Add(captureClose)) {
		t.Error("too short")
	}
	if !o.tooLong(now.Add(captureClose + 1)) {
		t.Error("it goes on for ever")
	}
	if o = (outage{}); o.tooLong(now.Add(time.Hour)) {
		t.Error("another one starts with the time of the first")
	}
}

// The sound of a tap is stereo at the rate of the device.
func TestConvertTap(t *testing.T) {
	for _, f := range []audio.Format{
		{SampleRate: 48000, Channels: 2}, {SampleRate: 44100, Channels: 1}, {SampleRate: 96000, Channels: 6},
	} {
		cfg, err := newConfig(f, &Options{})
		if err != nil {
			t.Fatal(err)
		}
		raw := newCaptureBuffer(2, 48000)
		src, err := convertTap(raw, 48000, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if g := src.Format(); g.SampleRate != f.SampleRate || g.Channels != f.Channels {
			t.Errorf("%+v gives %+v", f, g)
		}
		in := make([]float32, 2*4800)
		for i := range in {
			in[i] = 0.25
		}
		raw.writeFloats(in)
		raw.fail(io.EOF)
		buf, n := make([]float32, f.Channels*100), 0
		for {
			k, err := src.ReadFloat32(buf)
			for _, v := range buf[:k] {
				if v != 0 {
					n++
				}
			}
			if err != nil {
				break
			}
		}
		if want := f.SampleRate / 10; n/min(f.Channels, 2) < want*9/10 || n/min(f.Channels, 2) > want*11/10 {
			t.Errorf("%+v: %d frames of sound, not %d", f, n/min(f.Channels, 2), want)
		}
	}
	cfg, err := newConfig(audio.Format{SampleRate: 48000, Channels: 12}, &Options{})
	if err != nil {
		t.Skip(err)
	}
	if _, err := convertTap(newCaptureBuffer(2, 10), 48000, cfg); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("12 channels: %v", err)
	}
}

// A new tap that is not there yet is waited for, and nothing else.
func TestAppeared(t *testing.T) {
	missing := fmt.Errorf("reading: %w", errObject)
	for _, c := range []struct {
		errs  []error
		calls int
	}{{[]error{missing, missing, nil}, 3}, {[]error{io.EOF, nil}, 1}, {[]error{missing, io.EOF, nil}, 2}} {
		n := 0
		err := appeared(time.Minute, func() error { n++; return c.errs[n-1] })
		if n != c.calls || err != c.errs[c.calls-1] {
			t.Errorf("%v: %d calls, %v", c.errs, n, err)
		}
	}
	if err := appeared(0, func() error { return missing }); !errors.Is(err, errObject) {
		t.Errorf("never there: %v", err)
	}
}

// The mixdown of a tap is a mean over the pairs of channels.
func TestTapGain(t *testing.T) {
	for _, c := range []struct {
		channels []int
		want     float32
	}{{nil, 0}, {[]int{0}, 0}, {[]int{1}, 1}, {[]int{2}, 1}, {[]int{8}, 4}, {[]int{16, 6}, 3}, {[]int{2, 16}, 1}} {
		if got := tapGain(c.channels); got != c.want {
			t.Errorf("%v: %v, not %v", c.channels, got, c.want)
		}
	}
}

// What Core Audio hands over is read where it is.
func TestTapRecord(t *testing.T) {
	r := &tapRun{raw: newCaptureBuffer(2, 100), heard: make(chan struct{})}
	r.setGain(1)
	give := func(s []float32) {
		// The layout of AudioBufferList on 64-bit systems.
		var words [3]uint64 // aligned for the pointer
		l := unsafe.Slice((*byte)(unsafe.Pointer(&words)), 24)
		binary.LittleEndian.PutUint32(l[0:], 1)
		binary.LittleEndian.PutUint32(l[8:], 2)
		binary.LittleEndian.PutUint32(l[12:], uint32(4*len(s)))
		in := (*audioBufferList)(unsafe.Pointer(&words))
		in.data = unsafe.Pointer(&s[0])
		if binary.LittleEndian.Uint64(l[16:]) != uint64(uintptr(unsafe.Pointer(&s[0]))) {
			t.Fatal("the pointer is elsewhere")
		}
		r.take(in)
	}
	give(make([]float32, 8))
	select {
	case <-r.heard:
		t.Error("silence was heard")
	default:
	}
	give([]float32{0, 0.5, 0.25, 0})
	<-r.heard
	give([]float32{1, 1})
	buf := make([]float32, 20)
	n, err := r.raw.read(buf)
	if want := []float32{0, 0, 0, 0, 0, 0, 0, 0, 0, 0.5, 0.25, 0, 1, 1}; err != nil || !slices.Equal(buf[:n], want) {
		t.Errorf("got %v, %v", buf[:n], err)
	}
	in := []float32{0.125, -0.125, 0.5, -0.5}
	r.setGain(4)
	r.setGain(0) // a pause
	give(in)
	if n, err := r.raw.read(buf); err != nil || !slices.Equal(buf[:n], []float32{0.5, -0.5, 1, -1}) {
		t.Errorf("four times as loud: %v, %v", buf[:n], err)
	}
	if in[0] != 0.125 {
		t.Error("the memory of Core Audio was written to")
	}
	r.take(nil)
	r.take(&audioBufferList{})
}

// A macOS without taps says so.
func TestCaptureOldSystem(t *testing.T) {
	if err := loadTaps(); err == nil {
		t.Skip("this macOS has taps")
	}
	if objc.Class("CATapDescription") == 0 {
		t.Log("no class CATapDescription")
	}
	if _, err := CaptureProgram(context.Background(), os.Getpid(), nil); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("the error is %v", err)
	}
}
