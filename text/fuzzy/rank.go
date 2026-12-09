package fuzzy

// Tiebreak is a criterion that orders matches of equal score.
type Tiebreak int

// The tie-break criteria. Candidate index is always the last criterion,
// so a ranking is a total order and stable: equal candidates keep their
// input order.
const (
	// ByLength prefers the shorter candidate, measured in runes with
	// leading and trailing white space trimmed (fzf's "length").
	ByLength Tiebreak = iota + 1
	// ByBegin prefers the match that starts earlier, as a rune index
	// after trimming leading white space (fzf's "begin").
	ByBegin
	// ByEnd prefers the match that ends nearer the end of the candidate
	// (fzf's "end").
	ByEnd
	// ByChunk prefers the shorter whitespace-separated chunk containing
	// the match (fzf's "chunk").
	ByChunk
	// ByPathname prefers matches inside the last path component, then
	// those starting nearer its beginning (fzf's "pathname"); the
	// component separators are the pattern's delimiters.
	ByPathname
)

// RankOptions control Matcher.Rank. A nil *RankOptions means no limit
// and the scheme's default tie-breaks.
type RankOptions struct {
	// Limit is the most hits returned, the best first; zero means all.
	// With a limit, ranking n candidates takes O(n log Limit) and keeps
	// only Limit hits in memory.
	Limit int

	// Tiebreak lists the criteria for equal scores, in order. Nil means
	// [ByLength] (fzf's default), or [ByPathname, ByLength] under
	// SchemePath, or none under SchemeHistory. An empty non-nil slice
	// means input order only. Index order always follows. A criterion
	// listed twice counts once, at its first place.
	Tiebreak []Tiebreak
}

// Hit is a ranked match.
type Hit struct {
	// Index is the candidate's index in the input.
	Index int
	Result

	// keys holds the tie-break values Rank computed, for MergeHits.
	keys [5]int32
}

// Rank matches every candidate and returns the matches best first:
// higher score, then the tie-breaks, then lower index. The returned
// slice is new; candidates are not retained. An empty pattern returns
// every candidate (up to Limit) in tie-break order.
func (m *Matcher) Rank(candidates []string, opt *RankOptions) []Hit {
	_, _ = candidates, opt
	panic("unimplemented")
}

// RankFunc is Rank over n candidates supplied by a function, for
// candidates stored in some other structure (history entries, menu
// items). candidate is called once per index, in increasing order, and
// its result is not retained.
func (m *Matcher) RankFunc(n int, candidate func(i int) string, opt *RankOptions) []Hit {
	_, _, _ = n, candidate, opt
	panic("unimplemented")
}

// AppendRank is RankFunc that appends to dst instead of allocating,
// for callers that re-rank on every keystroke. dst's existing elements
// are kept and not re-sorted.
func (m *Matcher) AppendRank(dst []Hit, n int, candidate func(i int) string, opt *RankOptions) []Hit {
	_, _, _ = n, candidate, opt
	panic("unimplemented")
}

// MergeHits merges hit lists that were each ranked with the same
// Pattern and RankOptions (for example shards of a large candidate list
// ranked on several goroutines, with indices offset to be global) into
// one ranking, keeping at most limit hits (zero means all). It uses the
// sort keys Rank stored in each Hit, so it needs no candidate text. Hits
// not produced by Rank sort by score and index only.
func MergeHits(limit int, lists ...[]Hit) []Hit {
	_, _ = limit, lists
	panic("unimplemented")
}
