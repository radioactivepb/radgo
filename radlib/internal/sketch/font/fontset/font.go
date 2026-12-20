package fontset

import (
	fontcolor "git.radon.win/radon/radgo/radlib/font/color"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/shape"
)

// Font is a loaded, parsed font file face, ready to shape and paint. You
// get one from a Run (Run.Font.Font) or from Library.Open; never build
// one yourself (the zero Font has nil fields and an ID of 0).
//
// It is immutable and safe for concurrent use, and it is shared: every
// document that uses the same installed face, or a web font with the
// same bytes in the same partition, gets the same *Font. It owns its
// font bytes; they live as long as any reference to the Font does,
// whatever the Library's cache does.
type Font struct {
	// SFNT is the parsed font.
	SFNT *sfnt.Font
	// Shape is SFNT prepared for font/shape; it caches shaping plans.
	Shape *shape.Font
	// Color is the colour glyph reader, nil when the font has no COLR,
	// CBDT or sbix glyphs.
	Color *fontcolor.Font
	// Coverage is the character map coverage.
	Coverage *Coverage
	// Variable reports that the file has an fvar table. It is rendered at
	// its default instance until font/sfnt supports variations.
	Variable bool
	// Data is the sfnt file (decoded from WOFF for web fonts) and Index
	// the face in it, for consumers that take font bytes, such as the
	// display list's font store (displaylist.Store.AddFont(Data, Index)).
	// Data is shared and read-only: never modify it.
	Data  []byte
	Index int
	// Bytes is len(Data), for cache accounting.
	Bytes int

	id FontID
}

// FontID identifies a loaded Font for the life of the process: the same
// file face (or web font bytes) always has the same ID while it is
// loaded, so the display list and the GPU glyph atlas key on it. IDs are
// never reused. The zero FontID is never assigned.
type FontID uint64

// ID returns the font's identity, never 0 for a Font from this package.
func (f *Font) ID() FontID { return f.id }

// Metrics are font-wide metrics scaled to CSS px for one size, after the
// @font-face ascent-override, descent-override, line-gap-override and
// size-adjust descriptors, in CSS px. Descent is positive below the
// baseline. The zero Metrics is all zeros (no font).
type Metrics struct {
	// Ascent, Descent and LineGap are from OS/2 when the font sets
	// USE_TYPO_METRICS, else hhea (as font/sfnt.Font.Metrics), unless
	// overridden by the @font-face descriptors.
	Ascent, Descent, LineGap float64
	// XHeight and CapHeight come from OS/2, else are measured from the
	// outlines of x and H.
	XHeight, CapHeight float64
	// ZeroAdvance is the advance of "0" (the ch unit); IdeographAdvance
	// of U+6C34 (the ic unit), 0 when the font lacks it.
	ZeroAdvance, IdeographAdvance float64
	// UnderlinePosition and UnderlineThickness come from post.
	UnderlinePosition, UnderlineThickness float64
}

// UsedFont is a font chosen for some text: a Font at a size with the
// variation values, synthesis and features that apply. Layout and the
// display list compare UsedFonts by pointer: List returns the same
// *UsedFont for the same face and style. Immutable; safe for concurrent
// use. It stays valid after the Set or List that made it is gone. The
// zero UsedFont has a nil Font and is never returned by this package.
type UsedFont struct {
	// Font is the loaded font. During a block period it is the fallback
	// font whose metrics are used, with Invisible set.
	Font *Font
	// Face is the matched face (installed or @font-face).
	Face *FontFace
	// Size is the used font size in px: Description.Size times the face's
	// size-adjust.
	Size float32
	// Scale converts font units to px: Size / UnitsPerEm.
	Scale float64
	// Metrics are the scaled metrics.
	Metrics Metrics
	// Variations are the axis values CSS Fonts 4 section 7.2 steps 2, 6, 9
	// and 12 produce (wght, wdth, slnt or ital, opsz, then
	// font-variation-settings), clamped as the spec says. font/sfnt cannot
	// apply them yet; they are carried so the renderer and shaper can once
	// it does, and so tests can check matching without rendering.
	Variations []Variation
	// SynthBold asks the renderer to embolden outlines (stroke at
	// Size/24, as Gecko and Blink do).
	SynthBold bool
	// SynthSlant is the shear angle in degrees for synthetic oblique, 0
	// for none; positive leans forward.
	SynthSlant float32
	// Invisible is set during a font-display block period: draw nothing
	// but use the metrics (CSS Fonts 4 section 4.6.1).
	Invisible bool
	// Features are the resolved shaping features (ResolveFeatures).
	Features []shape.Feature
	// Language is the shaper language: the font-language-override
	// (descriptor or property) as HarfBuzz's "x-hbot" private-use tag, else
	// the content language.
	Language string
}

// ShapeOptions returns opt with Features and Language filled from u, for
// shape.Shape and shape.ShapeString. Direction, Script, context and
// cluster level stay as the caller set them. The Features slice is
// shared with u: do not modify it.
func (u *UsedFont) ShapeOptions(opt shape.Options) shape.Options {
	opt.Features = u.Features
	opt.Language = u.Language
	return opt
}
