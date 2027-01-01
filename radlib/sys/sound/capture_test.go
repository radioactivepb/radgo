package sound

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// floats are samples as the systems hand them over.
func floats(v ...float32) []byte {
	var b []byte
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(x))
	}
	return b
}

func TestCaptureBuffer(t *testing.T) {
	b := newCaptureBuffer(2, 4)
	// A sample in two pieces, and a frame in two.
	all := floats(1, 2, 3, 4)
	b.write(all[:6])
	b.write(all[6:12])
	got := make([]float32, 7)
	n, err := b.read(got)
	if err != nil || !slices.Equal(got[:n], []float32{1, 2}) {
		t.Fatalf("read %v, %v", got[:n], err)
	}
	b.write(all[12:])
	n, err = b.read(got)
	if err != nil || !slices.Equal(got[:n], []float32{3, 4}) {
		t.Fatalf("read %v, %v", got[:n], err)
	}
	// Six frames into four: the two oldest go, and the ring wraps.
	b.write(floats(1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6))
	if b.lostFrames() != 2 {
		t.Errorf("lost %d frames", b.lostFrames())
	}
	n, err = b.read(got)
	if err != nil || !slices.Equal(got[:n], []float32{3, 3, 4, 4, 5, 5}) {
		t.Fatalf("read %v, %v", got[:n], err)
	}
	if _, err := b.read(got[:1]); err != io.ErrShortBuffer {
		t.Errorf("room for no frame: %v", err)
	}
	// Silence while other programs are in the sound.
	b.silence(true)
	b.write(floats(8, 8))
	b.silence(false)
	b.write(floats(9, 9))
	if n, err = b.read(got); err != nil || !slices.Equal(got[:n], []float32{6, 6, 0, 0, 9, 9}) {
		t.Fatalf("read %v, %v", got[:n], err)
	}
	b.write(floats(6, 6))
	// A loss gives what arrived first, a Close nothing more.
	b.fail(ErrDeviceLost)
	if n, err = b.read(got); n != 2 || err != nil {
		t.Errorf("after the loss: %d, %v", n, err)
	}
	if _, err = b.read(got); !errors.Is(err, ErrDeviceLost) {
		t.Errorf("at the end: %v", err)
	}
	b.write(floats(7, 7))
	b.fail(ErrClosed)
	if _, err = b.read(got); !errors.Is(err, ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
}

func TestCaptureCloseEndsRead(t *testing.T) {
	b := newCaptureBuffer(2, 4)
	done := make(chan error)
	go func() {
		_, err := b.read(make([]float32, 2))
		done <- err
	}()
	time.Sleep(10 * time.Millisecond)
	b.fail(ErrClosed)
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read goes on")
	}
}

func TestCaptureArguments(t *testing.T) {
	ctx := context.Background()
	for _, f := range []audio.Format{{SampleRate: -1}, {Channels: 99}, {Channels: 2, Layout: audio.Mono}} {
		if _, err := CaptureProgram(ctx, os.Getpid(), &CaptureOptions{Format: f}); err == nil {
			t.Errorf("format %+v was taken", f)
		}
	}
	if _, err := CaptureProgram(ctx, 0, nil); err == nil {
		t.Error("process 0 was taken")
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := CaptureProgram(ended, os.Getpid(), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("an ended context: %v", err)
	}
}
