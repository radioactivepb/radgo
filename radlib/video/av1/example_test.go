package av1_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/v2/video/av1"
)

// Feed the decoder temporal units, as an MP4, Matroska or WebM reader
// returns them as packets (media/mp4, media/matroska). Here a raw OBU
// stream is decoded in one call.
func Example() {
	data, err := os.ReadFile("testdata/clip-aomgray.obu")
	if err != nil {
		panic(err)
	}
	var d av1.Decoder
	frames, err := d.Decode(data)
	if err != nil {
		panic(err)
	}
	f := frames[0]
	fmt.Println(len(frames), f.Width, f.Height, f.BitDepth, f.Monochrome)
	// Samples are uint16 at any bit depth: Y[y*YStride+x], and U and V at
	// CStride (here absent: the clip is monochrome).
	fmt.Println(len(f.Y) >= f.Height*f.YStride, len(f.U))
	// Output:
	// 8 256 192 8 true
	// true 0
}
