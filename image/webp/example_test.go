package webp_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/v2/image/webp"
)

// Unlike golang.org/x/image/webp, this decodes lossless, alpha and
// animated files too.
func Example() {
	var d webp.Decoder
	for _, name := range []string{"test.webp", "lossless4.webp", "anim_ll.webp"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			panic(err)
		}
		info, err := d.Parse(b)
		if err != nil {
			panic(err)
		}
		fmt.Println(name, info.Width, info.Height, info.Lossless, info.HasAlpha, info.Animated, info.Frames)
	}
	// Output:
	// test.webp 128 128 false false false 1
	// lossless4.webp 256 256 true true false 1
	// anim_ll.webp 80 60 true true true 6
}
