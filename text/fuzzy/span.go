package fuzzy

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
//
// Not implemented yet: it panics with "fuzzy: unimplemented".
func AppendSpans(dst []Span, s string, pos []int) []Span {
	_, _ = s, pos
	panic(unimplemented)
}
