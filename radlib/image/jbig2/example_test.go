package jbig2_test

import (
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/image/jbig2"
)

func ExampleDecode() {
	// A page of 8 x 3 pixels, and a region that makes its last row black.
	data := []byte{
		0, 0, 0, 0, 48, 0, 1, 0, 0, 0, 19, // segment 0: a page
		0, 0, 0, 8, 0, 0, 0, 3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 1, 39, 0, 1, 0, 0, 0, 21, // segment 1: a generic region
		0, 0, 0, 8, 0, 0, 0, 3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0xC9, 0xA8, 0xA0,
	}
	img, err := jbig2.Decode(data, nil)
	if err != nil {
		log.Fatal(err)
	}
	for y := range img.Rect.Dy() {
		fmt.Println(img.Pix[y*img.Stride:][:img.Rect.Dx()]) // 1 is black
	}
	// Output:
	// [0 0 0 0 0 0 0 0]
	// [0 0 0 0 0 0 0 0]
	// [1 1 1 1 1 1 1 1]
}
