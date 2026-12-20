package cleanup_test

import (
	"fmt"
	"math"

	"git.radon.win/radon/radgo/radlib/cad/cleanup"
	"git.radon.win/radon/radgo/radlib/cad/drawing"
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

// A wire drawn as two overlapping strokes and a corner, as a PDF producer
// may store it, becomes one polyline of two lines.
func Example() {
	tol := 0.01 // drawing units
	pieces := []cleanup.Piece{
		{Kind: cleanup.KindLine, P0: drawing.Point{X: 0, Y: 0}, P1: drawing.Point{X: 60, Y: 0}},
		{Kind: cleanup.KindLine, P0: drawing.Point{X: 40, Y: 0}, P1: drawing.Point{X: 100, Y: 0}},
		{Kind: cleanup.KindLine, P0: drawing.Point{X: 100, Y: 0}, P1: drawing.Point{X: 100, Y: 50}},
	}
	pieces = cleanup.MergeCollinear(pieces, tol)
	for _, ch := range cleanup.Join(pieces, tol) {
		ch = cleanup.PurgeCollinear(ch, tol)
		fmt.Println("closed:", ch.Closed)
		for _, p := range ch.Pieces {
			fmt.Println(p.P0, "->", p.P1)
		}
	}
	// Output:
	// closed: false
	// {0 0} -> {100 0}
	// {100 0} -> {100 50}
}

// Two squares sharing an edge merge into the outline of the rectangle.
func ExampleUnionRings() {
	a := []drawing.Point{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}, {X: 0, Y: 10}}
	b := []drawing.Point{{X: 10, Y: 0}, {X: 20, Y: 0}, {X: 20, Y: 10}, {X: 10, Y: 10}}
	loops, ok := cleanup.UnionRings([][]drawing.Point{a, b}, 0.01)
	fmt.Println(ok, loops)
	// Output: true [[{0 0} {20 0} {20 10} {0 10}]]
}

// A quarter circle exported as one cubic Bézier, as CAD programs do,
// comes back as an arc.
func ExampleBezierToArc() {
	k := 4.0 / 3 * (math.Sqrt2 - 1) * 10 // control distance for r = 10
	bz := cleanup.Piece{
		Kind: cleanup.KindBezier,
		P0:   drawing.Point{X: 10, Y: 0},
		C1:   drawing.Point{X: 10, Y: k},
		C2:   drawing.Point{X: k, Y: 10},
		P1:   drawing.Point{X: 0, Y: 10},
	}
	if a, ok := cleanup.BezierToArc(bz, 1, 0.01); ok {
		fmt.Printf("centre (%.3f, %.3f) radius %.3f sweep %.1f°\n", a.Center.X, a.Center.Y, a.Radius, a.Sweep*180/math.Pi)
	}
	// Output: centre (0.000, 0.000) radius 10.000 sweep 90.0°
}

// Two pieces of one slanted line traced from a scan, 3 units wide: their
// directions differ by about 0.5°, too much for MergeCollinear.
func ExampleMergeNearCollinear() {
	pieces := []cleanup.Piece{
		{Kind: cleanup.KindLine, P0: drawing.Point{X: 10, Y: 4.2}, P1: drawing.Point{X: 50, Y: 20}},
		{Kind: cleanup.KindLine, P0: drawing.Point{X: 51, Y: 20.6}, P1: drawing.Point{X: 100, Y: 39.8}},
	}
	stroke := 3.0
	fmt.Println(len(cleanup.MergeCollinear(pieces, stroke/2)), "pieces")
	out := cleanup.MergeNearCollinear(pieces, cleanup.NearCollinearOptions{Offset: stroke / 2, Gap: 2 * stroke})
	for _, p := range out {
		fmt.Printf("(%.1f, %.1f) -> (%.1f, %.1f)\n", p.P0.X, p.P0.Y, p.P1.X, p.P1.Y)
	}
	// Output:
	// 2 pieces
	// (10.0, 4.2) -> (100.0, 39.8)
}
