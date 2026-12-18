package geom_test

import (
	"fmt"
	"math"

	"git.radon.win/radon/radlib-go/v2/math/geom"
)

func Example() {
	square := geom.Ring{{0, 0}, {10, 0}, {10, 10}, {0, 10}}
	fmt.Println(square.Area())
	fmt.Println(square.Locate(geom.Pt(5, 5)), square.Locate(geom.Pt(10, 3)), square.Locate(geom.Pt(11, 3)))

	hull := geom.ConvexHull([]geom.Point{{0, 0}, {10, 0}, {5, 5}, {10, 10}, {0, 10}})
	fmt.Println(hull)
	// Output:
	// 100
	// inside boundary outside
	// [{0 0} {10 0} {10 10} {0 10}]
}

// Hit testing: index many shapes by their bounding boxes, then test the
// exact geometry of the few the index returns.
func ExampleRTree() {
	segs := []geom.Segment{
		{A: geom.Pt(0, 0), B: geom.Pt(100, 100)},
		{A: geom.Pt(0, 100), B: geom.Pt(100, 0)},
		{A: geom.Pt(200, 0), B: geom.Pt(300, 0)},
	}
	var idx geom.RTree[int]
	for i, s := range segs {
		idx.Insert(s.Bounds(), i)
	}

	cursor, pick := geom.Pt(30, 31), 2.0
	for _, i := range idx.Search(geom.Rect{Min: cursor, Max: cursor}.Inset(-pick)) {
		if segs[i].Dist(cursor) <= pick {
			fmt.Println("hit segment", i)
		}
	}

	// The nearest box to a point far to the right.
	for _, i := range idx.Nearest(geom.Pt(400, 10)) {
		fmt.Println("nearest", i)
		break
	}
	// Output:
	// hit segment 0
	// nearest 2
}

// Converting a DXF polyline bulge to an arc and the arc to SVG path data.
func ExampleArcFromBulge() {
	// A half circle, counter-clockwise from (0, 0) to (2, 0).
	a, _ := geom.ArcFromBulge(geom.Pt(0, 0), geom.Pt(2, 0), 1)
	fmt.Printf("centre %v radius %v sweep %.4f\n", a.Center, a.Rx, a.Sweep)
	fmt.Printf("lowest point y=%.4f\n", a.Bounds().Min.Y)

	s, _ := a.SVG()
	fmt.Printf("A %g %g %g %d %d %g %g\n", s.Rx, s.Ry, s.Rotation*180/math.Pi,
		b2i(s.Large), b2i(s.Sweep), s.To.X, math.Abs(s.To.Y))
	// Output:
	// centre {1 0} radius 1 sweep 3.1416
	// lowest point y=-1.0000
	// A 1 1 0 0 1 2 0
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Flattening a cubic Bézier for a renderer or a polygon test.
func ExampleCubicBez_Flatten() {
	c := geom.CubicBez{P0: geom.Pt(0, 0), P1: geom.Pt(0, 10), P2: geom.Pt(10, 10), P3: geom.Pt(10, 0)}
	coarse := c.Flatten(1, []geom.Point{c.P0})
	fine := c.Flatten(0.01, []geom.Point{c.P0})
	fmt.Println(len(coarse), len(fine))
	fmt.Println(fine[len(fine)-1] == c.P3)
	// Output:
	// 5 34
	// true
}
