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

// A profile from chromaticities and gamma, as BMP and PNG files describe
// their colour space, converts pixels to sRGB.
func ExampleNewRGB() {
	// Adobe RGB (1998) primaries, D65 white, gamma 563/256.
	p, err := icc.NewRGB([2]float64{0.3127, 0.3290},
		[2]float64{0.64, 0.33}, [2]float64{0.21, 0.71}, [2]float64{0.15, 0.06},
		[3]float64{563.0 / 256, 563.0 / 256, 563.0 / 256})
	if err != nil {
		panic(err)
	}
	t, err := icc.NewTransform(p, icc.SRGB(), icc.Perceptual, 0)
	if err != nil {
		panic(err)
	}
	px := []byte{255, 255, 255}
	t.Bytes(px, px)
	fmt.Println(px)
	// Output: [255 255 255]
}
