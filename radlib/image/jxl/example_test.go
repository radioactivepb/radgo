package jxl_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/image/jxl"
)

func Example() {
	data, err := os.ReadFile("testdata/frames.jxl")
	if err != nil {
		panic(err)
	}
	d := &jxl.Decoder{MaxPixels: 1 << 20}
	a, info, err := d.DecodeAll(data)
	if err != nil {
		panic(err)
	}
	fmt.Println(info.Width, info.Height, len(a.Frames), a.Frames[0].Duration)
	// Output: 40 30 3 100ms
}

// A JPEG that was packed comes out again byte for byte.
func ExampleDecoder_JPEG() {
	data, err := os.ReadFile("testdata/jpeg/full.jxl")
	if err != nil {
		panic(err)
	}
	original, err := (*jxl.Decoder)(nil).JPEG(data)
	if err != nil {
		panic(err)
	}
	fmt.Println(len(original), "bytes")
	// Output: 1931 bytes
}
