// Package width tells how many terminal cells text takes.
//
// Rune is the per-character rule wcwidth implementations follow, built from
// East_Asian_Width and General_Category with no locale dependence: East
// Asian Ambiguous characters are always 1. Cluster and String measure whole
// grapheme clusters, the way terminals with grapheme clustering (mode 2027
// in Ghostty, Contour, WezTerm, foot and RadTerm) place them: an emoji
// sequence takes 2 cells however many code points it has. Runes sums Rune
// over a string, which is what wcswidth and line editors such as readline
// and zsh count.
package width

import (
	"git.radon.win/radon/radlib-go/internal/utf8g"
	"git.radon.win/radon/radlib-go/unicode/segment"
)

// Text is a string or byte slice.
type Text = utf8g.Text

const (
	propWidth = 3
	propPres  = 1 << 2
	propVar   = 1 << 3
)

// The variation selectors that choose between text and emoji presentation.
const (
	TextSelector  = 0xFE0E // VS15
	EmojiSelector = 0xFE0F // VS16
)

// Rune returns the number of terminal cells r takes: 0, 1 or 2.
//
// The rule is the one a wcwidth built from the same Unicode data follows,
// since that is where programs believe the cursor to be:
//
//   - 0 for characters that draw over or join the one before them or draw
//     nothing: nonspacing and enclosing marks (Mn, Me), format characters
//     (Cf) such as the zero width joiner and the tag characters, variation
//     selectors, the Hangul vowel and trailing-consonant jamo (U+1160 to
//     U+11FF, U+D7B0 to U+D7FF). Also 0 for controls and the line and
//     paragraph separators, which a screen never shows.
//   - 2 for East Asian Wide and Fullwidth characters. That covers every
//     emoji drawn in colour by default except the regional indicators.
//   - 1 for the rest, including East Asian Ambiguous characters, whatever
//     the locale, and unassigned code points.
//
// Three kinds of character get more thought than their category gives:
// the soft hyphen (U+00AD) and the Arabic, Syriac and Kaithi signs that sit in
// front of a number (U+0600 to U+0605, U+06DD, U+070F, U+0890, U+0891,
// U+08E2, U+110BD, U+110CD) are format characters that are drawn, and are
// 1; a regional indicator is 1, so that a flag, a pair of them, takes 2.
//
// Compared for every code point with the two tables programs are most
// likely to hold (as measured at Unicode 17.0, before the tables moved to
// 18.0; surrogates left out):
//
// go-runewidth v0.0.31 with East Asian width off, the table RadTerm used
// before this one, differs for 346 code points:
//
//   - U+1160 to U+11FF, U+D7B0 to U+D7C6 and U+D7CB to U+D7FB, the Hangul
//     jamo that follow a leading consonant (232): 0 here and in glibc, 1
//     there. At 1 a syllable sent as jamo took a cell per jamo.
//   - U+E0020 to U+E007F, tag characters (96): 0 here and in glibc, 1 there.
//     They spell the region of flags such as Scotland's and show nothing.
//   - U+00AD soft hyphen, U+070F Syriac abbreviation mark: 1 here and in
//     glibc, 0 there.
//   - U+0CF3, U+1D165, U+1D166, U+1D16D to U+1D172, spacing marks (Mc): 1
//     here and in glibc, 0 there.
//   - U+16D63, U+16D67 to U+16D6A, Kirat Rai vowels: 1 here and there; this
//     is the one place Width does not follow Grapheme_Cluster_Break=V.
//   - U+FFFE, U+FFFF, noncharacters: 1 here like any unassigned code point,
//     0 there.
//
// glibc 2.39 wcwidth in a UTF-8 locale (Unicode 15.1) differs in three
// ways, apart from returning -1 for controls and for what it does not
// know, which here are 0 and the width of their range:
//
//   - U+3248 to U+324F, circled numbers on black squares: 1 here, 2 in
//     glibc. They are East Asian Ambiguous; glibc keeps them wide for the
//     sake of its older tables, while musl, the BSDs, and the tables Go,
//     Rust and Python programs carry say 1.
//   - U+2630 to U+2637, U+268A to U+268F, U+1D300 to U+1D356, U+1D360 to
//     U+1D376, the trigrams, hexagrams and counting rods: 2 here, 1 in
//     glibc 2.39. Unicode 16 made them Wide; a newer glibc agrees.
//   - U+1171E: 1 here, 0 in glibc 2.39. Unicode 16 made this Ahom sign a
//     spacing mark.
//
// A variation selector does not change the width of the character before
// it here; Cluster does that. Runes outside Unicode are 0.
func Rune(r rune) int { return int(propTable.Lookup(r) & propWidth) }

// EmojiPresentation reports whether r is drawn as a colour emoji when no
// variation selector says otherwise (the Emoji_Presentation property).
func EmojiPresentation(r rune) bool { return propTable.Lookup(r)&propPres != 0 }

// EmojiVariation reports whether r is one of the characters that a
// variation selector switches between text and emoji presentation: VS15
// after it asks for the text form, VS16 for the colour emoji. On any other
// character the two selectors mean nothing.
func EmojiVariation(r rune) bool { return propTable.Lookup(r)&propVar != 0 }

// EmojiModifier reports whether r is one of the five skin tone modifiers.
func EmojiModifier(r rune) bool { return r >= 0x1F3FB && r <= 0x1F3FF }

func regionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// Cluster returns the width of one grapheme cluster, such as one that
// segment.Graphemes yields: the width of its first character, made 2 when
// the cluster is an emoji (a pair of regional indicators, an emoji with a
// skin tone, a zero width joiner sequence, or a character with an emoji
// form followed by VS16, keycaps included) and 1 when VS15 follows a
// character with a text form. c should be a single cluster; Cluster does
// not split it.
func Cluster[T Text](c T) int {
	first, n := utf8g.DecodeRune(c)
	if n == 0 {
		return 0
	}
	w := Rune(first)
	for i := n; i < len(c); {
		r, size := utf8g.DecodeRune(c[i:])
		switch {
		case r == EmojiSelector && i == n && EmojiVariation(first),
			EmojiModifier(r) && segment.IsExtendedPictographic(first),
			Rune(r) != 0 && segment.IsExtendedPictographic(r),
			Rune(r) != 0 && regionalIndicator(r):
			w = max(w, 2)
		case r == TextSelector && i == n && EmojiVariation(first):
			w = min(w, 1)
		}
		i += size
	}
	return w
}

// String returns the width of s measured in grapheme clusters: the sum of
// Cluster over segment.Graphemes(s).
func String[T Text](s T) int {
	w := 0
	for c := range segment.Graphemes(s) {
		w += Cluster(c)
	}
	return w
}

// Runes returns the width of s measured one code point at a time: the sum
// of Rune over its runes, as wcswidth counts. Invalid UTF-8 bytes count 1
// each, like U+FFFD.
func Runes[T Text](s T) int {
	w := 0
	for i := 0; i < len(s); {
		r, size := utf8g.DecodeRune(s[i:])
		w += Rune(r)
		i += size
	}
	return w
}
