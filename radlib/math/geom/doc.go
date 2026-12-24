// Package geom is 2D computational geometry in float64: points and affine
// transforms, rectangles, segments and lines, polylines and polygons with
// holes, quadratic and cubic Bézier curves, elliptical arcs, the
// algorithms built on them (exact orientation and in-circle predicates,
// segment and curve-line intersection, point-in-polygon, area and centroid,
// convex hull, simplification, flattening), polygon boolean operations,
// offsets and Minkowski sums with a validity check, triangulation of
// polygons with holes, and an R-tree spatial index for hit testing and
// culling over many shapes.
//
// # When to use it
//
// Use geom when you need answers about shapes: does this point lie inside
// that outline, where does this curve cross that line, how do I turn this
// Bézier into line segments no further than 0.01 from the curve, which of
// ten thousand drawing entities lie under the cursor or in the viewport.
// Typical callers are CAD and vector-drawing viewers and editors, map and
// diagram views, and code that converts vector formats (PDF, SVG, DXF,
// font outlines).
//
// Do not use it for:
//
//   - Drawing pixels. A rasterizer (for example the gfx package of this
//     library, image/gfx) fills and strokes shapes; geom only computes them.
//   - 3D geometry, geodesy (latitude and longitude on a sphere) or map
//     projections. geom is planar and unit-less.
//   - Integer pixel rectangles. The standard library's image.Rectangle is
//     the right type for those.
//   - Arbitrary-precision or exact-rational geometry. Coordinates are
//     float64; only the predicates are exact (see Tolerance model).
//
// # Quick start
//
// Points are plain values; slices of points are polylines (open) and
// rings (closed):
//
//	square := geom.Ring{{0, 0}, {10, 0}, {10, 10}, {0, 10}}
//	fmt.Println(square.Area())                   // 100
//	fmt.Println(square.Locate(geom.Pt(5, 5)))    // inside
//
//	hull := geom.ConvexHull([]geom.Point{{0, 0}, {10, 0}, {5, 5}, {10, 10}, {0, 10}})
//	fmt.Println(len(hull))                       // 4: (5, 5) is inside
//
//	c := geom.CubicBez{P0: geom.Pt(0, 0), P1: geom.Pt(0, 10),
//		P2: geom.Pt(10, 10), P3: geom.Pt(10, 0)}
//	pts := c.Flatten(0.01, []geom.Point{c.P0}) // within 0.01 of the curve
//
// An [RTree] indexes shapes by their bounding boxes:
//
//	var idx geom.RTree[int]
//	for i, s := range shapes {
//		idx.Insert(s.Bounds(), i)
//	}
//	for _, i := range idx.Search(view) { // every shape that may be visible
//		draw(shapes[i])
//	}
//
// # Coordinates and orientation
//
// Coordinates are float64 in whatever unit the caller uses (millimetres,
// pixels, font units); geom never assumes one. Angles are radians
// everywhere, including in [SVGArc] (SVG files write degrees: multiply by
// π/180).
//
// geom uses the mathematical convention, x to the right and y up.
// "Counter-clockwise" and "positive area" are meant in that frame: a ring
// that turns counter-clockwise has positive [Ring.Area], and
// [Orient] returns [CounterClockwise] when c lies to the left of the
// directed line a→b. The formulas do not care which way y points; if
// your y axis points down (screen coordinates, SVG, the image/gfx
// package), everything still works, but a ring with positive area then
// looks clockwise on screen.
//
// # Types shared with other packages
//
// [Point] has exactly the fields X, Y float64 and [Affine] the fields
// A, B, C, D, E, F float64 with the meaning (x, y) → (A·x + C·y + E,
// B·x + D·y + F), the convention of PostScript, PDF and the HTML canvas.
// Any other struct type with the same fields (image/gfx's Point and
// Affine, cad/drawing's Point) converts with an ordinary Go conversion,
// for example geom.Point(q) or gfx.Affine(m), at no cost. [PointsFrom]
// and [PointsTo] convert whole slices. A transform stored as six numbers
// in that order (doc/pdf's Matrix) converts with [AffineFromArray] and
// [Affine.Array]. [Affine.Then] composes in the same order as image/gfx's
// Then (doc/pdf's Matrix.Mul). geom imports none of those packages.
//
// [Rect] is stored as Min and Max corners (like image.Rectangle) and is
// closed, not as position and size (image/gfx's Rect); [RectXYWH] and
// [Rect.XYWH] convert.
//
// # Tolerance model
//
// geom has two levels of precision and never hides an epsilon:
//
//  1. Predicates are exact. [Orient2D], [Orient], [InCircle] and every
//     decision built only on them ([Ring.Locate], [Ring.Winding],
//     [ConvexHull], [Segment.Contains], the Kind of [Segment.Intersect],
//     [Polygon.Validate], [Polygon.Triangulate])
//     give the answer exact arithmetic on the float64 inputs would give,
//     for every finite input. A floating-point filter with Shewchuk's
//     error bounds decides the common case; math/big decides the rest.
//     Which hits [CubicBez.IntersectCubic] returns is exact, too (see
//     there for coordinates of extremely different sizes).
//  2. Constructions are rounded. A computed point (an intersection, a
//     point on a curve, a centroid) is the float64 result of a
//     documented formula and can be off by a few units in the last place
//     (more for nearly parallel lines or tangential curve hits).
//
// Functions that approximate curves take an explicit tolerance in
// coordinate units (the maximum distance between the curve and its
// approximation, or the error of a length).
//
// Polygon boolean operations ([Boolean], [Clean], [UnionAll]), offsets
// ([OffsetPolygons], [OffsetPolylines]) and Minkowski sums
// ([MinkowskiSum], [MinkowskiSweep]) add a third rule: they snap to a
// grid. Every output vertex is a multiple of [BoolOptions].Grid, a power
// of two that by default keeps about 15 significant digits of the
// largest coordinate. On that grid the work is exact, so:
//
//   - every result passes [MultiPolygon.Validate];
//   - parts thinner than about Grid may vanish, and vertices closer than
//     that merge (pass a coarser Grid to clean up more);
//   - apart from that, a boolean result is within √2·Grid of the
//     exact one, an offset within that plus the offset's Tolerance, a
//     Minkowski sum within 4·Grid (its inputs are cleaned first, so
//     their thin parts vanish too);
//   - results are the same bits on every platform: no step depends on
//     how a platform rounds or fuses floating-point operations.
//
// # Untrusted input
//
// Functions whose work is more than linear in their input take an options
// struct with [Limits] and return an error. Coordinates that are NaN or
// infinite are rejected with an error wrapping [ErrNonFinite]; inputs
// with more than [DefaultMaxVertices] vertices, or that would take more
// than [DefaultMaxWork] steps or find more than
// [DefaultMaxIntersections] crossings, fail with an error wrapping
// [ErrTooLarge]. Coordinates too large for the snap grid fail with
// [ErrRange].
// Curve flattening is capped at [DefaultMaxFlattenSegments] segments per
// curve and curve searches have fixed work bounds. Other functions take
// no limits; they return NaN, an empty result or a documented zero value
// for non-finite input instead of an error. No function panics on bad
// geometry. The R-tree refuses boxes that are empty or not finite.
//
// # Ownership
//
// Functions and methods never keep a reference to slices they are given
// and never modify them; results are newly allocated, except functions
// with a dst parameter, which append to dst and return the extended slice
// (pass nil for a new one), and the [Path] builder methods, which append
// like the built-in append.
//
// # Concurrency
//
// Every type except [RTree] is a plain value with no hidden state, and
// every function is safe for concurrent use. Sharing a slice between
// goroutines is safe as long as nobody modifies it. An RTree allows
// concurrent reads but needs exclusive access to change it.
//
// # Status
//
// Experimental: new in 0.3.0; the API may change in any release. The
// predicates are tested against exact math/big evaluation on random and
// nearly degenerate input, the curve and arc code against dense sampling
// and independent formulas, and the R-tree against brute-force search
// under random inserts and deletes. [Polygon.Validate] is checked
// against a brute-force validator. Boolean operations are checked
// against exact point-in-polygon tests, offsets against exact distances
// and Minkowski sums against an exact overlap test, all on random and
// fuzzed input, and all three against recorded outputs of Clipper2
// 1.5.4 (by area and point samples, not vertex by vertex).
// [Polygon.Triangulate] is checked for an exact cover of the polygon on
// random and fuzzed input. Hashes of fixed sets of results are compared
// across platforms.
// The predicates are not yet compared with Shewchuk's predicates.c.
// [CubicBez.IntersectCubic] is checked against a search that shares no
// code with it, on random and on nearly equal curves, and each hit with
// 600-bit Newton steps.
package geom
