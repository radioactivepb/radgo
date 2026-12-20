package avif_test

import (
	"bytes"
	"fmt"
	"image"
	"os"

	_ "git.radon.win/radon/radgo/radlib/image/avif" // registers "avif" with image.Decode
)

func Example() {
	b, err := os.ReadFile("testdata/white_1x1.avif")
	if err != nil {
		panic(err)
	}
	img, format, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		panic(err)
	}
	fmt.Println(format, img.Bounds(), img.At(0, 0))
	// Output: avif (0,0)-(1,1) {253 253 253 255}
}
