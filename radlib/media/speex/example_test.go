package speex_test

import (
	"errors"
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/speex"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// Convert a Speex file to WAV.
func Example() {
	f, err := os.Open("testdata/nb.spx")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := speex.NewReader(f, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	format := r.Format()
	fmt.Println(format.SampleRate, "Hz,", format.Channels, "channel,", media.ToDuration(r.Length(), int64(format.SampleRate)))

	w, err := wav.NewWriter(io.Discard, audio.Format{SampleRate: format.SampleRate, Channels: format.Channels, BitsPerSample: 16}, &wav.WriterOptions{Frames: r.Length()})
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
	if err := w.Close(); err != nil {
		fmt.Println(err)
	}
	// Output: 8000 Hz, 1 channel, 2.5s
}
