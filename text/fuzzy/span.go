package fuzzy

// Span is a byte range [Start, End) of a candidate to highlight.
type Span struct {
	Start, End int // byte offsets
}

// AppendSpans appends to dst the byte ranges of s covered by the
// positions pos (as returned by Matcher.MatchPositions for s), each
// widened to whole grapheme clusters (UAX #29, via unicode/segment) so a
// highlight never splits an emoji sequence or a letter from its accents,
// with touching ranges merged. pos must be increasing; offsets outside s
// or not at a rune start are skipped. The result is increasing and
// non-overlapping.
func AppendSpans(dst []Span, s string, pos []int) []Span {
	_, _ = s, pos
	panic("unimplemented")
}

// AppendRuneIndexes appends to dst the rune indexes in s of the byte
// offsets pos, for UIs that address text by rune. pos must be
// increasing; offsets not at a rune start are skipped. It runs in one
// pass over s.
func AppendRuneIndexes(dst []int, s string, pos []int) []int {
	_, _ = s, pos
	panic("unimplemented")
}
