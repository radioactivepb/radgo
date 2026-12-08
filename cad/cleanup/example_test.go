package cleanup_test

import (
	"fmt"
	"math"

	"git.radon.win/radon/radlib-go/cad/cleanup"
	"git.radon.win/radon/radlib-go/cad/drawing"
)

func ExampleArcsFromSegments() {
	// A quarter circle flattened to 16 segments, as a PDF might store it.
	var pts []drawing.Point
	for i := 0; i <= 16; i++ {
		a := math.Pi / 2 * float64(i) / 16
		pts = append(pts, drawing.Point{X: 10 * math.Cos(a), Y: 10 * math.Sin(a)})
	}
	for _, p := range cleanup.ArcsFromSegments(pts, drawing.Style{}, nil) {
		fmt.Printf("kind %d radius %.3f sweep %.1f°\n", p.Kind, p.Radius, p.Sweep*180/math.Pi)
	}
	// Output: kind 1 radius 10.000 sweep 90.0°
}
