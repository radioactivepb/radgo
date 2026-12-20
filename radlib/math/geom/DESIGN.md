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
results. The sketch's `ErrRange`, `ErrUnsupported`, `MaxIntersections`
and `InputError.Input` were removed because nothing in this stage uses
them; they come back with stage 2 (adding them is not a break).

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

## Not built yet (later stages)

- Stage 2: polygon boolean operations, offsetting and Minkowski sums
  (snap-rounding to a grid, checked against recorded Clipper2 outputs),
  and `Polygon.Validate` (sweep line).
- Cubic–cubic intersection (`CubicBez.IntersectCubic`, Bézier clipping
  with overlap detection).
- Stage 3: triangulation (checked against earcut's fixtures).
- Conformance against Shewchuk's predicates.c on recorded vectors.
