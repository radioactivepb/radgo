# math/geom: design record

Implemented for 0.3 (issue #485) from the paused API sketch that lived in
`internal/sketch/math/geom` (paused 2026-12-09). This file records the
choices made when it was built and what is left for later stages.

## Boundary with other packages

- **image/gfx.** `Point` and `Affine` have the same fields and meaning as
  gfx's, so they convert with a plain Go conversion; `Rotate` builds the
  same matrix and `Then` composes in the same order. `Rect` differs on
  purpose: gfx's is position and size and half-open (for pixels), geom's
  is closed Min/Max corners (for bounding boxes, unions and exact
  containment). `FillRule` values NonZero and EvenOdd equal gfx's.
- **doc/pdf.** `pdf.Matrix` is `[6]float64` in the same a b c d e f
  order; `AffineFromArray` and `Affine.Array` convert. No third matrix
  convention.
- **cad/drawing.** `drawing.Point` converts with `geom.Point(p)` or
  `PointsFrom`/`PointsTo`. geom imports none of these packages.
- **cad/cleanup** has private helpers that geom now covers (circle through
  three points, ring area, point in ring, segment distance). They were
  not moved: cleanup's are tuned with tolerances to its own robustness
  tests, and swapping them is a separate, test-driven change.

## Tolerance model

1. Predicates are exact. `Orient2D` and `InCircle` use Shewchuk's
   first-stage error bounds (ccwerrboundA, iccerrboundA) as a filter and
   fall back to `math/big.Float` at a precision that makes every
   operation exact (all float64 values are integer multiples of 2^-1074
   below 2^1024, so a degree-k product of differences needs at most
   2099·k bits). The adaptive middle stages of Shewchuk's method are not
   implemented: the fallback is rare (nearly degenerate input) and the
   big path is simple to verify. The filter is skipped below a magnitude
   of 2^-300, where underflow could break its relative bound.
   `Segment.Intersect`, `Segment.Contains`, `Ring.Winding`/`Locate`,
   `ConvexHull` and `Line.Intersect`'s parallel test are decided only
   with these predicates and comparisons.
2. Constructions are rounded and documented per function.
3. Curve approximations take an explicit tolerance. Flattening uses
   Wang's formula (uniform steps; rigorous, slightly more points than
   adaptive subdivision). Arc flattening uses the chord sagitta of the
   larger radius, which bounds the ellipse error because the ellipse is
   an affine image of a circle. Arc-to-cubic uses the standard
   4/3·tan(δ/4) handles with Goldapp's error bound.

## Limits

Functions that are more than linear take `Limits` (MaxVertices,
MaxWork). Curve flattening is capped at `DefaultMaxFlattenSegments` per
curve, arc length at 4096 subdivisions, cubic nearest-point search at
65536 subdivisions. Non-finite input never panics: limited functions
return `ErrNonFinite`, the rest return NaN, empty or documented zero
results. The sketch's `ErrRange`, `MaxIntersections` and
`InputError.Input` came back with stage 2; `ErrUnsupported` did not,
because nothing needs it.

## R-tree

`RTree[T]` stores values with boxes. In-memory node size 16, minimum 6;
R*-tree split (axis by least margin sum, cut by least overlap then
area); choose-subtree by least enlargement then area; no forced
reinsertion. Delete condenses by reinserting the leaf entries of
under-full nodes (Guttman). `NewRTree` bulk loads with Sort-Tile-
Recursive. Queries are iterators (`iter.Seq2[Rect, T]`): `Search`
(overlap, closed boxes, so point queries work on degenerate boxes),
`Nearest` (best-first by box distance, any k, stop early) and `All`.
Boxes that are empty or not finite are refused, so the tree's arithmetic
never sees NaN or Inf. Values need not be comparable: `Delete` takes the
exact box and a match function.

## Stage 2: booleans, offsets, Minkowski sums, Validate (0.3, issue #25)

