package apng_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/image/apng"
)

// DecodeAll gives every frame of an animated PNG (a plain PNG is one
// frame); image.Decode, with this package imported, gives the first.
func Example() {
	b, err := os.ReadFile("testdata/a_RGBA_d0_b1.png")
	if err != nil {
		panic(err)
	}
	var d apng.Decoder
	a, info, err := d.DecodeAll(b)
	if err != nil {
		panic(err)
	}
	fmt.Println(info.Width, info.Height, info.Animated, info.Frames, len(a.Frames), a.Frames[0].Duration)
	// Output: 60 40 true 5 5 40ms
}
