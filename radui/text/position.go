package text

import (
	"encoding/binary"
	"math"
)

// Position raises or lowers a span of rich text off the baseline. Values
// other than the constants below mean Baseline.
type Position uint8

// Positions for Style.Position.
const (
	Baseline    Position = iota // on the baseline at the face's size
	Superscript                 // smaller and raised: footnote references, exponents
	Subscript                   // smaller and lowered: chemical formulas, indices
)

// Synthesized superscript and subscript geometry, as fractions of the
// em, for fonts whose OS/2 table gives no usable values.
const (
	synthScriptScale = 0.65 // size of the smaller text
	synthSuperRise   = 0.35 // how far superscript is raised
	synthSubDrop     = 0.15 // how far subscript is lowered
)

// scriptMetrics are a font's superscript and subscript sizes and
// baseline offsets as fractions of the em: from the OS/2 table
// (ySuperscriptYSize, ySuperscriptYOffset, ySubscriptYSize,
// ySubscriptYOffset) where they are plausible, synthesized otherwise.
type scriptMetrics struct {
	supScale, supRise, subScale, subDrop float64
}

func newScriptMetrics(os2 []byte, upem float64) scriptMetrics {
	m := scriptMetrics{synthScriptScale, synthSuperRise, synthScriptScale, synthSubDrop}
	if len(os2) < 26 || upem <= 0 {
		return m
	}
	em := func(off int) float64 { return float64(int16(binary.BigEndian.Uint16(os2[off:]))) / upem }
	// Each value is checked on its own: fonts with junk in one field
	// (zero, negative, or larger than the em) keep the others.
	pick := func(v, lo, hi float64, dst *float64) {
		if v >= lo && v <= hi {
			*dst = v
		}
	}
	pick(em(12), 0.3, 0.9, &m.subScale)
	pick(math.Abs(em(16)), 0.05, 0.5, &m.subDrop) // positive is down; some fonts store it negative
	pick(em(20), 0.3, 0.9, &m.supScale)
	pick(em(24), 0.1, 0.8, &m.supRise)
	return m
}

// positioned returns the face that text at position p in face f is
// shaped with, and how far its baseline rises above the line's, in
// logical pixels (negative for subscript). The sizes and offsets come
// from f's primary font. Baseline returns f and 0.
func positioned(f *Face, p Position) (*Face, float64) {
	if f == nil || len(f.Fonts) == 0 || (p != Superscript && p != Subscript) {
		return f, 0
	}
	m := f.Fonts[0].data().script
	scale, rise := m.supScale, m.supRise
	if p == Subscript {
		scale, rise = m.subScale, -m.subDrop
	}
	return &Face{Fonts: f.Fonts, Size: f.Size * scale, TabWidth: f.TabWidth}, rise * f.Size
}
