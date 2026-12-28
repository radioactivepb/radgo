package caf_test

import (
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/caf"
)

// Look at a CAF file and count its packets. FFmpeg, which wrote this one,
// counts the last packet as full, although it holds less sound.
func Example() {
	f, err := os.Open("testdata/alac.caf")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	d, err := caf.NewReader(f)
	if err != nil {
		fmt.Println(err)
		return
	}
	t := d.Tracks()[0]
	fmt.Println(t.Codec, t.SampleRate, "Hz,", t.Channels, "channels,", t.PCM.BitsPerSample, "bits,", media.ToDuration(t.Duration, t.Timescale))
	packets, frames := 0, int64(0)
	for {
		p, err := d.ReadPacket()
		if err != nil {
			if err != io.EOF {
				fmt.Println(err)
			}
			break
		}
		packets++
		frames += p.Duration
	}
	fmt.Println(packets, "packets,", frames, "frames")
	// Output:
	// alac 48000 Hz, 2 channels, 16 bits, 170.666666ms
	// 2 packets, 8192 frames
}
