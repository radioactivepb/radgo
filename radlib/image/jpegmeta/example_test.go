package jpegmeta_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/image/jpegmeta"
)

// Parse reads a JPEG's headers (size, colour model, ICC, EXIF,
// orientation) without decoding the pixels; Decode also returns the
// image, CMYK and Adobe YCCK included.
func Example() {
	for _, name := range []string{"base.jpg", "prog.jpg", "cmyk.jpg"} {
		f, err := os.Open("testdata/" + name)
		if err != nil {
			panic(err)
		}
		info, err := jpegmeta.Parse(f)
		f.Close()
		if err != nil {
			panic(err)
		}
		fmt.Println(name, info.Width, info.Height, info.Components, info.Progressive, info.Orientation, info.ICC != nil)
	}
	// Output:
	// base.jpg 16 8 3 false 1 false
	// prog.jpg 16 8 3 true 6 true
	// cmyk.jpg 16 8 4 false 1 false
}
