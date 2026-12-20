package vectorize_test

import (
	"fmt"
	"image"

	"git.radon.win/radon/radgo/radlib/image/vectorize"
)

// Trace a single horizontal stroke, three pixels thick.
func ExampleTrace() {
	ink := image.NewGray(image.Rect(0, 0, 200, 100))
	for i := range ink.Pix {
		ink.Pix[i] = 255 // paper
	}
	for y := 49; y < 52; y++ {
		for x := 20; x < 180; x++ {
			ink.Pix[y*ink.Stride+x] = 0 // ink
		}
	}
	res, err := vectorize.Trace(ink, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, s := range res.Shapes {
		if s.Kind == vectorize.Line && s.Length() > 100 {
			fmt.Printf("%v at y=%.1f, %.0f px long\n", s.Kind, s.P0.Y, s.Length())
		}
	}
	// Output:
	// line at y=50.5, 160 px long
}
