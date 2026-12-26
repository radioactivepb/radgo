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
// stubs thinning leaves at corners and blobs. Last, it refits each arc
// to the ink of its stroke, and carries each free end of a line or arc
// out to the edge of its ink, where thinning stops short. For a stroke
// drawn with butt ends that is the drawn end; for round caps the traced
// end lands half a stroke (Result.StrokeWidth/2) past the drawn end
// point, so subtract that along the shape to recover it.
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
// then are left as they are, which is a quality gap, not an error.
// Checking which shape ends touch other shapes goes through a grid, so
// it is linear for ordinary drawings; a shape whose bounding box covers
// more than 4096 cells (cells at least 16 px wide: long diagonals, large
// circles) is checked against every end. Trace
// takes no context and cannot be cancelled; near the default shape
// limit (a 5160×5280 sheet of 9,996 arcs, 2,499 pairs of them joining
// into circles) it took about 1.5 s when measured (December 2026).
// A negative MaxPixels or MaxShapes removes that limit, for trusted
// input only (see Options).
//
// # Status
//
// Experimental: EXPERIMENTAL, WORK IN PROGRESS. Tuned on photos and
// scans of electrical schematics. Dashed lines come out as separate
// dashes, and freehand curves that are not circular become chains of
// short lines. Known issues: small thick arcs (a quarter turn of radius
// 9 px or less, 3 px wide) come out as one line, or nothing at radius 5;
// arcs 1 px wide that turn less than a quarter turn may come out as one
// line, or with the radius several pixels off; 1 px strokes in a drawing
// of mostly wider ones (a stroke width, measured or Options.StrokeWidth,
// of 1.5 px or more) are lost with no error where they are shorter than 7
// px or 2.5 stroke widths and do not join wider ink at both ends, where
// they bend, have an end in the open and are shorter than four times that
// along the stroke (small digits and letters), and, but for the longest,
// where they come to more than a quarter of Options.MaxShapes, as the
// filter that removes 1 px hairs and salt from wide strokes removes them
// too (setting Options.StrokeWidth below 1.5 keeps them, but also turns
// that hair and salt filtering off); corners of a rectangle drawn as one
// closed loop come out cut by a short diagonal; and Line shapes carry
// Center {-0.5, -0.5} instead of a zero Center (only P0 and P1 mean
// anything for a Line).
//
// Accuracy on clean binary ink (accuracy_test.go): the measured stroke
// width is within 0.5 px of the drawn width for lines at any angle;
// free line ends are within half a stroke of the drawn ends; an isolated
// arc of radius 25 to 100 px, 3 or 4 px wide, comes out as one arc with
// the radius within half a stroke and the centre within a stroke.
// Strokes 1 px wide (onepx_test.go): a line at any angle comes out as
// one line with its ends within 2.5 px; an arc of radius 25 to 100 px
// turning a quarter turn or more comes out as one arc with the radius
// within 1 px; crossings leave no dot. The other tests cover a single
// circle, limits, SubImages and hostile input.
package vectorize