Built from the design note `design-25-geom-stage2.md` (approved). What
follows records the choices, and where the code differs from the note.

### Engine (snap.go, arrange.go, wind.go, assemble.go, bool.go)

- **Grid.** Every input is rounded to a power-of-two grid g, by default
  the smallest with (largest |coordinate|)/g ≤ 2^50. Grid integers are
  stored as float64.
- **Grid predicates (differs from note §3.2).** The note planned to
  decide orientations on grid points with `Orient2D`. The code uses
  `orientG` instead: differences of grid integers fit in int64, and
  `mulCmp` compares two 128-bit products with `math/bits.Mul64`. It is
  exact, has no filter to get wrong, and never needs `math/big`. It
  works the same on 386 (bits.Mul64 is portable).
- **Hot pixels.** The rounded crossing of two grid segments is
  estimated in float64 with an error bound and recomputed with
  `math/big.Int` when it is within the bound of a pixel edge
  (`crossPixel`). Each segment is routed through every hot pixel it
  passes (exact half-open test `hitsPixel`), in order of the pixel
  centres' projection on the segment, which is valid because the pixels
  are grid-aligned squares. A last pass splits fragments at hot centres
  on their interior, and equal fragments merge by summing their winding
  deltas. Crossings and touches each count against `MaxIntersections`.
- **Error bound.** Rounding an input vertex moves it at most Grid·√2/2,
  and routing an edge through the hot pixels it passes moves it at most
  that again, so a boolean is within √2·Grid of the exact answer
  (`TestBooleanBound` measures it).
- **Work and memory.** `searchAlong` skips parts of the R-trees that are
  far from the line of the segment, so a long diagonal segment does not
  look at every hot pixel in its bounding box. Steps are weighted by
  time: a crossing counts 32, an R-tree node and an exact test 2, an orientation that needs `math/big` 64,
  and 32 entries moved in a sweep's status 1. `DefaultMaxIntersections`
  is 2^20 (the note said 2^22): 2^22 crossings took about 1 GB. The
  slowest hostile inputs tried (a random ring that crosses itself 2^20
  times, bundles of nearly parallel segments) take 1 to 5 s and up to
  about 600 MB on a 2.3 GHz Xeon.
- **Winding** by a sweep over the snapped graph with a sorted slice as
  the status, as the note says.
- **Assembly (differs from note §3.6 in one step).** Rings are walked
  with the sharpest left turn and split at repeated vertices, so every
  ring is simple; collinear vertices are dropped; rings start at their
  lowest-then-leftmost vertex. Holes are put in the innermost
  containing outer ring with an R-tree of outer rings and an exact
  ring-in-ring test, not with the sweep's "edge below" record: it keeps
  the sweep simple and costs one R-tree query per hole.
- **RingSet of a MultiPolygon (differs from the note).** The note read
  a MultiPolygon under NonZero. `MultiPolygon.RingSet` uses Positive
  and turns each outer ring counter-clockwise and each hole clockwise,
  using the exact sign of its area (`areaSign`: a float sum with an
  error bound, exact `big.Float` sum when in doubt). A ring that turns
  the wrong way would otherwise flip a hole into an outer. The winding
  numbers of all rings add up, so an invalid polygon can cancel area of
  another one in the same input; the docs ask for polygons that are each
  valid by themselves, and for `Clean` on each one that is not.
- **Determinism.** Every product in a construction is wrapped in
  `float64()`, which stops Go from fusing it into a multiply-add.
  Offsets use no trigonometry: arc points come from bisection with
  `math.Sqrt`, which is correctly rounded everywhere. `TestOutputHash`
  hashes a fixed corpus of booleans, offsets and Minkowski sums; the
  recorded value matches on linux/amd64 and GOARCH=386.
- **FMA and stage 1.** The slice 1 reviewer checked the stage 1
  question from the note: `crossDiff`'s filter (det := l − r on two
  rounded products) stays within Shewchuk's bound if a platform fuses
  one product into the subtraction. Fusing removes one rounding, so its
  error is a special case of the bound; the range guards still hold;
  the same holds for `InCircle`. No change was needed.

