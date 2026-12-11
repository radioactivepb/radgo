// Package geom is 2D computational geometry in float64: points and affine
// transforms, rectangles, segments and lines, polylines and polygons with
// holes, quadratic and cubic Bézier curves, elliptical arcs, and the
// algorithms built on them (exact orientation and in-circle predicates,
// segment intersection, point-in-polygon, area and centroid, convex hull,
// simplification, polygon boolean operations, offsetting and
// triangulation). Boolean operations, offsetting and triangulation are
// planned and not in the API yet (see Status below).
//
// EXPERIMENTAL, WORK IN PROGRESS: this package is an API sketch. Its
// functions are unimplemented: they panic or return an "unimplemented"
// error (see Status below). Do not use it yet.
//
// # When to use it
//
// Use geom when you need answers about shapes: does this point lie inside
// that outline, where do these two curves cross, what is the union of
// these two regions (planned), what is the outline 2 mm outside this part
// (planned), how do I
// turn this Bézier into line segments no further than 0.01 from the curve.
// Typical callers convert vector drawings (PDF, SVG, DXF, font outlines),
// clean up CAD geometry or prepare shapes for a mesh.
//
// Do not use it for:
//
//   - Drawing pixels. A rasterizer (for example the gfx package of this
//     library, image/gfx) fills and strokes shapes; geom only computes them.
//   - 3D geometry, geodesy (latitude and longitude on a sphere) or map
//     projections. geom is planar and unit-less.
//   - Integer pixel rectangles. The standard library's image.Rectangle is
//     the right type for those.
//   - Spatial indexes over many shapes (R-trees, quadtrees). geom works on
//     one or two shapes at a time.
//   - Arbitrary-precision or exact-rational geometry. Coordinates are
//     float64; only the predicates are exact (see Tolerance model).
//
// # Quick start
//
// Points are plain values; slices of points are polylines (open) and
// rings (closed):
//
//	square := geom.Ring{{0, 0}, {10, 0}, {10, 10}, {0, 10}}
//	fmt.Println(square.Area())                          // 100
//	fmt.Println(square.Locate(geom.Point{5, 5}))        // inside
//
//	hull := geom.ConvexHull([]geom.Point{{0, 0}, {10, 0}, {5, 5}, {10, 10}, {0, 10}})
//	fmt.Println(len(hull))                              // 4: (5, 5) is inside
//
//	c := geom.CubicBez{P0: geom.Point{0, 0}, P1: geom.Point{0, 10},
//		P2: geom.Point{10, 10}, P3: geom.Point{10, 0}}
//	pts := c.Flatten(0.01, nil) // points within 0.01 of the curve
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
// [Affine.Array]. geom imports none of those packages.
//
// [Rect] is stored as Min and Max corners (like image.Rectangle), not as
// position and size; [RectXYWH] and [Rect.XYWH] convert.
//
// # Tolerance model
//
// geom has three levels of precision and never hides an epsilon:
//
//  1. Predicates are exact. [Orient2D], [Orient], [InCircle] and every
//     decision built only on them ([Ring.Locate], [ConvexHull], the
//     classification in [Segment.Intersect]) give the answer exact
//     arithmetic on the float64 inputs would give, for every finite input.
//     They use Shewchuk's adaptive-precision floating-point method and fall
//     back to math/big when an intermediate value could overflow or
//     underflow.
//  2. Constructions are rounded. A computed point (an intersection, a
//     point on a curve, a centroid) is the nearest float64 result of a
//     documented formula and can be off by a few units in the last place;
//     each function states its error bound.
//  3. Boolean operations and offsets (stage 2 below; not in this sketch's
//     API yet) will snap to a grid: they will round every input coordinate
//     to a multiple of a grid step and work exactly in integers from
//     there. Every output vertex will be a grid point, so the output can
//     differ from the true answer by at most half a grid diagonal
//     (grid·√2/2) per vertex. By default the grid will be chosen from the
//     input's bounding box so that it is about 2⁻⁵⁰ of the largest
//     coordinate.
//
// Functions that approximate curves take an explicit tolerance in
// coordinate units (the maximum distance between the curve and its
// approximation).
//
// # Untrusted input
//
// Functions whose work is more than linear in their input take an options
// struct with [Limits] and return an error. Coordinates that are NaN or
// infinite are rejected with an error wrapping [ErrNonFinite]; inputs
// with more than [DefaultMaxVertices] vertices, or that would produce more
// than [DefaultMaxIntersections] crossings or more than [DefaultMaxWork]
// steps, fail with an error wrapping [ErrTooLarge]. Linear-time functions
// (area, length, bounds, Locate) take no limits; they return NaN or a
// documented zero result for non-finite input instead of an error. No
// function panics on bad geometry.
//
// # Ownership
//
// Functions and methods never keep a reference to slices they are given
// and never modify them; results are newly allocated, except functions
// with a dst parameter, which append to dst and return the extended slice
// (pass nil for a new one).
//
// # Concurrency
//
// Every type is a plain value with no hidden state, and every function is
// safe for concurrent use. Sharing a slice between goroutines is safe as
// long as nobody modifies it.
//
// # Status
//
// Experimental: API sketch only. No stub silently does nothing:
//
//   - Return an error matching errors.ErrUnsupported (the standard
//     library's, not this package's ErrUnsupported): SimplifyDP,
//     SimplifyVW and Polygon.Validate.
//   - Implemented: the InputError methods.
//   - Panic with "geom: unimplemented": every other function and method.
//
// Stage 1 (primitives, predicates, Béziers, arcs, hull,
// simplification, point-in-polygon) is planned against math/big reference
// results and recorded predicate vectors, stage 2 (boolean operations,
// offsetting, Minkowski sums) against recorded Clipper2 outputs, stage 3
// (triangulation) against earcut's fixtures. The stage 2 and 3 functions
// are not in the API yet. See DESIGN.md.
package geom
