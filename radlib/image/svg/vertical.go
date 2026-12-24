package svg

import (
	"math"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/shape"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// Vertical text is laid out along a horizontal line like other text, and
// the line is then turned by 90 degrees to run down the page. Characters
// that stay upright are shaped top to bottom and turned back in their
// clusters; the others lie on their side with the line. The line's
// "baseline" is the middle of the characters (CSS's central baseline),
// except for text that is all sideways: that is a horizontal line, turned.

// Values of voTable: Unicode's Vertical_Orientation.
const (
	voRotated            = iota // R
	voUpright                   // U
	voTransformedUpright        // Tu: upright, with a vertical glyph if there is one
	voTransformedRotated        // Tr: with a vertical glyph upright, else on its side
)

// textOrientation is the text-orientation property.
type textOrientation uint8

const (
	orientMixed textOrientation = iota
	orientUpright
	orientSideways
)

// lineDirection is where the lines of a text element run.
type lineDirection int8

const (
	lineAcross lineDirection = iota
	lineDown
	lineUp
)

// writingDirection returns how the lines of text with style s run.
func writingDirection(s *cascade.Style) lineDirection {
	switch ident(s, "writing-mode") {
	case "vertical-rl", "vertical-lr", "sideways-rl", "tb", "tb-rl":
		return lineDown
	case "sideways-lr":
		return lineUp
	}
	return lineAcross
}

// orientation returns how an element's characters stand in vertical text.
// Browsers and resvg ignore SVG 1.1's glyph-orientation-vertical, and so
// does this package.
func orientation(s *cascade.Style) textOrientation {
	switch ident(s, "writing-mode") {
	case "sideways-rl", "sideways-lr":
		return orientSideways
	}
	switch ident(s, "text-orientation") {
	case "upright":
		return orientUpright
	case "sideways":
		return orientSideways
	}
	return orientMixed
}

// angle returns the line's angle.
func (l lineDirection) angle() float64 {
	switch l {
	case lineDown:
		return math.Pi / 2
	case lineUp:
		return -math.Pi / 2
	}
	return 0
}

// alongLine turns a vector on the page into one along and across the line.
func (l lineDirection) alongLine(x, y float64) (float64, float64) {
	switch l {
	case lineDown:
		return y, -x
	case lineUp:
		return -y, x
	}
	return x, y
}

// onPage is the reverse of alongLine.
func (l lineDirection) onPage(x, y float64) (float64, float64) {
	switch l {
	case lineDown:
		return -y, x
	case lineUp:
		return y, -x
	}
	return x, y
}

// uprightRunes says which characters of a chunk of vertical text stand
// upright. A mark stands like its base.
func (c *conv) uprightRunes(ch *textChunk, rs []rune, spanOf []int, faces []*sfnt.Font) []bool {
	up := make([]bool, len(rs))
	for i, r := range rs {
		if i > 0 && joinsPrevious(r) {
			up[i] = up[i-1]
			continue
		}
		switch ch.spans[spanOf[i]].st.orient {
		case orientUpright:
			up[i] = true
		case orientMixed:
			switch voTable.Lookup(r) {
			case voUpright, voTransformedUpright:
				up[i] = true
			case voTransformedRotated:
				up[i] = c.hasVerticalGlyph(faces[i], r)
			}
		}
	}
	return up
}

// hasVerticalGlyph reports whether f draws r with another glyph in
// vertical text.
func (c *conv) hasVerticalGlyph(f *sfnt.Font, r rune) bool {
	if f == nil || f.GlyphIndex(r) == 0 {
		return false
	}
	tc := c.textCache()
	k := vertKey{f, r}
	v, ok := tc.vertical[k]
	if !ok {
		gs := shape.Shape(c.shaper(f), []rune{r}, &shape.Options{Direction: shape.TTB, Script: shape.ScriptOf(r), WorkLeft: &tc.shapeWork})
		v = len(gs) != 1 || gs[0].ID != f.GlyphIndex(r)
		tc.vertical[k] = v
	}
	return v
}

type vertKey struct {
	f *sfnt.Font
	r rune
}

// stand sets how a cluster of vertical text is turned in the line. Its
// glyphs were shaped top to bottom when it is upright.
func (k *cluster) stand(upright bool) {
	mid := (k.ascent + k.descent) / 2
	half := (k.ascent - k.descent) / 2
	k.ascent, k.descent = half, -half
	if upright {
		// The page's down is the line's forward.
		k.turn = gfx.Affine{B: -1, C: 1}
	} else {
		k.turn = gfx.Translate(0, mid)
	}
}

// turn turns a line laid out from (x, y) into its direction.
func (l lineDirection) turn(x, y float64) gfx.Affine {
	return gfx.Translate(-x, -y).Then(gfx.Rotate(l.angle())).Then(gfx.Translate(x, y))
}
