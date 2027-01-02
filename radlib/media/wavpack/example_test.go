package wavpack_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/wav"
	"git.radon.win/radon/radgo/radlib/media/wavpack"
)

// Convert a WavPack file to WAV without changing a sample.
func Example() {
	f, err := os.Open("testdata/s16.wv")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := wavpack.NewReader(f, &wavpack.Options{CheckMD5: true})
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
	if err := w.Close(); err != nil {
		fmt.Println(err)
	}
	// Output: 8000 Hz, 2 channels, 16 bits, 500ms
}

// A hybrid file is lossy on its own and exact with its correction file.
func ExampleNewReader_correction() {
	main, err := os.Open("testdata/hybrid.wv")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer main.Close()
	opt := &wavpack.Options{}
	if corr, err := os.Open("testdata/hybrid.wvc"); err == nil {
		defer corr.Close()
		opt.Correction = corr
	}
	r, err := wavpack.NewReader(main, opt)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("lossy:", r.Lossy())
	// Output: lossy: false
}

// The WavPack sound of a Matroska file.
func ExampleNewTrackReader() {
	b, err := os.ReadFile("testdata/s16.mka")
	if err != nil {
		fmt.Println(err)
		return
	}
	d, err := matroska.NewReader(bytes.NewReader(b))
	if err != nil {
		fmt.Println(err)
		return
	}
	r, err := wavpack.NewTrackReader(d, 0, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	frames, buf := 0, make([]float32, 1024*r.Format().Channels)
	for {
		n, err := r.ReadFloat32(buf)
		if err == io.EOF {
			break
		}
		if err != nil && !errors.Is(err, audio.ErrDamaged) {
			fmt.Println(err)
			return
		}
		frames += n / r.Format().Channels
	}
	fmt.Println(frames, "frames")
	// Output: 4000 frames
}
