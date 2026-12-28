package aiff_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/aiff"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

// Read an AIFF file from its middle on.
func Example() {
	f, err := os.Open("testdata/s16.aiff")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := aiff.NewReader(f, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	format := r.Format()
	fmt.Println(format.SampleRate, "Hz,", format.Channels, "channels,", format.BitsPerSample, "bits,", media.ToDuration(r.Length(), int64(format.SampleRate)))
	if err := r.SeekFrame(r.Length() - 100); err != nil {
		fmt.Println(err)
		return
	}
	n, err := audio.ReadFull(r, make([]float32, 1000))
	fmt.Println(n/format.Channels, "frames, then", err)
	// Output:
	// 8000 Hz, 2 channels, 16 bits, 250ms
	// 100 frames, then EOF
}
