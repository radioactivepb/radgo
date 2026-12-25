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
//
// Experimental: new in 0.6.
func (f *Font) SyntheticSlant() float64 {
	if f.upright != nil {
		return obliqueSlant
	}
	return 0
}

// italicize returns f as the italic of a family that was asked for one:
// f itself where its file says it leans already, else f at the italic end
// of its ital or slnt axis, else f slanted.
func (f *Font) italicize() *Font {
	sf := f.data().sf
	if st := sf.Style(); st.Italic || st.ItalicAngle != 0 {
		return f
	}
	tag, v := "", 0.0
	for _, a := range sf.Axes() {
		switch {
		case a.Tag == "ital" && a.Max >= 1:
			tag, v = a.Tag, 1 // the drawn italic, before a mere slant
		case a.Tag == "slnt" && a.Min < 0 && tag == "":
			tag, v = a.Tag, max(a.Min, -14) // degrees; 14 is CSS's oblique
		}
	}
	if tag == "" {
		return f.oblique()
	}
	axes := map[string]float64{tag: v}
	for t, v := range f.axes { // the weight
		if t != tag {
			axes[t] = v
		}
	}
	return f.Instance(axes)
}

// oblique returns f slanted, the same *Font for every call.
func (f *Font) oblique() *Font {
	if f.upright != nil {
		return f
	}
	f.obliqueOnce.Do(func() {
		// It has the upright one's data (see load), and so one cache of
		// colour bitmaps with it.
		g := &Font{serial: fontSerial.Add(1), head: f.head, upright: f}
		g.loaded.Store(f.loaded.Load())
		g.sized, g.axes = f.sized, f.axes
		f.slanted = g
	})
	return f.slanted
}
