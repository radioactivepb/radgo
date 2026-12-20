package shape

import (
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// issue352Vowels runs the vowel-constraint pass (the Indic and USE shapers'
// preprocessText) on text and returns the code points it leaves.
func issue352Vowels(script string, text ...uint32) []uint32 {
	b := &buffer{script: script, successful: true, maxLen: 1000}
	for i, cp := range text {
		b.info = append(b.info, glyphInfo{cp: cp, cluster: i})
	}
	preprocessVowelConstraints(nil, b, nil)
	var out []uint32
	for _, gi := range b.info {
		out = append(out, gi.cp)
	}
	return out
}

// TestIssue352TamilVowelConstraint: HarfBuzz puts a dotted circle between
// TAMIL LETTER A (U+0B85) and TAMIL VOWEL SIGN UU (U+0BC2), which together
// look like TAMIL LETTER AA (hb-ot-shaper-vowel-constraints.cc, case
// HB_SCRIPT_TAMIL: "if (buffer->cur ().codepoint == 0x0B85u &&
// buffer->cur (1).codepoint == 0x0BC2u) matched = true;"). The Oriya pair
// U+0B05 U+0B3E goes through the same pass and gets its circle; the
// generated table has an empty Tamil entry.
func TestIssue352TamilVowelConstraint(t *testing.T) {
	if got := issue352Vowels("Orya", 0x0B05, 0x0B3E); len(got) != 3 || got[1] != 0x25CC {
		t.Errorf("Orya control: %U", got)
	}
	if got := issue352Vowels("Taml", 0x0B85, 0x0BC2); len(got) != 3 || got[1] != 0x25CC {
		t.Errorf("Taml U+0B85 U+0BC2: got %U, want a dotted circle (U+25CC) between them", got)
	}
}

// TestIssue352TamilVowelConstraintFreeSans is the same through Shape with a
// font that has Tamil layout (GNU FreeSans, if installed). HarfBuzz gives
// three glyphs.
func TestIssue352TamilVowelConstraintFreeSans(t *testing.T) {
	data, err := os.ReadFile("/usr/share/fonts/truetype/freefont/FreeSans.ttf")
	if err != nil {
		t.Skip(err)
	}
	p, err := sfnt.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if gs := Shape(NewFont(p), []rune{0x0B85, 0x0BC2}, &Options{Script: "Taml"}); len(gs) != 3 {
		t.Errorf("%d glyphs, HarfBuzz gives 3 (letter, dotted circle, vowel sign)", len(gs))
	}
}

// TestIssue353BitmapFontVerticalOrigin: top-to-bottom text in a font with no
// outlines (Noto Color Emoji: CBDT bitmaps, no glyf, no vmtx). HarfBuzz
// (main, hb-ot-font.cc) takes the vertical origin from the bitmap extents,
// or the ascender for a glyph without extents: U+1F600 gets y offset
// -1895 and .notdef -1900. extents() reports an empty box as present for
// every glyph of such a font, so both get (ascender-descender)/2 = 1200.
func TestIssue353BitmapFontVerticalOrigin(t *testing.T) {
	data, err := os.ReadFile("/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf")
	if err != nil {
		t.Skip(err)
	}
	p, err := sfnt.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	f := NewFont(p)
	for _, c := range []struct {
		r    rune
		want int32
	}{{0x1F600, -1895}, {'A', -1900}} {
		gs := Shape(f, []rune{c.r}, &Options{Script: "Zyyy", Direction: TTB})
		if len(gs) != 1 || int32(gs[0].YOffset) != c.want {
			t.Errorf("%U: y offset %v, HarfBuzz gives %d", c.r, gs[0].YOffset, c.want)
		}
	}
}
