package sixel_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/image/sixel"
)

// Decode reads the sixel data of a DCS sequence (after "ESC P q"): here a
// 12x12 image with a red band over a green one.
func Example() {
	img := sixel.Decode([]byte("\"1;1;12;12#1;2;100;0;0#2;2;0;100;0#1!12~-#2!12~"), 0)
	fmt.Println(img.Bounds(), img.RGBAAt(3, 2), img.RGBAAt(3, 9))
	// Output: (0,0)-(12,12) {255 0 0 255} {0 255 0 255}
}

// DecodeOptions bounds the pixel count as well as the sides, for data
// from a program that may be hostile: here the raster attributes ask for
// 9999 x 9999 pixels, which is ignored, and only what was drawn is kept.
func ExampleDecodeOptions() {
	img := sixel.DecodeOptions([]byte("\"1;1;9999;9999#1!40~"), &sixel.Options{MaxPixels: 1 << 20})
	fmt.Println(img.Bounds())
	// Output: (0,0)-(40,6)
}
