package dsp_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// beep is a source of a sine wave, as an example of a source of your own.
type beep struct {
	f      audio.Format
	hz     float64
	at, to int // frames
}

func (b *beep) Format() audio.Format { return b.f }

func (b *beep) ReadFloat32(dst []float32) (int, error) {
	ch := b.f.Channels
	if len(dst) < ch {
		return 0, io.ErrShortBuffer
	}
	if b.at == b.to {
		return 0, io.EOF
	}
	n := min(len(dst)/ch, b.to-b.at)
	for i := range n {
		v := float32(math.Sin(2 * math.Pi * b.hz * float64(b.at) / float64(b.f.SampleRate)))
		for c := range ch {
			dst[i*ch+c] = v
		}
		b.at++
	}
	return n * ch, nil
}

func newBeep(rate, channels int, hz float64) *beep {
	f := audio.Format{SampleRate: rate, Channels: channels, Layout: audio.DefaultLayout(channels), BitsPerSample: 16}
	return &beep{f: f, hz: hz, to: rate} // one second
}

// readAll returns the frames of src and the highest sample.
func readAll(src audio.Source) (frames int, peak float32, err error) {
	buf := make([]float32, 1024*src.Format().Channels)
	for {
		n, err := src.ReadFloat32(buf)
		for _, v := range buf[:n] {
			peak = max(peak, v, -v)
		}
		frames += n / src.Format().Channels
		if err == io.EOF {
			return frames, peak, nil
		}
		if err != nil && !errors.Is(err, audio.ErrDamaged) {
			return frames, peak, err
		}
	}
}

