package fuzzy

// Tiebreak is a criterion that orders matches of equal score. The
// criteria are fzf's. Lengths and indexes inside a candidate are counted
// in runes of the original candidate; each value is capped at 65535.
type Tiebreak int

// The tie-break criteria. Any other value makes Rank fail with
// ErrInvalidOption.
const (
	// ByLength prefers the shorter candidate, counting runes after
	// trimming leading and trailing white space.
	ByLength Tiebreak = iota + 1

	// ByBegin prefers the smaller value of E − W, where E is the
	// smallest end (one past the last rune) among the terms' matches
	// and W the number of leading white-space runes before the match.
	// In practice this prefers matches near the start; it is fzf's
	// "begin" exactly, including its use of the end offset.
	ByBegin

	// ByEnd prefers matches whose largest end is nearer the end of the
	// trimmed candidate.
	ByEnd

	// ByChunk prefers the shorter run of non-white-space runes that
	// contains the matches (from the smallest start to the largest
	// end).
	ByChunk

	// ByPathname prefers matches that start in the last path component
	// (after the last / or \), and among those the ones starting nearer
	// its beginning; matches starting before the last separator come
	// after all others.
	ByPathname

	// ByIndex prefers the candidate that came first. It is always the
	// final criterion whether listed or not; listing it alone,
	// []Tiebreak{ByIndex}, means "score, then input order".
	ByIndex
)

// RankOptions control Matcher.Rank. A nil *RankOptions, like the zero
// RankOptions, means no limit and the scheme's default tie-breaks.
type RankOptions struct {
	// Limit is the most hits returned, best first. Zero means all; a
	// negative Limit returns no hits. With a limit, ranking n candidates
	// takes O(n log Limit) time and keeps at most Limit hits in memory.
	Limit int

	// Tiebreak lists the criteria for equal scores, in order. Nil or
	// empty means the pattern's scheme default (ByLength;
	// ByPathname then ByLength; or none). At most three criteria other
	// than ByIndex may be listed, none twice, and ByIndex may only come
	// last; otherwise Rank fails with ErrInvalidOption. Input order
	// (ByIndex) always decides last, so the ranking is a total order.
	Tiebreak []Tiebreak
}

// Hit is a ranked match.
type Hit struct {
	// Index is the candidate's index in the input to Rank or RankFunc.
	Index int
	Result
}

// Rank matches every candidate and returns the matches best first:
// higher Score, then the tie-breaks, then lower index. For tie-breaks,
// a fuzzy term's match starts at the first occurrence of its first rune
// (as in fzf, where positions are not computed while ranking) and an
// exact or anchored term's at its matched text. An empty pattern, or
// one with only negated terms, ranks matches in input order.
//
// The result is a new slice; candidates are not retained. The only
// errors wrap ErrInvalidOption (a bad RankOptions.Tiebreak); on error
// the hits are nil.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (m *Matcher) Rank(candidates []string, opt *RankOptions) ([]Hit, error) {
	_, _ = candidates, opt
	return nil, errUnimplemented
}

// RankFunc is Rank over n candidates supplied by a function, for
// candidates kept in another structure (history entries, menu items).
// candidate is called once for each index from 0 to n-1, in order, on
// the calling goroutine; its result is not retained. It panics if
// candidate is nil and n > 0; n ≤ 0 returns no hits.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (m *Matcher) RankFunc(n int, candidate func(i int) string, opt *RankOptions) ([]Hit, error) {
	_, _, _ = n, candidate, opt
	return nil, errUnimplemented
}
