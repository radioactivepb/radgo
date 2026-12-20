package fuzzy

import (
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

// Span is a byte range [Start, End) of a candidate, for highlighting.
// The zero Span is empty.
type Span struct {
	Start, End int // byte offsets into the candidate
}

// AppendSpans appends to dst the byte ranges of s covered by the
// positions pos (as returned by Matcher.MatchPositions for s), and
// returns the extended slice, which may share dst's backing array.
// Each position is widened to the whole grapheme cluster (user-perceived
// character, as defined by Unicode UAX #29) containing it, so a
// highlight never splits an emoji sequence or a letter from its accents,
// and touching or overlapping ranges are merged. The appended spans are
// increasing and non-overlapping.
//
// Positions outside s, not at the start of a rune, or not greater than
// the previous position are skipped. Neither s nor pos is retained or
// modified. It is safe for concurrent use.
func AppendSpans(dst []Span, s string, pos []int) []Span {
	if len(pos) == 0 {
		return dst
	}
	n0 := len(dst)
	pi := 0
	prev := -1
	// Walk grapheme clusters; inside each, walk runes so that only
	// positions at rune starts count.
	off := 0
	for g := range segment.Graphemes(s) {
		end := off + len(g)
		hit := false
		for i := off; i < end && pi < len(pos); {
			for pi < len(pos) && (pos[pi] < i || pos[pi] <= prev) {
				pi++ // not a rune start, or not increasing
			}
			if pi < len(pos) && pos[pi] == i {
				hit = true
				prev = pos[pi]
				pi++
			}
			_, size := utf8.DecodeRuneInString(s[i:])
			i += size
		}
		if hit {
			if len(dst) > n0 && dst[len(dst)-1].End == off {
				dst[len(dst)-1].End = end
			} else {
				dst = append(dst, Span{Start: off, End: end})
			}
		}
		off = end
		if pi == len(pos) {
			break
		}
	}
	return dst
}
