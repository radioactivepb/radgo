package jpegmeta_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/v2/image/jpegmeta"
)

func ExampleDecode() {
	f, err := os.Open("testdata/prog.jpg")
	if err != nil {
		panic(err)
	}
	defer f.Close()

	// Decode returns the pixels (via image/jpeg) plus the metadata.
	img, info, err := jpegmeta.Decode(f)
	if err != nil {
		panic(err)
	}
	fmt.Println(img.Bounds(), info.Progressive, info.ICC != nil)
	// Output: (0,0)-(16,8) true true
}
