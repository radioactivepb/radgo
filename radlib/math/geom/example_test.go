package geom_test

import (
	"fmt"
	"math"

	"git.radon.win/radon/radgo/radlib/math/geom"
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

// Two overlapping squares: their union, intersection and difference.
func ExampleBoolean() {
	a := geom.RingSet{Rings: []geom.Ring{{{0, 0}, {4, 0}, {4, 4}, {0, 4}}}}
	b := geom.RingSet{Rings: []geom.Ring{{{2, 2}, {6, 2}, {6, 6}, {2, 6}}}}
	for _, op := range []geom.BoolOp{geom.OpUnion, geom.OpIntersection, geom.OpDifference} {
		out, err := geom.Boolean(op, a, b, nil)
		if err != nil {
			panic(err)
		}
		fmt.Println(op, out.Area(), out[0].Outer)
	}
	// Output:
	// union 28 [{0 0} {4 0} {4 2} {6 2} {6 6} {2 6} {2 4} {0 4}]
	// intersection 4 [{2 2} {4 2} {4 4} {2 4}]
	// difference 12 [{0 0} {4 0} {4 2} {2 2} {2 4} {0 4}]
}

// Clean repairs a ring that crosses itself. Under the Positive rule
// the loop that turns the other way is dropped; NonZero keeps it, as an
// SVG path with fill-rule nonzero would.
func ExampleClean() {
	bowtie := geom.Ring{{0, 0}, {2, 2}, {2, 0}, {0, 2}}
	fmt.Println(geom.Polygon{Outer: bowtie}.Validate(nil))
	for _, rule := range []geom.FillRule{geom.Positive, geom.NonZero} {
		out, err := geom.Clean(geom.RingSet{Rings: []geom.Ring{bowtie}, Rule: rule}, nil)
		if err != nil {
			panic(err)
		}
		fmt.Println(rule, len(out), out.Area())
	}
	// Output:
	// geom: Validate: ring 0 vertex 0: self-intersection at (1, 1): geom: invalid input
	// positive 1 1
	// nonzero 2 2
}

// The default grid keeps about 15 significant digits, so a sliver a
// millionth wide survives. A coarser Grid removes it.
func ExampleBoolOptions() {
	a := geom.RingSet{Rings: []geom.Ring{{{0, 0}, {10, 0}, {10, 10}, {0, 10}}}}
	b := geom.RingSet{Rings: []geom.Ring{{{0, 0}, {10.000001, 0}, {10.000001, 10}, {0, 10}}}}
	for _, grid := range []float64{0, 1.0 / 1024} {
		out, err := geom.Boolean(geom.OpDifference, b, a, &geom.BoolOptions{Grid: grid})
		if err != nil {
			panic(err)
		}
		fmt.Printf("grid %g: %d polygons\n", grid, len(out))
	}
	// Output:
	// grid 0: 1 polygons
	// grid 0.0009765625: 0 polygons
}

// A square grown by 1 with each join style. The square join cuts each
// corner at distance 1 from the vertex; round joins are inscribed
// polygons within Tolerance of the arc.
func ExampleOffsetPolygons() {
	square := geom.MultiPolygon{{Outer: geom.Ring{{0, 0}, {2, 0}, {2, 2}, {0, 2}}}}
	for _, j := range []geom.JoinStyle{geom.JoinMiter, geom.JoinSquare, geom.JoinBevel, geom.JoinRound} {
		out, err := geom.OffsetPolygons(square, 1, &geom.OffsetOptions{Join: j})
		if err != nil {
			panic(err)
		}
		fmt.Printf("%s: area %.3f, %d vertices\n", j, out.Area(), len(out[0].Outer))
	}
	shrunk, _ := geom.OffsetPolygons(square, -0.5, nil)
	fmt.Println("shrunk:", shrunk[0].Outer)
	// Output:
	// miter: area 16.000, 4 vertices
	// square: area 15.314, 8 vertices
	// bevel: area 14.000, 8 vertices
	// round: area 15.140, 132 vertices
	// shrunk: [{0.5 0.5} {1.5 0.5} {1.5 1.5} {0.5 1.5}]
}

// A line 2 units wide with round ends.
func ExampleOffsetPolylines() {
	line := geom.Polyline{{0, 0}, {10, 0}}
	out, err := geom.OffsetPolylines([]geom.Polyline{line}, 1, geom.EndRound, &geom.OffsetOptions{Join: geom.JoinRound})
	if err != nil {
		panic(err)
	}
	fmt.Printf("area %.2f (20 + π)\n", out.Area())
	// Output:
	// area 23.14 (20 + π)
}

// A square with a square hole as triangles. The indices are into pts, all
// vertices of the polygon in order: 0 to 3 are Outer's, 4 to 7 the hole's.
func ExamplePolygon_Triangulate() {
	frame := geom.Polygon{
		Outer: geom.Ring{{0, 0}, {10, 0}, {10, 10}, {0, 10}},
		Holes: []geom.Ring{{{4, 4}, {4, 6}, {6, 6}, {6, 4}}},
	}
	pts, tris, err := frame.Triangulate(nil)
	if err != nil {
		panic(err)
	}
	var area float64
	for _, t := range tris {
		area += geom.Ring{pts[t[0]], pts[t[1]], pts[t[2]]}.Area()
	}
	fmt.Println(len(pts), "points,", len(tris), "triangles, area", area)
	fmt.Println("first triangle:", tris[0])
	// Output:
	// 8 points, 8 triangles, area 96
	// first triangle: [0 4 3]
}

// The area a square tool covers along an L-shaped path.
func ExampleMinkowskiSweep() {
	tool := geom.Polygon{Outer: geom.Ring{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}}}
	path := geom.Polyline{{0, 0}, {10, 0}, {10, 10}}
	out, err := geom.MinkowskiSweep(tool, path, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out.Area(), out[0].Outer)
	// Output:
	// 44 [{-1 -1} {11 -1} {11 11} {9 11} {9 1} {-1 1}]
}

