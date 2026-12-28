package aac_test

import (
	"errors"
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/aac"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// Convert an .m4a file to WAV with 16 bits.
func Example() {
	f, err := os.Open("testdata/lc.m4a")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := aac.NewReader(f, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	format := r.Format()
	fmt.Println(format.SampleRate, "Hz,", format.Channels, "channels,", media.ToDuration(r.Length(), int64(format.SampleRate)))

	format.BitsPerSample = 16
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
	// 44100 Hz, 2 channels, 700ms
	// <nil>
}

// Start in the middle of a file.
func ExampleReader_SeekFrame() {
	f, err := os.Open("testdata/surround.aac")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := aac.NewReader(f, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := r.SeekFrame(r.Length() - 100); err != nil {
		fmt.Println(err)
		return
	}
	n, err := audio.ReadFull(r, make([]float32, 6000))
	fmt.Println(n/r.Format().Channels, "frames, then", err)
	// Output:
	// 100 frames, then EOF
}

// Read the sound of a video. media/matroska works in the same way.
func ExampleNewTrackReader() {
	f, err := os.Open("testdata/hev2.m4a")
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
		if t.Codec != media.CodecAAC {
			continue
		}
		r, err := aac.NewTrackReader(d, t.ID, nil)
		if err != nil {
			fmt.Println(err)
			return
		}
		// HE-AAC v2 looks like one channel at half the rate from outside.
		fmt.Println(r.Format().SampleRate, "Hz,", r.Format().Channels, "channels")
	}
	// Output:
	// 44100 Hz, 2 channels
}
