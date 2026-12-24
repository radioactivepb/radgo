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
  (`crossPixel`). Each segment that moves (see below) is routed through
  every hot pixel it passes (exact half-open test `hitsPixel`), in order of the pixel
  centres' projection on the segment, which is valid because the pixels
  are grid-aligned squares. A last pass splits fragments at hot centres
  on their interior, and equal fragments merge by summing their winding
  deltas. Crossings and touches each count against `MaxIntersections`.
- **Only what has to move moves.** Plain snap rounding pulls a segment
  to the centre of every hot pixel it passes, also when nothing needs
  rounding there. With a grid as coarse as the data that changed valid
  whole-number input: the edge (3,0)–(2,1) passes the pixel of (3,1) at
  its corner, so a triangle of these points vanished. The engine moves a
  segment only if it misses the centre of a pixel where one of its own
  crossings lies, or of a pixel that another moving segment, which also
  misses the centre, is pulled to (`hotHits.moving` follows these from
  segment to segment). All others stay exactly as they are and are only
  split at the hot centres on them.
  This makes no new crossings. Take a segment t that moves and one, u,
  that does not, and shrink the hot pixels to their centres. A bend of t
  starts in a pixel c and moves straight to its centre. If u passes
  through c, then u goes through the centre (else it would move too), or
  t does and its bend is at rest there; either way the bend stays on its
  side of u until it lands on the centre. If u does not pass through c,
  the bend does not reach u at all. An end of u is the centre of a hot
  pixel; if t passes through it, the bend there goes to that end, and if
  not, t's pieces reach that end at the last moment or never, as in the
  usual proof (every point moves at most half a step in x and in y). So
  the two meet only at hot centres, where both are split. Two moving
  segments are the usual case, and two that stay cross only at a grid
  point, which is a hot centre on both. `checkArrangement` tests this by
  brute force, and `windFrags` refuses an arrangement that is not planar.
- **Finding crossings.** `segIndex` is a binary tree over the segments.
  Each node has a box and also the strip its segments fill along their
  main direction, because the boxes of parallel diagonal lines all
  overlap. Cuts go across the axis (x, y, along or across the main
  direction) where the middles are spread most for the segments' width.
  So a hatch costs the same at every angle. Long parallel lines of
  random lengths at random places are the worst case seen without
  crossings: 32 000 of them pass the default limits, 100 000 do not.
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
- **Winding** by a sweep over the snapped graph with a sorted list
  as the status, in blocks of at most 512 entries (`sweepList`), so that
  a comb, where one sweep line crosses half of the edges, does not cost
  n² moves.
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
interior. The edge just below each ring's first vertex gives the ring
around it, which settles hole containment and polygon overlap for valid
input. Only when that finds a problem do an R-tree of edges and exact
point location find which one to report. O((n + k) log n) comparisons.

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

### Cubic–cubic intersection

Built for 0.3 (fat-line clipping, in the history up to the merge of
v0.3-25-geom2) and taken out before release: on nearly equal curves and
near cusps it could miss a crossing or report one twice. It was built again
for 0.6 in another way; see "Cubic–cubic intersection" below.

## Stage 3: triangulation (0.4, issue #89)

`Polygon.Triangulate` (triangulate.go) validates the polygon, then sweeps
it once more and cuts off triangles on the way (Hertel and Mehlhorn 1983).
It uses `Orient` and comparisons only and makes no points, so the result is
exact and the same on every platform. There is no second structure, such
as a graph of monotone pieces, to keep consistent.

Points are ordered by x, then y (`lexLess`); "left" and "less" mean that
order. A *space* is where the inside of the polygon lies between two edges
that are neighbours on the sweep line. The part of a space that has no
triangles yet is bounded on the left by a chain of vertices c₀ … cₖ, from
the last vertex met on the lower edge to the last one on the upper edge.
Three things hold for every space between two steps:

1. No vertex lies between the chain and the sweep line.
2. From c₀ to cₖ the chain turns left or goes straight at each inner
   vertex.
3. The vertices grow up to cₘ, the last one met, and get less after it.

At a vertex p, each space that p ends or lies in gets the triangles
between p and the chain edges it sees, going down and up from cₘ and
stopping on each side at the first edge that p is not strictly right of.

- *p sees cₘ.* Both edges of the space reach from cₘ to p, both points are
  between them, and by 1 nothing else is there.
- *The triangles are in the uncovered part and do not overlap.* The chain
  is convex (2) with p outside, so the edges that p sees are next to each
  other, and by 1 nothing lies between them and p.
- *The new chains keep 1 to 3.* Where the walk stops, the edge is not
  seen, which says that the chain turns left or goes straight there on its
  way to p. If p joins two spaces, both neighbours of p on the new chain
  are less than p and the uncovered part is on its right, so the chain
  turns left at p.
- *If p is the end of the upper edge, the walk up reaches cₖ* (and the
  same for the lower edge and c₀). Say it stopped at cᵢ before cₖ. Then p,
  and by 2 the rest of the chain, lie on or below the line from cᵢ₊₁
  through cᵢ, so the upper edge, which holds cₖ and p, passes cᵢ on or
  below it (by 3, cₖ < cᵢ < p). But cᵢ is inside the space, below that
  edge, and not on it, since cₖ is the last vertex on it. So a space whose
  two edges both end at p is filled completely.

