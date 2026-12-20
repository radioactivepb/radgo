package icc_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/image/icc"
)

// Convert Display P3 colours to sRGB. For whole images, Transform.Image
// or ToSRGB with the profile embedded in the file.
func Example() {
	b, err := os.ReadFile("testdata/DisplayP3-v4.icc")
	if err != nil {
		panic(err)
	}
	p3, err := icc.Parse(b)
	if err != nil {
		panic(err)
	}
	t, err := icc.NewTransform(p3, icc.SRGB(), icc.Perceptual, 0)
	if err != nil {
		panic(err)
	}
	src := []byte{255, 0, 0, 0, 128, 0} // P3 red, a mid green
	dst := make([]byte, len(src))
	t.Bytes(dst, src)
	fmt.Println(p3.Description, dst)
	// Output: sP3 [255 0 0 0 130 0]
}
