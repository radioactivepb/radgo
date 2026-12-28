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
// Arial and Helvetica text reads without the font. A line of a few letters
// that the voted weight and variant reads poorly is read with the others
// too. Lettering set wider or narrower than the font, as with a CAD width
// factor, is read at its own width ([Run].Width).
//
// Programs that draw with Python put DejaVu Sans Condensed in place of a
// font they lack, so that is a template font too (bundled, see
// fonts/DejaVu-LICENSE.txt). It takes a line only where it explains clearly
// more of it than the text's font does.
//
//	rz, err := outlinetext.New(nil)
//	runs, err := rz.Recognize(polys)
//	for _, r := range runs {
//		fmt.Println(r.Text(), r.Size, r.Angle)
//	}
//
// Printer drivers may cut every letter into many small polygons, each
// rounded to its own coordinate grid, so that no piece has the letter's
// counter as a ring and the edges they share differ. The shape of a letter
// in several polygons is therefore taken from a fine raster of its pieces
// together, with hairlines up to Options.TouchEps closed (assemble.go).
//
// Some programs write every ring as a polygon of its own. A polygon inside
// another one of the same Key without touching it cuts a hole in it, one
// inside that hole is ink again, and so on. A hole is cut in every copy of
// an outline drawn twice for bold, but a counter that is itself drawn
// twice, or one in an island that touches the edge of the hole around it,
// may be filled.
//
// Filled shapes that are not text (hatch dots, arrowheads, symbols) are
// mostly rejected before scoring by two font-independent shape facts: a
// template is tried only on a cluster with as many counters (holes) and a
// similar solidity (area over convex hull area), and a convex blob is
// never read as two touching letters. In a single polygon, a counter
// joined to the outline by a zero-width bridge is also counted, once the
// edges such input has twice, in opposite directions, cancel. See
// [Options].ShapeTol, MaxPairSolidity and NoHoleMatch.
//
// Recognised words are also put right from what stands around them: a bar is
// an I or an l by the letters beside it, a percent sign of another font is
// one after a number, an underscore belongs to its word and a rule under it
// does not, and the dot of an i or an accent belongs to its letter.
//
// Doubtful lettering stays out: a word with a sign against it that was not
// read (a footnote mark, an asterisk), words of which a good part does not read,
// and lettering wider or narrower than the template font with letters that
// do not read (a logo), give no run at all, and a ring that is a circle
// inside and out is a symbol, not an "O", unless the template font's own
// "O" is a circle.
//
// So does lettering in another typeface. Its letters often fit a template,
// but not always the right one ("S" as "5"), so the typeface is judged over
// all letters of a size, or of the page: by how wide each kind of letter is
// and how far apart they stand, against the template font (typeface.go).
// A line of eight letters or more that is clearly in the template font reads
// whatever stands beside it, and one that is clearly not stays out from four
// letters on. What is too little to tell stays as read. Lettering of the
// template font set narrow or wide is judged at that width, when its longer
// lines read well at it. A word with a letter that is not in the character
// set, such as an "å", stays out too, and the words beside it read.
//
// The character set is ASCII letters, digits and punctuation, °±µØΔΩ²³,
// Ç and ç, and the vowels and Ñ with a grave, acute, circumflex, tilde or
// diaeresis as Western European languages have them (font.go lists them).
//
// # Untrusted input
//
// Work grows with the number of glyph-sized shapes. Before a template is
// rasterised for a shape, the share of its box each one fills is compared,
// so solid blobs, dots and squares (grids, hatching, filled symbols) are
// tried only against the few solid glyphs: a row of 1,000 small squares
// takes milliseconds instead of seconds. A page can still hold up to
// Options.MaxPolys glyph-like shapes, so bound the time with
// RecognizeContext and a deadline. Comparing the outlines of polygons
// whose boxes touch has a work limit, but shapes made to be slow can still
// take many seconds (20,000 squares one inside the other took about 7 on
// one machine, more on a busy one), so do not rely on it in place of a
// deadline. Past it, and for two polygons with very many edges side by
// side, polygons whose boxes touch are joined without a look at their
// outlines, and one whose box is inside another's makes the whole shape
// even-odd: a counter that is a polygon of its own is still a hole, but
// shapes that only lean over each other are not told apart. A deadline
// that passes during that work stops it within some hundredths of a
// second, plus the time to go over one pair of polygons. Polygons too large
// for text ([Options].MaxCapH) are not compared with each other, and more
// than some thousand million pairs side by side give [ErrTooLarge].
//
// # Status
//
// Experimental: the tests read labels drawn in the bundled Liberation Sans,
// whole and cut into pieces as a printer driver does; an optional one reads
// 40 labels in other fonts, and gets 36 of them exactly right in FreeSans
// and FreeSans Bold and 30 in DejaVu Sans. Other fonts than these, Arial,
// Helvetica and DejaVu Sans Condensed (SHX stroke fonts, serif faces) are
// not supported: their lettering is mostly left out, but not all of it, and
// short labels in them may read wrong.
package outlinetext