A chain is only walked from cₘ outwards, so it is two linked lists that
start at one node, and a node never changes. Every step takes constant time
and one or two orientations more than it makes triangles.

- **Vertices on a side.** A vertex of one ring on an edge of another, and a
  vertex in the middle of a straight side, are events like all others and
  go into the chains. So the mesh is a proper one, without T-junctions.
- **Result.** Indices into the vertices in ring order, so callers can look
  up their own data and weld meshes. Coinciding vertices use the lowest
  index. Only `Polygon` has the method; for a `MultiPolygon`, call it for
  each polygon.
- **No Delaunay option.** Flipping edges to get better shapes would need an
  edge table and `InCircle`, about as much code again, and filling and
  flat mesh faces do not need it.
- **Cost.** A ring of 2^20 vertices takes about a fifth of the default
  `MaxWork`, the validity check included. `BenchmarkTriangulate100k` (star
  ring of 100 000 vertices) takes about 150 ms, of which Validate 90 ms.
- **Tests.** `checkCover` proves each result right: all triangles turn
  counter-clockwise, and when each edge is cancelled against its
  reverse, the polygon's boundary is left, no more and no less. So each
  point inside is in one triangle and each point outside in none.
  `checkBrute` checks independently: exact areas with `big.Rat`, every pair
  of triangles for overlap, and samples against `Polygon.Locate`. Input:
  polygons from random grid cells and half cells with holes that touch
  each other and the outer ring, extra points on the sides, booleans of
  random shapes, and exact maps up to the ends of the float64 range. The
  same runs in `FuzzTriangulate`. earcut's fixtures are not used: many of
  them are not valid polygons, and a recorded deviation says less than an
  exact check.

## Cubic–cubic intersection (0.6, issue #87)

`CubicBez.IntersectCubic` (cubicx.go, intpoly.go) solves c(t) = d(u) in
exact arithmetic on the float64 control points. The version before it, fat-
line clipping, decided everything with a tolerance: when to stop, which
hits are one, where curves "nearly coincide". On nearly equal curves these
decisions got in each other's way, and six rounds of special cases did not
end that. Now there is nothing to decide with a tolerance. The hits are the
real roots of one polynomial in one variable, and roots of a polynomial can
be separated with proof.

### The steps

1. *Whole numbers.* The coordinates times one power of two
   (`exactCubics`).
2. *One equation.* Points E = P − d₀ lie on the curve d when F(E) = 0, and
   d passes them at u = −n/m, where n and m are linear in E and F is cubic
   (`implicit` has the formulas and why they hold). F is the resultant of
   d's two coordinate equations. The way back to u comes from the lines
   through d's double point: each one meets d in one more point. (Taken
   from the resultant's matrix it would have a higher degree and say
   nothing about the double point.) F, n and m along c are polynomials in
   t of degree at most 9, 3 and 3.
