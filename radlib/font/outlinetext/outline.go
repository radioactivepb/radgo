package outlinetext

import (
	"slices"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Outline is a character as a [Recognizer] holds it: its closed outlines in
// em, the pen's origin at (0, 0) and y up.
type Outline struct {
	Rings [][]drawing.Point
	Adv   float64 // how far the pen moves on, in em
	CapH  float64 // height of the font's capitals, in em
}

// Outlines returns every shape the recognizer tries for a character in one
// weight: of the template font and its variants and of the bundled DejaVu
// Sans Condensed. A character that is not read has none. A caller can set
// them over the shapes of a run to see how well they fit. The rings are the
// caller's own.
func (rz *Recognizer) Outlines(char string, bold bool) (out []Outline) {
	for _, f := range slices.Concat(rz.faces, dejaVuFaces()) {
		if f.bold != bold {
			continue
		}
		for _, t := range f.glyphs {
			if t.r != char {
				continue
			}
			rings := make([][]drawing.Point, len(t.rings))
			for i, r := range t.rings {
				rings[i] = slices.Clone(r)
			}
			out = append(out, Outline{rings, t.adv, f.capH})
		}
	}
	return out
}
