package sound

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// tone is a quiet 440 Hz-like triangle wave.
type tone struct{ at, n int }

func (s *tone) Format() audio.Format { return audio.Format{SampleRate: 44100, Channels: 1} }
func (s *tone) ReadFloat32(p []float32) (int, error) {
	n := 0
	for ; n < len(p) && s.at < s.n; n++ {
		p[n] = 0.05 * (float32(s.at%100)/50 - 1)
		s.at++
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

// TestLive plays on the computer's own default device, very quietly:
//
//	RADLIB_SOUND_LIVE=1 go test ./radlib/sys/sound -run Live -v
//
// It skips where there is no device.
func TestLive(t *testing.T) {
	if os.Getenv("RADLIB_SOUND_LIVE") != "1" {
		t.Skip("RADLIB_SOUND_LIVE is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d, err := Devices(ctx)
	t.Logf("devices: %+v, %v", d, err)
	if errors.Is(err, ErrNoDevice) || err == nil && len(d) == 0 {
		t.Skip("no output device")
	}
	if err != nil {
		t.Fatal(err)
	}
	// Only the default device plays, unless RADLIB_SOUND_DEVICE has the ID
	// of another one: the list can have loudspeakers in other rooms.
	other := os.Getenv("RADLIB_SOUND_DEVICE")
	for _, x := range d {
		if other == "" && x.Default {
			other = x.ID
		}
	}
	for _, id := range []string{"", other, ""} {
		open := time.Now()
		p, err := Play(ctx, &tone{n: 44100}, &PlayOptions{Options: Options{Device: id, Name: "radgo sound test"}})
		if err != nil {
			t.Fatal(err)
		}
		// The first sound of a system can take a while: the device or the
		// sound service may have to wake up.
		start, longest := time.Now(), time.Duration(0)
		opening := start.Sub(open)
		for {
			call := time.Now()
			pos := p.Position()
			longest = max(longest, time.Since(call))
			if pos > 0 {
				break
			}
			if time.Since(start) > 10*time.Second {
				t.Fatalf("device %q: no sound after 10 s, opened in %v", id, opening)
			}
			time.Sleep(2 * time.Millisecond)
		}
		first := time.Since(start)
		start = time.Now()
		time.Sleep(500 * time.Millisecond)
		mid := p.Position()
		p.Pause()
		time.Sleep(100 * time.Millisecond)
		a := p.Position()
		time.Sleep(200 * time.Millisecond)
		b := p.Position()
		p.Resume()
		if err := p.Wait(ctx); err != nil {
			t.Fatal(err)
		}
		el := time.Since(start)
		t.Logf("device %q: opened in %v, sound after %v, longest call of Position %v", id, opening, first, longest)
		t.Logf("device %q: position %d after 0.5 s, %d and %d in the pause, %d at the end after %v, %d underruns", id, mid, a, b, p.Position(), el, p.Underruns())
		if mid < 44100/10 || mid > 44100*6/10 || b-a > 441 || p.Position() != 44100 || el < 1200*time.Millisecond || el > 3*time.Second {
			t.Error("out of range")
		}
		// A program may ask for the position while it draws a window.
		if longest > 200*time.Millisecond {
			t.Errorf("Position took %v while the device started", longest)
		}
		p.Close()
	}
	if _, err := Open(ctx, audio.Format{SampleRate: 48000, Channels: 2}, &Options{Device: "no such device"}); !errors.Is(err, ErrNoDevice) {
		t.Errorf("a device that is not there: %v", err)
	}
	wctx, stop := context.WithCancel(ctx)
	seen := make(chan int, 9)
	res := make(chan error, 1)
	go func() { res <- WatchDevices(wctx, func(d []Device) { seen <- len(d) }) }()
	if n := <-seen; n != len(d) {
		t.Errorf("watching: %d devices, want %d", n, len(d))
	}
	stop()
	if err := <-res; !errors.Is(err, context.Canceled) {
		t.Errorf("watching ended with %v", err)
	}

	// Close while a Drain runs, at any moment of it. The backends free
	// what the drain uses.
	for i := range 60 {
		s, err := Open(ctx, audio.Format{SampleRate: 44100, Channels: 1}, &Options{Latency: MinLatency})
		if err != nil {
			t.Fatal(i, err)
		}
		if _, err := s.Write(make([]float32, 441)); err != nil {
			t.Fatal(i, err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.Drain(ctx)
		}()
		time.Sleep(time.Duration(i%20) * time.Millisecond)
		s.Close()
		<-done
	}

	// To another device and back while it plays.
	p, err := Play(ctx, &tone{n: 44100}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, id := range []string{other, ""} {
		time.Sleep(200 * time.Millisecond)
		if err := p.SetDevice(ctx, id); err != nil {
			t.Errorf("SetDevice(%q): %v", id, err)
		}
	}
	if err := p.Wait(ctx); err != nil || p.Position() != 44100 {
		t.Errorf("after SetDevice: %v at %d", err, p.Position())
	}
}
