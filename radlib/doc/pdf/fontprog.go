package pdf

// fontProgram holds glyph outlines from an embedded or substituted font.
type fontProgram struct {
	encoding *[256]string
}

func (r *Reader) fontProgramOf(f *font, s *Stream, kind Name) *fontProgram { return nil }

func (p *fontProgram) advance(f *font, c charCode) (float64, bool) { return 0, false }

func (p *fontProgram) unicodeOf(f *font, c charCode) string { return "" }
