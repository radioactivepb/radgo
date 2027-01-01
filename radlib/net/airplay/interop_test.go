package airplay

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestInterop plays on real speakers, and is run by hand:
//
//	AIRPLAY_SPEAKERS=Name AIRPLAY_VOLUME=0.1 go test -v -run TestInterop ./radlib/net/airplay
//
// Name is that of one speaker, or "*" for all. Without a volume they stay
// silent, which still shows whether they take the streams, the clock and the
// anchors, and whether packets get lost. AIRPLAY_DELAY is in ms, and
// AIRPLAY_STREAM can be "realtime" or "buffered" for only one kind. With a volume
// there are ticks, two in a second, in which speakers that are not in step
// can be heard: 8, a pause, 2 more, silence as the sound has ended, and after a
// jump 20 from the start. The ticks of the buffered stream are lower. It needs UDP
// ports 319 and 320, and speakers that want no PIN.
func TestInterop(t *testing.T) {
	speakers, volume, ctx := interop(t)
	ms, _ := strconv.Atoi(os.Getenv("AIRPLAY_DELAY"))
	kinds := []StreamKind{RealtimeStream, BufferedStream}
	switch v := os.Getenv("AIRPLAY_STREAM"); v {
	case "":
	case "realtime":
		kinds = kinds[:1]
	case "buffered":
		kinds = kinds[1:]
	default:
		t.Fatalf("AIRPLAY_STREAM is %q", v)
	}
	for _, kind := range kinds {
		ticks := tickSound(10, map[StreamKind]float64{RealtimeStream: 1500, BufferedStream: 800}[kind])
		s := NewSender(NewIdentity(), &Options{
			Name: "radgo test", Delay: time.Duration(ms) * time.Millisecond, Stream: kind,
			Trace:  t.Logf,
			OnLost: func(sp *Speaker, err error) { t.Errorf("%s is lost: %v", sp.Device().Model, err) },
		})
		var on []*Speaker
		for _, d := range speakers {
			began := time.Now()
			sp, err := s.Connect(ctx, d, &ConnectOptions{Volume: volume})
			if err != nil {
				t.Errorf("%s: %v", d.Model, err)
				continue
			}
			t.Logf("%s: connected in %v, buffered %v", d.Model, time.Since(began).Round(time.Millisecond), sp.Stats().Buffered)
			on = append(on, sp)
		}
		_, _ = s.Write(ticks[:5*SampleRate*frameBytes])
		time.Sleep(4 * time.Second)
		for _, sp := range on {
			sp.buf.mu.Lock()
			if sp.data != nil && !sp.buf.playing {
				t.Errorf("%s took no anchor, so it plays nothing", sp.Device().Model)
			}
			sp.buf.mu.Unlock()
		}
		s.Pause()
		time.Sleep(time.Second)
		s.Resume()
		time.Sleep(3 * time.Second)
		s.Flush()
		_, _ = s.Write(ticks)
		if err := s.Drain(ctx); err != nil {
			t.Error(err)
		}
		for _, sp := range on {
			t.Logf("%s: %+v; %s", sp.Device().Model, sp.Stats(), sp.Clock())
			if !sp.Timed() {
				t.Errorf("%s has no clock", sp.Device().Model)
			}
		}
		_ = s.Close()
		time.Sleep(2 * time.Second)
	}
}

// TestInteropStarts is for the ear as well, with the same variables: ten times
// it connects and plays 4 low ticks in a buffered stream, and then 4 high ones
// in a realtime stream and again after each of five jumps. So count: 10 times
// 4, then 6 times 4. It fails when a HomePod says that it doesn't play the
// buffered stream, or needed a second start for it.
func TestInteropStarts(t *testing.T) {
	speakers, volume, ctx := interop(t)
	open := func(kind StreamKind) *Sender {
		s := NewSender(NewIdentity(), &Options{
			Name: "radgo test", Stream: kind, Trace: t.Logf,
			OnLost: func(sp *Speaker, err error) { t.Errorf("%s is lost: %v", sp.Device().Model, err) },
		})
		for _, d := range speakers {
			if _, err := s.Connect(ctx, d, &ConnectOptions{Volume: volume}); err != nil {
				t.Errorf("%s: %v", d.Model, err)
			}
		}
		return s
	}
	low, high := tickSound(2, 800), tickSound(2, 1500)
	for n := range 10 {
		t.Logf("start %d", n+1)
		s := open(BufferedStream)
		_, _ = s.Write(low)
		if err := s.Drain(ctx); err != nil {
			t.Error(err)
		}
		for _, sp := range s.Speakers() {
			sp.buf.mu.Lock()
			if sp.data != nil && sp.dev.Kind() == HomePod && (!sp.buf.started || sp.buf.starts > 0) {
				t.Errorf("start %d: playing %v, %d swallowed", n+1, sp.buf.started, sp.buf.starts)
			}
			sp.buf.mu.Unlock()
		}
		time.Sleep(time.Second)
		_ = s.Close()
	}
	time.Sleep(2 * time.Second)
	s := open(RealtimeStream)
	defer s.Close()
	silence := make([]byte, 2*SampleRate*frameBytes)
	for n := range 6 {
		t.Logf("jump %d", n)
		if n > 0 {
			s.Flush()
		}
		_, _ = s.Write(high)
		_, _ = s.Write(silence)
		time.Sleep(3500 * time.Millisecond) // the jump cuts into the silence
	}
}

// interop finds the speakers of AIRPLAY_SPEAKERS, or skips the test.
func interop(t *testing.T) (speakers []Device, volume float64, ctx context.Context) {
	name := os.Getenv("AIRPLAY_SPEAKERS")
	if name == "" {
		t.Skip("AIRPLAY_SPEAKERS is not set")
	}
	volume, _ = strconv.ParseFloat(os.Getenv("AIRPLAY_VOLUME"), 64)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	look, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	found, err := Browse(look)
	if err != nil {
		t.Fatal(err)
	}
	for list := range found {
		speakers = speakers[:0]
		for _, d := range list {
			if name == "*" || d.Name == name {
				speakers = append(speakers, d)
			}
		}
	}
	if len(speakers) == 0 {
		t.Fatal("no such speaker")
	}
	return speakers, volume, ctx
}

// tickSound is two ticks in each second.
func tickSound(seconds int, pitch float64) []byte {
	b := make([]byte, seconds*SampleRate*frameBytes)
	for i := range len(b) / frameBytes {
		in := i % (SampleRate / 2)
		v := 20000 * math.Exp(-float64(in)/2000) * math.Sin(float64(in)*2*math.Pi*pitch/SampleRate)
		binary.LittleEndian.PutUint16(b[4*i:], uint16(int16(v)))
		binary.LittleEndian.PutUint16(b[4*i+2:], uint16(int16(v)))
	}
	return b
}
