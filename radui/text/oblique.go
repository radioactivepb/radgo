package text

// Synthetic italic (#267). A family without an italic is drawn with its
// upright outlines leaning to the right, as browsers and Pango do.

// obliqueSlant is how far a synthetic italic leans: the shift to the right
// per unit of height above the baseline, about 11.3 degrees. It is the
// matrix of fontconfig's 90-synthetic.conf, which Pango and so GTK apps
// draw with on Linux, where a family without an italic is most often met
// (GNOME's Cantarell). Chrome (Skia) leans 1/4 and FreeType's
// FT_GlyphSlot_Oblique about 0.21.
const obliqueSlant = 0.2

// SyntheticSlant returns how far f's glyphs are leaned to stand in for an
// italic: the shift to the right per unit of height above the baseline. It
// is 0 for a Font drawn as its file has it, a real italic included, and
// above 0 for the synthetic italic that a Catalog gives where italic is
// wanted and the family has none.
//
// Such a Font has the glyphs, advances and Sfnt of the upright one, so
// text measures and breaks as it does upright. The Renderer and GlyphPath
// slant its outlines, though not its colour glyphs. A GlyphDrawer that
// draws Sfnt's glyphs itself must slant them by this much, about each
// glyph's own origin (Glyph.X already allows for the offsets of marks).
// Experimental: new in 0.6.
func (f *Font) SyntheticSlant() float64 {
	if f.upright != nil {
		return obliqueSlant
	}
	return 0
}

// italicize returns f as the italic of a family that was asked for one:
// f itself where its file says it leans already, else f slanted.
func (f *Font) italicize() *Font {
	if st := f.sf.Style(); st.Italic || st.ItalicAngle != 0 {
		return f
	}
	return f.oblique()
}

// oblique returns f slanted, the same *Font for every call.
func (f *Font) oblique() *Font {
	if f.upright != nil {
		return f
	}
	f.obliqueOnce.Do(func() {
		g := newFont(f.sf)
		g.upright, g.col = f, f.col // one cache of colour bitmaps
		g.sized, g.axes = f.sized, f.axes
		f.slanted = g
	})
	return f.slanted
}
