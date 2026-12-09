package geom

// ConvexHull returns the convex hull of pts as a counter-clockwise ring
// starting at the lowest (then leftmost) point, without collinear points
// on its edges. Fewer than three distinct non-collinear points give the
// distinct extreme points (0, 1 or 2 of them). Non-finite points are
// skipped. It uses Andrew's monotone chain with the exact [Orient]
// predicate, so the result is the exact hull of the input; O(n log n)
// time, O(n) extra memory. It does not keep or modify pts.
//
// Not implemented yet: it panics with "geom: unimplemented".
func ConvexHull(pts []Point) Ring { panic(unimplemented) }

// SimplifyOptions configures [SimplifyDP] and [SimplifyVW]. A nil
// *SimplifyOptions means all defaults.
type SimplifyOptions struct {
	// Closed treats the input as a ring: the closing segment is
	// simplified too and the result is a ring of at least 3 points (or
	// the input unchanged if it has fewer). When false the first and last
	// points are always kept.
	Closed bool

	// Limits bounds the work on untrusted input: MaxVertices and MaxWork
	// (distance evaluations) apply.
	Limits
}

// SimplifyDP returns pts simplified by the Douglas–Peucker algorithm:
// points are dropped while every dropped point stays within tol (in
// coordinate units) of the simplified chain. Kept points are input points,
// unchanged and in order. The result is a new slice; pts is not modified.
//
// It is O(n log n) on typical input and O(n²) in the worst case, which
// MaxWork bounds. It does not prevent the result from crossing itself;
// see DESIGN.md.
//
// Errors: [ErrNonFinite] (in an [*InputError]) for a non-finite point or
// tol, [ErrInvalid] for a negative tol, [ErrTooLarge] over the limits.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func SimplifyDP(pts []Point, tol float64, opt *SimplifyOptions) ([]Point, error) {
	return nil, errUnimplemented
}

// SimplifyVW returns pts simplified by the Visvalingam–Whyatt algorithm:
// the point forming the smallest triangle with its neighbours is dropped
// repeatedly, while that triangle's area is below minArea (in coordinate
// units squared). Kept points are input points in order. O(n log n) with
// a heap.
//
// Errors are as for [SimplifyDP].
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func SimplifyVW(pts []Point, minArea float64, opt *SimplifyOptions) ([]Point, error) {
	return nil, errUnimplemented
}
