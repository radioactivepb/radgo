// Package pdfglyph lets radui/gfx/pdfcanvas draw glyphs as outlines that
// package doc/pdf writes once each, which is not exported API of doc/pdf.
// Package pdf fills Draw when it is initialised; nothing else may set it.
package pdfglyph

import "git.radon.win/radon/radgo/radlib/font/sfnt"

// Glyph is a glyph to draw, with its pen at (X, Y) on the baseline in
// page coordinates.
type Glyph struct {
	ID   sfnt.GlyphID
	X, Y float64
}

// Draw fills the outlines of glyphs of sf, at an em of size points, with
// the fill colour of canvas, a *pdf.Canvas. The result is what filling
// each outline as a path of its own with the nonzero rule gives, but the
// file holds each outline once, as a form XObject, however often it is
// drawn. A variation instance is a font of its own.
var Draw func(canvas any, sf *sfnt.Font, size float64, glyphs []Glyph)