// Convert a 5.1 source to a 16-bit stereo file at 48 kHz.
func Example() {
	var src audio.Source = newBeep(44100, 6, 440)

	stereo, err := dsp.NewRemix(src, audio.Stereo, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	resampled, err := dsp.NewResampler(stereo, 48000, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	out, err := dsp.NewGain(resampled, nil) // the limiter
	if err != nil {
		fmt.Println(err)
		return
	}

	var file bytes.Buffer
	w, err := wav.NewWriter(&file, out.Format(), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	buf := make([]float32, 1024*out.Format().Channels)
	for {
		n, err := out.ReadFloat32(buf)
		if err == io.EOF {
			break
		}
		if errors.Is(err, audio.ErrDamaged) {
			continue // a part is lost; go on after it
		}
		if err != nil {
			fmt.Println(err)
			return
		}
		if err := w.WriteFloat32(buf[:n]); err != nil {
			fmt.Println(err)
			return
		}
	}
	if err := w.Close(); err != nil {
		fmt.Println(err)
		return
	}

	r, err := wav.NewReader(&file, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	frames, _, err := readAll(r)
	fmt.Println(r.Format().SampleRate, "Hz,", r.Format().Channels, "channels,", frames, "frames", err)
	// Output:
	// 48000 Hz, 2 channels, 48000 frames <nil>
}

func ExampleResampler() {
	r, err := dsp.NewResampler(newBeep(44100, 1, 1000), 16000, &dsp.ResamplerOptions{Quality: dsp.QualityFast})
	if err != nil {
		fmt.Println(err)
		return
	}
	frames, _, err := readAll(r)
	fmt.Println(frames, "frames at", r.Format().SampleRate, "Hz", err)
	// Output:
	// 16000 frames at 16000 Hz <nil>
}

// A matrix does what the speaker layouts do not say, here swapping left
// and right.
func ExampleRemixOptions() {
	src, err := dsp.NewMixer(audio.Format{SampleRate: 48000, Channels: 2, Layout: audio.Stereo})
	if err != nil {
		fmt.Println(err)
		return
	}
	swapped, err := dsp.NewRemix(src, audio.Stereo, &dsp.RemixOptions{Matrix: [][]float64{
		{0, 1}, // left out: right in
		{1, 0},
	}})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(swapped.Format().Channels, swapped.Format().Layout == audio.Stereo)
	// Output:
	// 2 true
}

// The limiter keeps a source that is four times too loud within full
// scale.
func ExampleGain() {
	g, err := dsp.NewGain(newBeep(48000, 2, 440), &dsp.GainOptions{Gain: 12})
	if err != nil {
		fmt.Println(err)
		return
	}
	_, peak, err := readAll(g)
	fmt.Printf("%.2f %v\n", peak, err)
	// Output:
	// 1.00 <nil>
}

func ExampleTempo() {
	t, err := dsp.NewTempo(newBeep(48000, 1, 440), &dsp.TempoOptions{Speed: 2})
	if err != nil {
		fmt.Println(err)
		return
	}
	frames, _, err := readAll(t)
	fmt.Printf("%.1f s of sound in %.1f s, %v\n", float64(t.SourceFrames())/48000, float64(frames)/48000, err)
	// Output:
	// 1.0 s of sound in 0.5 s, <nil>
}

// Two sounds together, one of them quieter, with a limiter behind.
func ExampleMixer() {
	m, err := dsp.NewMixer(audio.Format{SampleRate: 48000, Channels: 1, Layout: audio.Mono})
	if err != nil {
		fmt.Println(err)
		return
	}
	voice, err := m.Add(newBeep(48000, 1, 300), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	music, err := m.Add(newBeep(48000, 1, 440), &dsp.InputOptions{Gain: -10})
	if err != nil {
		fmt.Println(err)
		return
	}
	music.SetGain(-6)
	m.Finish() // end with the last input

	out, err := dsp.NewGain(m, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	frames, peak, err := readAll(out)
	fmt.Println(frames, peak <= 1, err)
	fmt.Println(voice.Err(), music.Err())
	// Output:
	// 48000 true <nil>
	// EOF EOF
}

// An equalizer with more bass, a limiter for what that makes too loud, and
// a Tap for the meters.
func ExampleEqualizer() {
	eq, err := dsp.NewEqualizer(newBeep(48000, 2, 100), &dsp.EqualizerOptions{
		Bands: []dsp.Band{{Type: dsp.LowShelf, Freq: 200, Gain: 6}},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	limited, err := dsp.NewGain(eq, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	frames, peak, err := readAll(limited)
	fmt.Printf("%d frames, peak %.2f, %v\n", frames, peak, err)
	fmt.Printf("at 100 Hz %+.1f dB, at 5 kHz %+.1f dB\n", eq.Response(100), eq.Response(5000))
	// Output:
	// 48000 frames, peak 1.00, <nil>
	// at 100 Hz +5.6 dB, at 5 kHz +0.0 dB
}

// The level and the loudest bar of a tone, from a Tap.
func ExampleSpectrum() {
	tap, err := dsp.NewTap(newBeep(48000, 2, 1000), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	spec, err := dsp.NewSpectrum(tap.Format(), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	// A player would read the Tap; Player.Position would be heard.
	if _, _, err := readAll(tap); err != nil {
		fmt.Println(err)
		return
	}
	window := make([]float32, 2*spec.Size())
	tap.Window(window, 24000)

	levels := make([]dsp.ChannelLevel, 2)
	dsp.Levels(levels, window)
	fmt.Printf("peak %.1f dB, RMS %.1f dB\n", levels[0].Peak, levels[0].RMS)

	bars := make([]float32, 10)
	spec.Bands(bars, window)
	loudest := 0
	for i, v := range bars {
		if v > bars[loudest] {
			loudest = i
		}
	}
	low, high := spec.Band(loudest, len(bars))
	fmt.Printf("loudest: %.0f to %.0f Hz, at full scale: %t\n", low, high, bars[loudest] > -0.5)
	// Output:
	// peak 0.0 dB, RMS -3.0 dB
	// loudest: 632 to 1262 Hz, at full scale: true
}

// Send sound as 16 bit samples at 44.1 kHz, as net/airplay's Sender takes it.
func ExampleNewPCM16() {
	// A decoder or a sys/sound Capture, here a second of silence at 48 kHz.
	src := &samples{f: audio.Format{SampleRate: 48000, Channels: 2, Layout: audio.Stereo}, all: make([]float32, 96000), most: 960}
	pcm, err := dsp.NewPCM16(src, 44100, 2)
	if err != nil {
		fmt.Println(err)
		return
	}
	n, err := io.Copy(io.Discard, pcm)
	fmt.Println(n, err)
	// Output: 176400 <nil>
}
