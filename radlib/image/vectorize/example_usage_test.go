package vectorize_test

import (
	"fmt"
	"image"
	"math"

	"git.radon.win/radon/radlib-go/v2/image/vectorize"
)

// Trace a ring drawn as one circle of radius 40, three pixels wide.
func ExampleTrace_circle() {
	ink := image.NewGray(image.Rect(0, 0, 200, 200))
	for i := range ink.Pix {
		ink.Pix[i] = 255 // paper
	}
	for y := 0; y < 200; y++ {
		for x := 0; x < 200; x++ {
			d := math.Hypot(float64(x)+0.5-100, float64(y)+0.5-100)
			if d >= 38.5 && d <= 41.5 {
				ink.Pix[y*ink.Stride+x] = 0 // ink
			}
		}
	}
	res, err := vectorize.Trace(ink, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, s := range res.Shapes {
		if s.Kind == vectorize.Circle {
			fmt.Printf("circle at (%.0f, %.0f), radius %.0f\n", s.Center.X, s.Center.Y, s.Radius)
		}
	}
	// Output:
	// circle at (100, 100), radius 40
}
