package alac_test

import (
	"errors"
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/alac"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// Convert an Apple Lossless file to WAV without changing a sample.
func Example() {
	f, err := os.Open("testdata/stereo.m4a")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := alac.NewReader(f, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	format := r.Format()
	fmt.Println(format.SampleRate, "Hz,", format.Channels, "channels,", format.BitsPerSample, "bits,", media.ToDuration(r.Length(), int64(format.SampleRate)))

	w, err := wav.NewWriter(io.Discard, format, &wav.WriterOptions{Frames: r.Length()})
	if err != nil {
		fmt.Println(err)
		return
	}
	buf := make([]int32, 4096*format.Channels)
	for {
		n, err := r.ReadInt32(buf)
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
		if err := w.WriteInt32(buf[:n]); err != nil {
			fmt.Println(err)
			return
		}
	}
	fmt.Println(w.Close())
	// Output:
	// 8000 Hz, 2 channels, 16 bits, 1.5s
	// <nil>
}

// Start in the middle of a file.
func ExampleReader_SeekFrame() {
	f, err := os.Open("testdata/stereo.m4a")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := alac.NewReader(f, nil)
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

// Read an Apple Lossless track of a container. media/mp4 and media/caf work
// in the same way.
func ExampleNewTrackReader() {
	f, err := os.Open("testdata/mono24.mka")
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
		if t.Codec != media.CodecALAC {
			continue
		}
		r, err := alac.NewTrackReader(d, t.ID, nil)
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(r.Format().BitsPerSample, "bits,", r.Length(), "frames")
	}
	// Output:
	// 24 bits, 12000 frames
}
