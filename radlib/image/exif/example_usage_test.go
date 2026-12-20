package exif_test

import (
	"fmt"
	"image"

	"git.radon.win/radon/radlib-go/v2/image/exif"
)

func ExampleOrient() {
	// A 2x1 landscape image whose EXIF Orientation is 6 (rotate 90 degrees
	// clockwise to display it upright). Orient returns the upright pixels.
	src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	upright := exif.Orient(src, 6)
	fmt.Println(src.Bounds().Dx(), src.Bounds().Dy(), "->", upright.Bounds().Dx(), upright.Bounds().Dy())

	// Orientation 1 (or anything out of range) leaves the image unchanged.
	fmt.Println(exif.Orient(src, 1).Bounds())
	// Output:
	// 2 1 -> 1 2
	// (0,0)-(2,1)
}
