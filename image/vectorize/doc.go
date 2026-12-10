// Package vectorize turns black-and-white line drawings into geometry:
// straight lines, circular arcs, full circles and filled dots, each one
// a single shape rather than a staircase of short segments.
//
// EXPERIMENTAL, WORK IN PROGRESS: tuned on electrical schematics only, and
// the API may change; see Status below.
//
// Trace thins the ink to one-pixel centre lines, follows them between
// junctions and ends, and fits each run with as few lines and arcs as
// stay within a tolerance of the pixels. Afterwards it straightens
// nearly horizontal and vertical lines, joins collinear pieces that a
// junction or a small gap split, extends line ends onto the lines they
// meet (so corners and T-junctions close exactly), and drops the
// stubs thinning leaves at corners and blobs.
//
//	res, err := vectorize.Trace(ink, nil) // ink: 0 = ink, 255 = paper
//	if err != nil { ... }
//	for _, s := range res.Shapes {
//		switch s.Kind {
//		case vectorize.Line:   // s.P0, s.P1
//		case vectorize.Arc:    // s.Center, s.Radius, s.Start, s.End
//		case vectorize.Circle: // s.Center, s.Radius
//		}
//	}
//
// Coordinates are in pixels with y down; pixel (x, y) covers the square
// from (x, y) to (x+1, y+1). Angles are in radians measured from +x
// toward +y (clockwise on screen).
//
// Text should be removed from the image first: letters traced as
// geometry make many small shapes.
//
// # Limits
//
// Trace refuses images over Options.MaxPixels, and images that trace to
// more than Options.MaxShapes shapes (DefaultMaxShapes), with
// ErrTooLarge: cleanup compares shapes pairwise, so noise, halftones and
// photos would otherwise take minutes. Joining arcs and lines repeats
// until nothing changes, so it also stops after 4·MaxShapes² pairwise
// comparisons (enough for about eight full passes); shapes not joined by
// then are left as they are, which is a quality gap, not an error. Trace
// takes no context and cannot be cancelled; near the default shape
// limit (a 5160×5280 sheet of 9,996 arcs, 2,499 pairs of them joining
// into circles) it took about 1.5 s when measured (December 2026).
//
// # Status
//
// Experimental: EXPERIMENTAL, WORK IN PROGRESS. Tuned on photos and scans
// of electrical schematics. Dashed lines come out as separate dashes, and
// freehand curves that are not circular become chains of short lines.
// Known issues: arcs drawn 1 px wide trace to no shapes at all; small
// thick arcs (radius 11 px or less, 3 px wide) come out as short lines,
// sometimes with spur fragments; and Line shapes carry Center
// {-0.5, -0.5} instead of a zero Center (only P0 and P1 mean anything
// for a Line).
// Its tests check shapes only for a single line and a single circle;
// the rest cover limits, SubImages and hostile input.
package vectorize
