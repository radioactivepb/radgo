package vt

import "git.radon.win/radon/radlib-go/v2/unicode/segment"

// The checks below stand in for the Grapheme_Cluster_Break lookups
// RadTerm made against its own tables. unicode/segment does not export
// the property itself, so each one asks [segment.GraphemeState] how a
// code point behaves next to probe characters whose class is stable
// across Unicode versions. If unicode/segment gains an exported
// Grapheme_Cluster_Break lookup, these should use it instead.

const (
	probeLetter = 'a'    // Other
	probeExtend = 0x0301 // COMBINING ACUTE ACCENT: Extend
	probeL      = 0x1100 // HANGUL CHOSEONG KIYEOK: L
	probeV      = 0x1161 // HANGUL JUNGSEONG A: V
	probeT      = 0x11A8 // HANGUL JONGSEONG KIYEOK: T
	probeLV     = 0xAC00 // HANGUL SYLLABLE GA: LV
	probeLVT    = 0xAC01 // HANGUL SYLLABLE GAG: LVT
	probePict   = 0x1F600
	zwjRune     = 0x200D
)

// joins reports whether r stays in the cluster of the text before it.
func joins(before []rune, r rune) bool {
	var st segment.GraphemeState
	for _, b := range before {
		st, _ = st.Next(b)
	}
	_, boundary := st.Next(r)
	return !boundary
}

// isRegionalIndicator reports Grapheme_Cluster_Break=Regional_Indicator.
func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// isMarkBreak reports Grapheme_Cluster_Break Extend, ZWJ, V or T: what
// attaches to the character before it.
func isMarkBreak(r rune) bool {
	if r == zwjRune {
		return true
	}
	if joins([]rune{probeLetter}, r) {
		// Extend, ZWJ or SpacingMark. Only Extend keeps an emoji ZWJ
		// sequence going (GB11).
		_, b := stateAfter(probePict, r, zwjRune).Next(probePict)
		return !b
	}
	return joins([]rune{probeLVT}, r) || // T
		joins([]rune{probeL}, r) && joins([]rune{probeLV}, r) // V
}

// isOtherBreak reports Grapheme_Cluster_Break=Other (which includes
// Extended_Pictographic).
func isOtherBreak(r rune) bool {
	return !joins([]rune{probeLetter}, r) && // not Extend, ZWJ or SpacingMark
		joins([]rune{r}, probeExtend) && // not CR, LF or Control
		!joins([]rune{r}, probeLetter) && // not Prepend
		!isRegionalIndicator(r) &&
		!joins([]rune{r}, probeV) && // not L, V or LV
		!joins([]rune{r}, probeT) // not T or LVT
}

func stateAfter(rs ...rune) segment.GraphemeState {
	var st segment.GraphemeState
	for _, r := range rs {
		st, _ = st.Next(r)
	}
	return st
}
