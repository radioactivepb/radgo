package docscan_test

import (
	"errors"
	"fmt"
	"image"
	"image/color"

	"git.radon.win/radon/radgo/radlib/image/docscan"
)

// A scan larger than Options.MaxPixels is refused with ErrTooLarge.
func ExampleProcess() {
	img := image.NewGray(image.Rect(0, 0, 400, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			v := uint8(230) // paper
			if y >= 140 && y < 144 && x >= 40 && x < 360 {
				v = 20 // ink
			}
			img.SetGray(x, y, color.Gray{v})
		}
	}
	_, err := docscan.Process(img, &docscan.Options{NoPage: true, MaxPixels: 10000})
	fmt.Println(errors.Is(err, docscan.ErrTooLarge))

	// Without the cap the whole image is the sheet: no page edge is searched for.
	res, err := docscan.Process(img, &docscan.Options{NoPage: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("page found:", res.PageFound, res.Ink.Bounds().Dx() > res.Ink.Bounds().Dy())
	// Output:
	// true
	// page found: false true
}
