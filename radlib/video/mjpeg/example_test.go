package mjpeg_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/video/mjpeg"
)

// Feed the decoder packets as a demuxer returns them: a JPEG image each, or the
// two of a frame's fields.
func Example() {
	packet, err := os.ReadFile("testdata/one.jpg")
	if err != nil {
		panic(err)
	}
	var d mjpeg.Decoder
	frames, err := d.Push(packet, 40) // those that are ready by now
	if err != nil {
		panic(err)
	}
	rest, err := d.Drain()
	if err != nil {
		panic(err)
	}
	f := append(frames, rest...)[0]
	fmt.Println(f.Width, f.Height, f.Gray, f.Tag)
	f.Release()
	// Output:
	// 75 59 true 40
}
