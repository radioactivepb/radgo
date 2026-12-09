// Package outlinetext recognises text that was drawn as filled glyph
// outlines rather than as text, as PDF plots of CAD drawings often are
// (AutoCAD through a PostScript printer driver, for one), and turns it
// back into characters with their position, size and angle.
//
// It is not OCR on pixels. Every glyph outline of a line of text is
// compared with the same glyph of a known font rendered at the line's em
// size and baseline, using a coverage score that tolerates the
// coordinate quantisation of plot files. Characters made of several
// pieces, touching kerned pairs, rotated and upside-down lines and
// vertical text are handled; runs are split at large gaps and spaces are
// put back.
//
// The templates come from the text's own font when it is given
// ([Options].Regular), else the installed Arial or Helvetica, else the
// bundled Liberation Sans (SIL Open Font License, fonts/OFL.txt), which
// is metric-compatible with Arial. With the bundled font the recogniser
// also tries a footless "1", Liberation stretched to Arial's cap height,
// a re-reading of a line as capitals, and look-alike rules (S rather than
// $, round brackets rather than braces, Q when the shape descends), so
// Arial and Helvetica text reads without the font.
//
//	rz, err := outlinetext.New(nil)
//	runs, err := rz.Recognize(polys)
//	for _, r := range runs {
//		fmt.Println(r.Text(), r.Size, r.Angle)
//	}
//
// Filled shapes that are not text (hatch dots, arrowheads, symbols) are
// mostly rejected before scoring by two font-independent shape facts: a
// template is tried only on a cluster with as many counters (holes) and a
// similar solidity (area over convex hull area), and a convex blob is
// never read as two touching letters. Counters that are not rings of
// their own (an outline joined to its counters by a zero-width bridge, a
// glyph split into pieces that share an edge) are also counted, once the
// edges such input has twice, in opposite directions, cancel. A cluster
// with more than 8,192 edges, or whose edges retrace into more than 64
// loops, keeps the plain ring count instead, so the count stays cheap. See
// [Options].ShapeTol, MaxPairSolidity and NoHoleMatch.
//
// The character set is ASCII letters, digits and punctuation plus
// °±µØΩ²³.
//
// # Untrusted input
//
// Work grows with the number of glyph-sized shapes. Before a template is
// rasterised for a shape, the share of its box each one fills is
// compared, so solid blobs, dots and squares (grids, hatching, filled
// symbols) are tried only against the few solid glyphs: a row of 1,000
// small squares takes milliseconds instead of seconds. A page can still
// hold up to Options.MaxPolys glyph-like shapes, so bound the time with
// RecognizeContext and a deadline.
//
// # Status
//
// Experimental: measured on one plotted wiring diagram against the
// AutoCAD drawing it came from: 218 of 220 labels exact and 98% of words
// with Arial, 96% of words with only the bundled font. Fonts other than
// Arial-like sans serifs (SHX stroke fonts, serif faces) are not
// supported.
package outlinetext
