// Package cleanup turns raw vector geometry, such as the paths of a PDF
// drawing, into clean CAD geometry, so that one line drawn in the source
// becomes one entity: it recognises arcs and circles in flattened
// polylines and Bézier curves, merges collinear, overlapping and duplicate
// segments and touching arcs, joins connected pieces into chains for
// polylines, and merges polygons that tile a region into its outline.
//
// The unit is a [Piece]: a line, circular arc or cubic Bézier with a
// cad/drawing style. A typical pass is
//
//	pieces := cleanup.ArcsFromSegments(points, style, nil)
//	lines = cleanup.MergeCollinear(lines, tol)
//	for _, ch := range cleanup.Join(pieces, tol) {
//		ch = cleanup.PurgeCollinear(ch, tol)
//		// emit ch as a polyline
//	}
//
// [FitCircle] and [FitEllipseAxis] are the least-squares fits underneath.
//
// Work is linear in the input apart from documented bounds:
// [ArcOptions.MaxArcSegments] for arc growth, [DefaultMaxUnionEdges] for
// [UnionRings], and at most 64 ends looked at per point in [Join].
//
// # Status
//
// Experimental: the tolerances were tuned on one plotter-style PDF with
// its AutoCAD original as ground truth (circles 101/101, ellipses 31/31,
// line recall and precision 95%) and on PDFs from reportlab, matplotlib
// and LibreOffice; there is no reference implementation to compare with.
//
// The functions keep no state and are safe for concurrent use.
package cleanup
