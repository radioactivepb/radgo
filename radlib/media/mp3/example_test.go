package mp3_test

import (
	"errors"
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp3"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// Convert an MP3 file to WAV with 32-bit floating-point samples, which
// need no clipping.
func Example() {
	f, err := os.Open("testdata/stereo.mp3")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := mp3.NewReader(f, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	format := r.Format()
	fmt.Println(format.SampleRate, "Hz,", format.Channels, "channels,", media.ToDuration(r.Length(), int64(format.SampleRate)))

	format.BitsPerSample, format.Float = 32, true
	w, err := wav.NewWriter(io.Discard, format, &wav.WriterOptions{Frames: r.Length()})
	if err != nil {
		fmt.Println(err)
		return
	}
	buf := make([]float32, 4096*format.Channels)
	for {
		n, err := r.ReadFloat32(buf)
		if err == io.EOF {
			break
		}
		if errors.Is(err, audio.ErrDamaged) {
			continue // silence takes the place of what is lost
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
	fmt.Println(w.Close())
	// Output:
	// 44100 Hz, 2 channels, 1.5s
	// <nil>
}

// Start in the middle of a file.
func ExampleReader_SeekFrame() {
	f, err := os.Open("testdata/vbr.mp3")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := mp3.NewReader(f, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := r.SeekFrame(r.Length() - 100); err != nil {
		fmt.Println(err)
		return
	}
	n, err := audio.ReadFull(r, make([]float32, 1000))
	fmt.Println(n/r.Format().Channels, "frames, then", err)
	// Output:
	// 100 frames, then EOF
}

// Play a file at one and a half times the speed: the decoder, then the
// speed without a change of pitch, then a limiter, since both the decoder
// and the speed can go over full scale. sound.Play of sys/sound takes the
// last one; here it is only read.
func Example_filters() {
	f, err := os.Open("testdata/stereo.mp3")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := mp3.NewReader(f, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	tempo, err := dsp.NewTempo(r, &dsp.TempoOptions{Speed: 1.5})
	if err != nil {
		fmt.Println(err)
		return
	}
	last, err := dsp.NewGain(tempo, &dsp.GainOptions{Gain: 12})
	if err != nil {
		fmt.Println(err)
		return
	}

	// To seek, move the decoder and reset the filters.
	if err := r.SeekFrame(int64(r.Format().SampleRate) / 2); err != nil {
		fmt.Println(err)
		return
	}
	last.Reset()

	samples, peak := 0, float32(0)
	buf := make([]float32, 4096)
	for {
		n, err := last.ReadFloat32(buf)
		if err == io.EOF {
			break
		}
		if err != nil && !errors.Is(err, audio.ErrDamaged) {
			fmt.Println(err)
			return
		}
		for _, v := range buf[:n] {
			peak = max(peak, v, -v)
		}
		samples += n
	}
	seconds := float64(samples/r.Format().Channels) / float64(r.Format().SampleRate)
	fmt.Printf("%.1f seconds, over full scale: %v\n", seconds, peak > 1)
	// Output:
	// 0.7 seconds, over full scale: false
}

// Read an MP3 track of a container. media/mp4 works in the same way.
func ExampleNewTrackReader() {
	f, err := os.Open("testdata/track.mka")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	d, err := matroska.NewReader(f)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, t := range d.Tracks() {
		if t.Codec != media.CodecMP3 {
			continue
		}
		r, err := mp3.NewTrackReader(d, t.ID, nil)
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(r.Format().SampleRate, "Hz,", r.Format().Channels, "channels")
	}
	// Output:
	// 44100 Hz, 2 channels
}
