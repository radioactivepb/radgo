// Package colorglyph draws the colour glyphs of a font (emoji, colour
// icons) onto a gfx canvas.
//
// font/color reads the colour tables and reports a glyph's paint; this
// package paints it. COLR versions 0 and 1 are painted with gfx paths,
// gradients and layers, so they stay sharp at any size and under any
// transform; sbix and CBDT bitmaps are decoded from PNG and scaled.
// RadUI's text and image/svg draw their emoji with it.
//
//	sf, err := sfnt.Parse(data)
//	if err != nil {
//		return err
//	}
//	f := colorglyph.New(sf)
//	id := sf.GlyphIndex('😀')
//	if !f.Draw(s, id, 32, x, baseline, gfx.RGB(0, 0, 0), nil) {
//		// not a colour glyph: fill its outline
//	}
//
// Which glyphs to draw is up to the caller: shape text with font/shape,
// as an emoji can be several characters.
//
// SVG-in-OpenType glyphs (the SVG table) are not colour glyphs here.
//
// # Limits
//
// Fonts are untrusted. Painting one glyph is bounded in work, memory and
// outline segments (see [Font.Draw]), and [Options] bounds the work of
// many glyphs together.
//
// # Status
//
// Experimental: new in 0.4, moved here from radui/text.
package colorglyph
