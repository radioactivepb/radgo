package flac_test

import (
	"errors"
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/flac"
	"git.radon.win/radon/radgo/radlib/media/ogg"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// Convert a FLAC file to WAV without changing a sample.
func Example() {
	f, err := os.Open("testdata/tool.flac")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := flac.NewReader(f, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(r.Format().SampleRate, "Hz,", r.Format().Channels, "channels,", media.ToDuration(r.Length(), int64(r.Format().SampleRate)))

	w, err := wav.NewWriter(io.Discard, r.Format(), &wav.WriterOptions{Frames: r.Length()})
	if err != nil {
		fmt.Println(err)
		return
	}
	buf := make([]int32, 4096*r.Format().Channels)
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
	// 8000 Hz, 2 channels, 600ms
	// <nil>
}

// Start in the middle of a file.
func ExampleReader_SeekFrame() {
	f, err := os.Open("testdata/tool.flac")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := flac.NewReader(f, nil)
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

// Read a FLAC track of a container. media/matroska and media/mp4 work in
// the same way.
func ExampleNewTrackReader() {
	f, err := os.Open("testdata/tool.oga")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	d, err := ogg.NewReader(f)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, t := range d.Tracks() {
		if t.Codec != media.CodecFLAC {
			continue
		}
		r, err := flac.NewTrackReader(d, t.ID, nil)
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(r.Length(), "frames")
	}
	// Output:
	// 4800 frames
}
