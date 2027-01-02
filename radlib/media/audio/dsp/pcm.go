package dsp

import (
	"io"
	"math"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

var _ io.Reader = (*PCM16)(nil)

// PCM16 reads a Source as bytes: 16 bit little-endian samples, the channels of
// a frame in turn, as network speakers such as net/airplay's Sender take them.
//
// Experimental: new in 1.6.
type PCM16 struct {
	in   input
	buf  []float32
	out  []byte // what buf became
	rest []byte // of out, not read yet
}

// NewPCM16 returns a PCM16 that gives src with rate frames per second and
// channels channels; 0 keeps what src has. Where they differ from src's, it
// puts a Resampler and a Remix in between, whose rules for formats apply. To
// send the sound of another program, which sound.CaptureProgram gives, to an
// AirPlay speaker:
//
//	pcm, err := dsp.NewPCM16(capture, airplay.SampleRate, airplay.Channels)
//	...
//	_, err = io.Copy(sender, pcm)
//
// Samples beyond full scale are cut off. Nothing is read from src ahead of
// what is asked for, so a live source is not waited for longer than it takes.
//
// Experimental: new in 1.6.
func NewPCM16(src audio.Source, rate, channels int) (*PCM16, error) {
	f := src.Format()
	if err := checkFormat(f); err != nil {
		return nil, err
	}
	if rate == 0 {
		rate = f.SampleRate
	}
	if channels == 0 {
		channels = f.Channels
	}
	remix := func() error {
		if channels == f.Channels {
			return nil
		}
		r, err := NewRemix(src, audio.DefaultLayout(channels), nil)
		if err == nil {
			src = r
		}
		return err
	}
	resample := func() error {
		if rate == f.SampleRate {
			return nil
		}
		r, err := NewResampler(src, rate, nil)
		if err == nil {
			src = r
		}
		return err
	}
	// The fewer channels there are, the less there is to resample.
	steps := []func() error{resample, remix}
	if channels < f.Channels {
		steps = []func() error{remix, resample}
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return nil, err
		}
	}
	if err := checkSize(block, channels); err != nil {
		return nil, err
	}
	return &PCM16{in: newInput(src, channels), buf: make([]float32, block*channels), out: make([]byte, 2*block*channels)}, nil
}

// Read implements io.Reader. Its errors are those of the Source, io.EOF at its
// end; after one that matches audio.ErrDamaged the next call goes on.
func (p *PCM16) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if len(p.rest) == 0 {
		frames := min(max(len(b)/(2*p.in.ch), 1), block)
		n, err := p.in.pass(p.buf[:frames*p.in.ch])
		if err != nil {
			return 0, err
		}
		for i, v := range p.buf[:n] {
			x := int(max(-32768, min(32767, math.Round(float64(v)*32768))))
			p.out[2*i], p.out[2*i+1] = byte(x), byte(x>>8)
		}
		p.rest = p.out[:2*n]
	}
	n := copy(b, p.rest)
	p.rest = p.rest[n:]
	return n, nil
}

// Reset forgets what was read ahead and any error, after the source was moved.
// It calls Reset of what it reads from, as the filters do.
func (p *PCM16) Reset() {
	p.rest = nil
	p.in.reset()
}