### Offsets (offset.go)

- Clipper2's method: offset each edge, join convex corners, route
  concave corners through the vertex, union the raw rings under
  Positive. MiterLimit defaults to 2 (Clipper2's value, a lead
  ruling), counts in multiples of |delta| (gfx's meaning), and is
  capped at 1000 so a corner that turns straight back always gets a
  square cut.
- **Differs from Clipper2:** a concave corner that nearly reverses
  (cos ≤ −0.999) also goes through the vertex. Clipper2 joins it to
  limit integer rounding; here the engine is exact, and a join on that
  side adds area (FuzzOffset found a thin triangle that a shrink left
  non-empty).
- **Differs from the note:** round joins bisect the arc until the
  sagitta is within Tolerance (at most twice the points the note's
  step formula gives) instead of using `acos`, for determinism.
- Tolerance is never below the estimated union grid, estimated from
  the farthest raw point (MiterLimit·|delta| for miters, √2·|delta|
  otherwise).

### Minkowski sums (minkowski.go)

- A ⊕ B is the union of the edge-pair parallelograms with A moved to
  one vertex of each ring of B and B to one vertex of each ring of A,
  under Positive. Each parallelogram is turned counter-clockwise by the
  exact sign of the edges' cross product; parallel pairs are dropped.
- Both inputs are first cleaned on a grid chosen for 2·(max|A| + max|B|),
  so every vertex sum is exact and every piece is exactly a
  parallelogram. Parts of an input thinner than about Grid vanish in
  that cleaning; apart from that the result is within 4·Grid of the
  exact sum (√2·Grid for each cleaned input, Grid·√2/2 for the union,
  whose vertices are already on the grid: 3.54·Grid). `MinkowskiSum(a, −b)` is Clipper2's "Minkowski
  difference", a dilation; erosion needs the complement (documented on
  MinkowskiSum).
- Two convex polygons without holes merge their edges by angle (n + m
  vertices). The raw vertex count (4·n·m for the general path) is
  checked against MaxVertices before any piece is built.
- `MinkowskiSweep` is shape ⊕ path: parallelograms of shape edges and
  path segments, plus the shape at the first path point. It fills the
  ends that Clipper2's open-path sum can leave empty.

### Validate (validate.go, sweep.go)

A sweep over the vertices finds proper crossings (Shamos–Hoey). At
each point where rings touch, the half-edges are sorted by angle and
checked for bracket nesting: interleaving means the rings cross there.
A union-find over rings and touch points finds a disconnected
interior. Hole containment and polygon overlap use an R-tree of edges
and exact point location. O((n + k) log n) comparisons plus O(n·a)
slice moves, a the edges across a vertical line.

`crossFast` decides an orientation in float64 when Shewchuk's filter
can, and also when the four coordinate differences are exact (points on
a common grid): then the rounded products compare as the exact ones do,
and their FMA errors break a tie. Only the rest goes to `math/big`,
which the validator charges 64 steps for, so `MaxWork` bounds the time
for coordinates of any size. The filter's lower limit is 2^-900 instead
of stage 1's 2^-300, which `InCircle` keeps because its products have
four factors.

### Tests and conformance

- Exact oracles: booleans by `LocateRings` on samples, offsets by exact
  distances (bounds for non-round joins), Minkowski sums by an exact
  overlap test of A and p − B, Validate by a brute-force validator.
- Clipper2 1.5.4 vectors in `testdata/clipper2` (generator in
  `testdata/clipper2/gen`, never built by `go test`), compared by area
  and point samples. A twisted Clipper2 sweep pattern is compared as
  its NonZero region, since Clipper2 sweeps every edge.
- Fuzz targets FuzzValidate, FuzzBoolean, FuzzOffset and FuzzMinkowski
  check validity of every output and sample against the oracles.

### Benchmarks (linux/amd64, 4 cores, Go 1.26)

