package ac3_test

import (
	"errors"
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/ac3"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// Make a stereo WAV file with 16 bits of surround sound.
func Example() {
	f, err := os.Open("testdata/surround.ac3")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := ac3.NewReader(f, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(r.Format().SampleRate, "Hz,", r.Format().Channels, "channels,", media.ToDuration(r.Length(), int64(r.Format().SampleRate)))

	stereo, err := dsp.NewRemix(r, audio.Stereo, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	format := stereo.Format()
	format.BitsPerSample = 16
	w, err := wav.NewWriter(io.Discard, format, &wav.WriterOptions{Frames: r.Length()})
	if err != nil {
		fmt.Println(err)
		return
	}
	buf := make([]float32, 4096*format.Channels)
	for {
		n, err := stereo.ReadFloat32(buf)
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
	// 48000 Hz, 6 channels, 256ms
	// <nil>
}

// Read the sound of a video. media/matroska and media/mpegts work in the same
// way.
func ExampleNewTrackReader() {
	f, err := os.Open("testdata/surround.mp4")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	d, err := mp4.NewReader(f)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, t := range d.Tracks() {
		if t.Codec != media.CodecAC3 && t.Codec != media.CodecEAC3 {
			continue
		}
		r, err := ac3.NewTrackReader(d, t.ID, nil)
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(t.Codec, r.Format().SampleRate, "Hz,", r.Format().Channels, "channels")
	}
	// Output:
	// eac3 48000 Hz, 6 channels
}