3. *Roots.* F is made squarefree with an exact greatest common divisor (a
   test modulo a prime proves in the usual case that there is nothing to
   do). Then [0, 1] is halved until Descartes' rule of signs on the
   Bernstein coefficients leaves none or exactly one root in each part.
   For a squarefree polynomial that always ends (Vincent's theorem). When
   a half keeps all sign changes, Newton steps guess where the roots are,
   and the next intervals are 2^4, 2^8, 2^16 … times smaller as long as
   the guesses are good. The rule of signs proves each guess: the sign
   changes of the parts never add up to more than those of the whole, so
   if the small intervals have them all, there is no root elsewhere. So
   roots 2^-500 apart take tens of steps and not 500.
4. *Back to u.* At a root t, 0 ≤ −n/m ≤ 1 is decided by the exact signs of
   m, n and m + n at t. A sign is known when all Bernstein coefficients on
   t's interval have it. When the interval gets small and they still
   differ, a common divisor with F tells whether the value is zero.
5. *Rounding.* Only now t's interval is made small enough (`refine`) for a
   T and U within 2^-53.

### Where F does not tell it all

- *F and m are both zero at t*: then n is, too, and c(t) is d's double
  point. These t are the roots of gcd(m, n). Each gives a hit for each of
  d's parameters at the double point, the roots of a quadratic, and they
  are divided out of F before step 4. So a crossing at a loop's double
  point or at a cusp is a case of its own, not a limit of others.
- *F is zero everywhere*: c lies on the same cubic as d. Then −n/m is a
  linear function αt + β, and the shared piece is where t and αt + β are
  both in [0, 1]. Without a shared piece, the two parts of a loop can
  still cross at the double point; that pair is added.
- *d is straight*: there is no F. If c is not straight, the two change
  places. If both are, either their lines cross in one point, and each
  curve's parameters there are roots of a cubic; or they are on one line,
  and the ranges they cover are compared. The end of a range can be where
  the curve turns back, p + s√q with rational p and s. `surd` compares
  such numbers exactly.
- *A curve is one point*: the other curve's parameters there are the common
  roots of two cubics.

### What this does to the old failures

- *Two hits for one.* A hit is a root in an interval of its own, and no
  two intervals overlap. There is no merging.
- *Two crossings missed because they are close, or one beside a cusp.*
  Step 3 goes on until the roots are apart, whether by 1/256 or 2^-200.
  F knows no cusps on c; d's cusp is the double point.
- *Slow on nearly equal curves.* The work depends on how close the roots
  are, and only weakly, not on how long the curves run together. See Cost.

`TestIntersectCubicOldFailures` and `TestIntersectCubicKnownRoots` have
pairs that the old code gets wrong.

### What is guaranteed, and what not

Guaranteed, for finite control points whose coordinates that are not zero
are within a factor of 2^200 of each other: with overlap false, hits and
the solutions correspond one to one; T and U are within 2^-53. overlap is
true for every exact overlap.

Not guaranteed, or not offered:

- *Coordinates further apart than that* can be rounded to multiples of
  2^-256 of the largest. The answer is exact for the rounded ones. Without
  a limit, coordinates of 1e-300 beside 1e300 make numbers of 2000 bits
  and some pairs take 0.1 s.
- *Near misses.* There is no tolerance for touches and for ends that
  should lie on the other curve. Rounded input often misses by one unit.
  A tolerance would need a rule for which near points are one, and such a
  rule is what the old version failed on. `IntersectSegment` does accept
  ends that are off by rounding: of 3000 segments that begin at a computed
  point of a cubic it finds all, `IntersectCubic` finds half of the same
  lines as cubics. So the parameter is called overlapTol and not tol, and
  callers who need such ends ask `Nearest` about all four. Crossings need no
  tolerance: two halves from `Split` have the same point at the cut, and a
  curve that crosses there meets at least one of them.
- *Overlaps within overlapTol*, tol for short here (`nearOverlap`). A part made by `Split` or `Sub`
  is rounded, so exactly it almost never overlaps its curve (0 of 650
  random pairs of parts in the test). Callers need to know, so this is the
  one thing with a tolerance. Two cubics trace one curve
  only at even speeds, so a line u = αt + β is fitted to the ends that lie
  within tol of the other curve, and the piece counts when the control
  points of the two sub-curves are within tol of each other, which bounds
  the distance everywhere. So overlap is never wrongly true (up to
  rounding in float64), but it can be missed when the pieces are
  apart by nearly tol: with c moved by 1/1.3 of tol, 9 percent were,
  with 1/1.5 none of 2000. Straight curves at different speeds overlap
  only exactly.
- *The same bits on every platform.* Exact steps are; T and U are rounded
  from them without float64 arithmetic. P and `nearOverlap` use float64
  products that a platform may fuse.

### Cost

linux/amd64 on a 2.1 GHz Xeon, `BenchmarkIntersectCubic`, with the clipping
version on the same kind of pairs for comparison:

| Pairs | Time | Clipping |
|---|---|---|
| random, half of them do not meet | 0.09 ms | 0.14 ms |
| nearly equal, moved by 1e-6 | 0.15 ms | 7.9 ms |
| two overlapping parts of one curve | 0.14 ms | |
| hulls apart | 0.23 µs | |
| hostile, the slowest found | 22 ms | |

The time is bounded, because the numbers have at most 256 bits at the
start, but the bound that theory gives for how close two roots can be is
far larger than anything seen, so 22 ms is measured and not proven. It is
the result of hill climbing: change a coordinate, keep the change if the
pair gets slower. The slowest one mixes sizes from 1e-203 to 1e76. A search
that began with sizes from 2^-60 to 1 and drifted to 1e-23 to 1e18 ended at
7 ms.

There is no float64 filter in front of the whole numbers, apart from the
test for a line between the hulls. One could speed up the usual case, but it
would be a second implementation of every step with error bounds to get
right.

### Tests

- `meetSearch` finds the solutions in another way: it cuts the (t, u)
  square into boxes, drops those where a bound proves that the curves are
  apart, and accepts a root where Krawczyk's interval test proves that a
  box has exactly one. It cannot decide touches and hits at the very end of
  a curve, and says so. `checkMeet` compares one to one, on random curves,
  on curves moved by 1e-1 to 1e-7, both ways round, and on narrow loops.
- `checkSolutions` proves with 600-bit Newton steps that each hit is a
  solution within 2^-53 and no two are the same.
- Curves c + g·v with chosen roots of g meet c at known parameters, down to
  2^-20 apart, at and beside a cusp, double and triple.
- Curves with a common end or two that differ in one control point are
  compared with `meetSearch` away from the ends.
- Swapping the curves uses another F and must give the same hits.
- `FuzzIntersectCubic` does all this on fuzzed input. The polynomial code
  has its own tests with products of known factors.

## Not built yet (later stages)

- Clipping open polylines by a region, curve booleans, a fast
  rectangle clip (see the stage 2 note's non-goals).
- Conformance against Shewchuk's predicates.c on recorded vectors.
