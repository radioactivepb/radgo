package dsp_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"testing"
	"testing/iotest"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
)

// samples is a Source over samples in memory, which gives at most max at once.
type samples struct {
	f        audio.Format
	all      []float32
	at, most int
	err      error // in place of io.EOF
}

func (s *samples) Format() audio.Format { return s.f }

func (s *samples) ReadFloat32(dst []float32) (int, error) {
	if s.at == len(s.all) {
		if s.err != nil {
			return 0, s.err
		}
		return 0, io.EOF
	}
	n := copy(dst[:min(len(dst), s.most)], s.all[s.at:])
	n -= n % s.f.Channels
	s.at += n
	return n, nil
}

func (s *samples) Reset() { s.at = 0 }

func pcm16(t *testing.T, b []byte) []int16 {
	t.Helper()
	out := make([]int16, len(b)/2)
	if err := binary.Read(bytes.NewReader(b), binary.LittleEndian, out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPCM16(t *testing.T) {
	src := &samples{
		f:    audio.Format{SampleRate: 44100, Channels: 2, Layout: audio.Stereo},
		all:  []float32{0, 0.5, -0.5, 1, -1, 2, -2, float32(math.NaN()), float32(math.Inf(1)), 1.0 / 32768},
		most: 4,
	}
	p, err := dsp.NewPCM16(src, 44100, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []int16{0, 16384, -16384, 32767, -32768, 32767, -32768, 0, 32767, 1}
	b, err := io.ReadAll(p)
	if got := pcm16(t, b); err != nil || !equal(got, want) {
		t.Errorf("%v, %v; want %v", got, err, want)
	}
	// A byte at a time, and once more after a Reset.
	p.Reset()
	if b, err = io.ReadAll(iotest.OneByteReader(p)); err != nil || !equal(pcm16(t, b), want) {
		t.Errorf("by single bytes: %v, %v", pcm16(t, b), err)
	}
	broken := errors.New("unplugged")
	src.err = broken
	p.Reset()
	if b, err = io.ReadAll(p); !errors.Is(err, broken) || len(b) != 2*len(want) {
		t.Errorf("%d bytes, %v", len(b), err)
	}
}

// What is captured at 48 kHz comes out at AirPlay's rate.
func TestPCM16Converts(t *testing.T) {
	for _, channels := range []int{1, 2, 6} {
		in := make([]float32, 4800*channels)
		for i := range in {
			in[i] = 0.25 // the same on every channel
		}
		src := &samples{f: audio.Format{SampleRate: 48000, Channels: channels, Layout: audio.DefaultLayout(channels)}, all: in, most: 480 * channels}
		p, err := dsp.NewPCM16(src, 44100, 2)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(p)
		got := pcm16(t, b)
		if err != nil || len(got) != 2*4410 {
			t.Fatalf("%d channels: %d samples, %v", channels, len(got), err)
		}
		// Away from the ends, where the filter has only silence beside it.
		if l, r := got[4410], got[4411]; l < 1000 || l != r {
			t.Errorf("%d channels: %d and %d", channels, l, r)
		}
		if channels == 2 && (got[4410] < 8190 || got[4410] > 8194) {
			t.Errorf("stereo: %d, want 8192", got[4410])
		}
	}
	src := &samples{f: audio.Format{SampleRate: 48000, Channels: 2, Layout: audio.Stereo}, most: 4}
	if p, err := dsp.NewPCM16(src, 0, 0); err != nil || p == nil {
		t.Errorf("keeping the format: %v", err)
	}
	if _, err := dsp.NewPCM16(src, -1, 2); !errors.Is(err, dsp.ErrFormat) {
		t.Errorf("rate -1: %v", err)
	}
	if _, err := dsp.NewPCM16(src, 44100, 40); !errors.Is(err, dsp.ErrFormat) {
		t.Errorf("40 channels: %v", err)
	}
}

func equal(a, b []int16) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
