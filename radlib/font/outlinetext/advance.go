package outlinetext

import (
	"sync"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Advance returns how far the regular template font moves on after a
// character, as a multiple of its size. For a character it has no template
// of, it returns the width of the space; [ArialAdvance] knows more.
func (rz *Recognizer) Advance(char string) float64 {
	if char == " " {
		return rz.faces[0].spaceAdv
	}
	return rz.faces[0].adv(char)
}

var regularFont = sync.OnceValue(func() *sfnt.Font {
	f, err := sfnt.Parse(regularTTF)
	if err != nil {
		return nil
	}
	return f
})

// ArialAdvance is how far Arial moves on after a character, in em, also for
// one that a [Recognizer] does not read. It comes from the bundled
// Liberation Sans, which has Arial's widths. ok is false when that font does
// not have the character.
func ArialAdvance(r rune) (w float64, ok bool) {
	f := regularFont()
	if f == nil {
		return 0, false
	}
	g := f.GlyphIndex(r)
	if g == 0 {
		return 0, false
	}
	return float64(f.AdvanceWidth(g)) / float64(f.UnitsPerEm()), true
}
