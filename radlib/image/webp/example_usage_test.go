package webp_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/image/webp"
)

func ExampleDecoder_DecodeImage() {
	b, err := os.ReadFile("testdata/test.webp")
	if err != nil {
		panic(err)
	}

	// A server accepting untrusted uploads can cap the canvas size.
	// Zero MaxPixels means DefaultMaxPixels; here the cap is tiny, so the
	// decoder refuses the file instead of allocating its pixels.
	small := webp.Decoder{MaxPixels: 16}
	_, _, err = small.DecodeImage(b)
	fmt.Println("refused:", err != nil)

	var d webp.Decoder
	img, info, err := d.DecodeImage(b)
	if err != nil {
		panic(err)
	}
	fmt.Println(img.Bounds(), info.Lossless, info.Animated)
	// Output:
	// refused: true
	// (0,0)-(128,128) false false
}
