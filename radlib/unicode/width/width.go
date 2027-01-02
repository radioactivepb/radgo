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
//
// Use it for monospaced cell grids: terminal emulators, TUIs, aligning
// columns in command-line output, truncating a prompt to fit. Widths are in
// terminal cells (columns), not pixels: for proportional fonts measure the
// shaped glyphs instead (see [git.radon.win/radon/radgo/radlib/font/shape]).
// To decide where a long line may wrap use
// [git.radon.win/radon/radgo/radlib/unicode/linebreak]; to move a cursor by
// whole characters use [git.radon.win/radon/radgo/radlib/unicode/segment].
//
// Which function to call depends on what the other side counts. Use
// [String] when the terminal clusters graphemes (mode 2027) or when you
// draw the cells yourself; use [Runes] when the text goes to a terminal or
// line editor that adds up wcwidth per code point, so the cursor lands
// where it expects.
//
// # Quick start
//
//	width.String("abc")      // 3
//	width.String("日本")      // 4: wide characters take 2 cells
//	width.String("e\u0301")  // 1: the combining accent takes none
//	width.Rune('\t')         // 0: controls are not drawn
//
// # Units, input and concurrency
//
// Results are counts of terminal cells, never negative. Input is UTF-8 (a
// string or []byte); invalid bytes are not an error and count 1 each, like
// U+FFFD. All functions are pure and safe for concurrent use; nothing is
// retained.
//
// # Ambiguous width
//
// Some programs and terminals in Chinese, Japanese and Korean setups give
// the characters of ambiguous width 2 cells (ambiwidth=double in Vim). For
// those add 1 for each character that [Ambiguous] reports.
//
// # Conformance
//
// The tables are built from Unicode [UnicodeVersion] (gen.go). There is no
// official width test file; the tests check [Rune] against every code point
// of that version's EastAsianWidth.txt (Wide and Fullwidth are 2 except
// seven nonspacing marks, the rest at most 1). Grapheme clusters come from
// unicode/segment at the same version.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package width

import (
	"git.radon.win/radon/radgo/radlib/internal/utf8g"
	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

// Text is the input type of [Cluster], [String] and [Runes]: a string or
// a byte slice holding UTF-8 text (any type whose underlying type is
// string or []byte).
type Text = utf8g.Text

const (
	propWidth     = 3
	propPres      = 1 << 2
	propVar       = 1 << 3
	propAmbiguous = 1 << 4
)

// The variation selectors that choose between text and emoji presentation
// (untyped rune constants). See [Cluster] and [EmojiVariation].
const (
	TextSelector  = 0xFE0E // VS15: text (monochrome, usually 1 cell) form
	EmojiSelector = 0xFE0F // VS16: emoji (colour, 2 cells) form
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

// Ambiguous reports whether r is one of the characters of East Asian
// Ambiguous width that take a cell: Greek and Cyrillic letters, box
// drawing, circled digits, arrows, private use characters and others.
// [Rune] says 1 for them all; fonts and programs made for Chinese, Japanese
// and Korean can give them 2. It is false for characters of that class that
// take no cell, such as combining accents.
//
// Experimental: new in 1.5.
func Ambiguous(r rune) bool { return propTable.Lookup(r)&propAmbiguous != 0 }

// EmojiPresentation reports whether r is drawn as a colour emoji when no
// variation selector says otherwise (the Emoji_Presentation property).
func EmojiPresentation(r rune) bool { return propTable.Lookup(r)&propPres != 0 }

// EmojiVariation reports whether r is one of the characters that a
// variation selector switches between text and emoji presentation: VS15
// after it asks for the text form, VS16 for the colour emoji. On any other
// character the two selectors mean nothing.
func EmojiVariation(r rune) bool { return propTable.Lookup(r)&propVar != 0 }

// EmojiModifier reports whether r is one of the five skin tone modifiers
// (U+1F3FB to U+1F3FF).
func EmojiModifier(r rune) bool { return r >= 0x1F3FB && r <= 0x1F3FF }

func regionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// Cluster returns the width of one grapheme cluster, such as one that
// segment.Graphemes yields: the width of its first character, made 2 when
// the cluster is an emoji (a pair of regional indicators, an emoji with a
// skin tone, a zero width joiner sequence, or a character with an emoji
// form followed by VS16, keycaps included) and 1 when VS15 follows a
// character with a text form. c should be a single cluster; Cluster does
// not split it, so passing longer text gives a meaningless result (use
// [String]). Empty c is 0. The result is 0, 1 or 2 cells.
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

// String returns the width of s in terminal cells measured in grapheme
// clusters: the sum of [Cluster] over the clusters of s as
// [git.radon.win/radon/radgo/radlib/unicode/segment.Graphemes] splits them. It
// does not interpret controls: a tab or newline counts 0, not a move.
func String[T Text](s T) int {
	w := 0
	for c := range segment.Graphemes(s) {
		w += Cluster(c)
	}
	return w
}

// Runes returns the width of s in terminal cells measured one code point at
// a time: the sum of [Rune] over its runes, as wcswidth counts (but
// controls count 0, where wcswidth returns -1 for the whole string).
// Invalid UTF-8 bytes count 1 each, like U+FFFD.
func Runes[T Text](s T) int {
	w := 0
	for i := 0; i < len(s); {
		r, size := utf8g.DecodeRune(s[i:])
		w += Rune(r)
		i += size
	}
	return w
}
