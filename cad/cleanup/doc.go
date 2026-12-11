// Package cleanup turns raw vector geometry, such as the paths of a PDF
// drawing, into clean CAD geometry, so that one line drawn in the source
// becomes one entity: it recognises arcs and circles in flattened
// polylines and Bézier curves, merges collinear, overlapping and duplicate
// segments and touching arcs, joins connected pieces into chains for
// polylines, and merges polygons that tile a region into its outline.
//
// Use it between a reader of untidy vector data (a PDF or plotter file
// importer) and a CAD model such as cad/drawing. Do not use it for
// geometry that is already clean, such as entities read from a DXF file
// or built by a program: put those in a [drawing.Drawing] directly. It is
// not a general polygon library either: [UnionRings] only merges rings
// that share edges, and there are no booleans of overlapping polygons, no
// offsetting and no clipping.
//
// # Pieces, units and tolerances
//
// The unit of work is a [Piece]: a line, circular arc or cubic Bézier
// with a [drawing.Style]. Points are [drawing.Point] values in drawing
// units, in a y-up coordinate system (as in PDF and DXF), so a positive
// [Piece.Sweep] is counter-clockwise. Angles are in radians. Every
// tolerance (tol, eps, absTol, [ArcOptions.Tolerance]) is a distance in
// drawing units; deviations given in percent are percent of a radius.
//
// # Quick start
//
// A typical pass merges duplicated and split strokes, then joins what
// touches into chains, each of which becomes a polyline:
//
//	tol := 0.01 // drawing units
//	pieces := []cleanup.Piece{
//		{Kind: cleanup.KindLine, P0: drawing.Point{X: 0, Y: 0}, P1: drawing.Point{X: 60, Y: 0}},
//		{Kind: cleanup.KindLine, P0: drawing.Point{X: 40, Y: 0}, P1: drawing.Point{X: 100, Y: 0}},
//		{Kind: cleanup.KindLine, P0: drawing.Point{X: 100, Y: 0}, P1: drawing.Point{X: 100, Y: 50}},
//	}
//	pieces = cleanup.MergeCollinear(pieces, tol)
//	for _, ch := range cleanup.Join(pieces, tol) {
//		ch = cleanup.PurgeCollinear(ch, tol)
//		fmt.Println("closed:", ch.Closed)
//		for _, p := range ch.Pieces {
//			fmt.Println(p.P0, "->", p.P1) // {0 0} -> {100 0}, then {100 0} -> {100 50}
//		}
//	}
//
// Before that, [ArcsFromSegments] turns a flattened polyline into lines
// and arcs, and [BezierToArc] turns a Bézier that is really a circular arc
// into one; [MergeArcs] then merges arcs that continue each other.
// [MergeNearCollinear] merges lines that continue each other almost
// straight, as the pieces of a line traced from a scan do. Pass
// only lines to [MergeCollinear] and only arcs (or pieces with no radius,
// which it keeps as they are) to [MergeArcs]. [FitCircle] and
// [FitEllipseAxis] are the least-squares fits underneath.
//
// # Inputs, outputs and limits
//
// No function modifies its input slices, and results are new slices that
// the caller owns, with one exception: [PurgeCollinear] returns a chain
// of fewer than two pieces as it is, sharing the input's Pieces slice.
// Pieces that are passed through unchanged are copies of the input
// pieces. NaN, infinite and huge values do not panic or hang: they leave
// a piece unchanged or end a merge, as each function says (a NaN in
// [ArcOptions] is not rejected: see there).
//
// The same input gives the same output within one build of the program;
// amd64 and arm64 builds may differ in the last bits of a float result
// (fused multiply-add).
//
// Work is linear in the input apart from documented bounds:
// [ArcOptions.MaxArcSegments] for arc growth (quadratic when it is
// negative, which means no limit), [DefaultMaxUnionEdges] for
// [UnionRings], at most 64 ends looked at per point (within about 4·tol) in [Join],
// and the grid and run limits of [MergeNearCollinear].
//
// # Status
//
// Experimental: the tolerances were tuned on one plotter-style PDF with
// its AutoCAD original as ground truth (circles 101/101, ellipses 31/31,
// line recall and precision 95%) and on PDFs from reportlab, matplotlib
// and LibreOffice; there is no reference implementation to compare with.
//
// The functions keep no state and are safe for concurrent use, as long as
// no goroutine modifies a slice while a function reads it.
package cleanup
