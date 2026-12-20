package apng_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/v2/image/apng"
)

func ExampleDecode() {
	f, err := os.Open("testdata/a_RGBA_d0_b1.png")
	if err != nil {
		panic(err)
	}
	defer f.Close()

	// Decode returns the default (still) image, so this works for
	// animated and plain PNG files alike.
	img, err := apng.Decode(f)
	if err != nil {
		panic(err)
	}
	fmt.Println(img.Bounds())
	// Output: (0,0)-(60,40)
}