| Benchmark | Input | Time |
|---|---|---|
| BenchmarkValidate100k | star ring of 100 000 vertices | about 110 ms |
| BenchmarkUnion10k | union of spiky stars, 10 000 vertices | about 330–370 ms |
| BenchmarkMinkowskiSum | 100-point star ⊕ 20-point star | about 47 ms |

### Cubic–cubic intersection (bezclip.go)

`CubicBez.IntersectCubic` uses fat-line Bézier clipping (Sederberg and
Nishita) with the conservative strip (all control points, plus tol),
splits the larger piece when a step clips less than 20 percent, and
stops when both pieces are straight within tol/4. The meeting point of
the two chords is refined on each curve, then by Newton steps on
c(t) − d(u) = 0. Differences from the note:

- Overlap of curved curves: a shared piece is part of one curve traced
  by the other, so it ends at an end point of c or d. The end points
  within tol of the other curve are paired along c, and a pair counts
  when 33 points between lie within tol/2 of the other curve, their
  parameters on it run one way, and the piece has length (a closed
  curve's ends are one point). Adjacent pieces join. A piece also counts
  when points at equal fractions of both parameter ranges lie within
  tol/2: two cubics that trace one curve always run at an even rate, and
  near a cusp the nearest point can be on the wrong side of it.
- Overlap of straight curves (both within a band of width tol along
  the control points' principal axis, from the exact range of each
  curve's normal offset): each curve splits where it turns back (the
  derivative of its position along the line changes sign) into runs
  that go
  one way along the line (a straight cubic can double back); each pair
  of runs shares the part of the line both cover, and the ends of
  every such part are the hits. So overlap results can hold more than
  9 hits.
- Touches: a touch within tol/2 is always reported (the chords' meeting
  point is refined by alternating nearest points, then Newton), one
  within tol may be.
- The four end points are tested against the other curve first, so
  curves joined at an end always meet there.
- Curves that nearly coincide over a stretch use up the search's step
  bound there (contact of high order, found by the fuzzer; a control
  point moved by 1e-6, found in review). The search then runs again on
  every pair of 1/16 of each curve with a bound per pair, so that other
  crossings are found, and a walk of 256 steps along each curve finds
  the crossings inside the stretch by the change of side. On 5435
  crossings of nearly equal random curves, found by a walk of 3000 steps
  and confirmed by Newton, this missed none; it can still miss two
  crossings within one step, or one next to a cusp.
- Two hits are one when the Fréchet distance of the stretches between
  them is at most 2·tol: two points can move along the curves from one to
  the other, never back, within 2·tol of each other. `walkWithin` decides
  it for polylines (Alt and Godau's free-space test), with a known
  error (from the control points), refined until the error does not
  matter; past 1024 segments the hits stay two. Three tests run first and
  decide nearly equal curves, which lie closer together than to any short
  polyline: `apart` by nearest points, and `even` and `together`, which look
  for a walk at even speeds or by splitting both stretches at matching
  points until their control points match. Nearest points alone would
  join two crossings around a loop that the curves follow in opposite
  directions. Each new hit is compared with a few before it,
  since hits on different branches come mixed; when more than 9 remain,
  those closest in parameters merge first.
- The tol floor is 1e-12 of the size and also 2^-48 of the largest
  coordinate: below that, rounding of the coordinates decides.
- Work: at most 2^12 piece pairs and 64 raw hits for the whole curves,
  then 2^9 and 16 for each pair of 1/16, about 0.2 s in the worst case
  seen. The nearest-point refinement inside the loop is a bounded
  golden-section search, not `Nearest`, whose 2^16-step bound was too
  slow there.

## Not built yet (later stages)

- Stage 3: triangulation (checked against earcut's fixtures).
- Clipping open polylines by a region, curve booleans, a fast
  rectangle clip (see the stage 2 note's non-goals).
- Conformance against Shewchuk's predicates.c on recorded vectors.
