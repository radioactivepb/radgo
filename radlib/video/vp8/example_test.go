package vp8_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/video/vp8"
)

// Feed the decoder packets, as a WebM reader returns them (media/matroska).
// Here one is taken out of an IVF file, whose headers have 32 and 12 bytes.
func Example() {
	data, err := os.ReadFile("testdata/fine.ivf")
	if err != nil {
		panic(err)
	}
	size := int(data[32]) | int(data[33])<<8 | int(data[34])<<16
	var d vp8.Decoder
	frames, err := d.Decode(data[44:][:size])
	if err != nil {
		panic(err)
	}
	f := frames[0]
	fmt.Println(f.Width, f.Height)
	fmt.Println(len(f.Planes[0]) == f.Height*f.Strides[0], len(f.Planes[1]) == f.Height/2*f.Strides[1])
	// Output:
	// 130 98
	// true true
}
