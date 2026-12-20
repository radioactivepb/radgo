package sixel_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/image/sixel"
)

func ExampleDecode() {
	// One column of six blue pixels: colour register 1 is set to blue
	// (RGB percentages 0, 0, 100), then "~" paints all six rows of a sixel.
	img := sixel.Decode([]byte("#1;2;0;0;100#1~"), 0)
	fmt.Println(img.Bounds(), img.RGBAAt(0, 0), img.RGBAAt(0, 5))
	// Output: (0,0)-(1,6) {0 0 255 255} {0 0 255 255}
}