// MinkowskiSum grows a polygon. Eroding one (keeping the points p with
// p + q inside for every q of the tool) takes the complement: erode the
// box, then cut away the sum of the reflected tool with the parts of
// the box outside the polygon. The tool must have area: a sum with a
// point or a segment is empty.
func ExampleMinkowskiSum() {
	plate := geom.Polygon{
		Outer: geom.Ring{{0, 0}, {10, 0}, {10, 10}, {0, 10}},
		Holes: []geom.Ring{{{4, 4}, {4, 6}, {6, 6}, {6, 4}}},
	}
	tool := geom.Polygon{Outer: geom.Ring{{-0.5, -0.5}, {0.5, -0.5}, {0.5, 0.5}, {-0.5, 0.5}}}

	grown, err := geom.MinkowskiSum(plate, tool, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println("grown:", grown.Area())

	box, tb := plate.Bounds(), tool.Bounds()
	outside, err := geom.Difference(geom.MultiPolygon{{Outer: box.Ring()}}, geom.MultiPolygon{plate}, nil)
	if err != nil {
		panic(err)
	}
	var cut []geom.Polygon
	for _, p := range outside {
		s, err := geom.MinkowskiSum(p, tool.Transform(geom.Scale(-1, -1)), nil)
		if err != nil {
			panic(err)
		}
		cut = append(cut, s...)
	}
	inner := geom.Rect{Min: box.Min.Sub(tb.Min), Max: box.Max.Sub(tb.Max)}
	eroded, err := geom.Boolean(geom.OpDifference,
		geom.RingSet{Rings: []geom.Ring{inner.Ring()}}, geom.MultiPolygon(cut).RingSet(), nil)
	if err != nil {
		panic(err)
	}
	fmt.Println("eroded:", eroded.Area(), eroded[0].Holes)
	// Output:
	// grown: 120
	// eroded: 72 [[{3.5 3.5} {3.5 6.5} {6.5 6.5} {6.5 3.5}]]
}

// Two curves that cross, and two parts of one curve.
func ExampleCubicBez_IntersectCubic() {
	c := geom.CubicBez{P0: geom.Pt(0, 0), P1: geom.Pt(1, 3), P2: geom.Pt(3, -3), P3: geom.Pt(4, 0)}
	d := geom.CubicBez{P0: geom.Pt(0, 1), P1: geom.Pt(2, 1), P2: geom.Pt(2, -1), P3: geom.Pt(4, -1)}
	hits, _ := c.IntersectCubic(d, 0)
	for _, h := range hits {
		fmt.Printf("c at %.3f meets d at %.3f in (%.3f, %.3f)\n", h.T, h.U, h.P.X, h.P.Y)
	}

	// Sub rounds, so ask for shared pieces with a small tolerance.
	ends, overlap := c.Sub(0, 0.6).IntersectCubic(c.Sub(0.3, 1), 1e-12)
	fmt.Println(overlap)
	for _, h := range ends {
		fmt.Printf("%.3f %.3f\n", h.T, h.U)
	}
	// Output:
	// c at 0.232 meets d at 0.162 in (0.831, 0.860)
	// c at 0.500 meets d at 0.500 in (2.000, 0.000)
	// c at 0.768 meets d at 0.838 in (3.169, -0.860)
	// true
	// 0.500 0.000
	// 1.000 0.429
}
