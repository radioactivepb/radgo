package vorbis_test

import (
	"errors"
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/vorbis"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// Convert an .ogg file to WAV with 32-bit floating-point samples, which
// need no clipping.
func Example() {
	f, err := os.Open("testdata/stereo.ogg")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := vorbis.NewReader(f, nil)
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
	f, err := os.Open("testdata/stereo.ogg")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := vorbis.NewReader(f, nil)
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

// Read the sound of a WebM file.
func ExampleNewTrackReader() {
	f, err := os.Open("testdata/track.webm")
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
		if t.Codec != media.CodecVorbis {
			continue
		}
		r, err := vorbis.NewTrackReader(d, t.ID, nil)
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(r.Format().SampleRate, "Hz,", r.Format().Channels, "channels")
	}
	// Output:
	// 48000 Hz, 2 channels
}
