package fuzzy

// DefaultMaxDistanceCells bounds WithinDistance's work: it fails with
// ErrTooLarge when its band of (2k+1) cells per rune of the shorter
// argument would exceed this many cells (16 Mi, about 30 ms).
const DefaultMaxDistanceCells = 16 << 20

// WithinDistance reports whether a can be turned into b with at most k
// single-rune insertions, deletions and substitutions (the Levenshtein
// distance), and, when transpositions is true, also swaps of two
// adjacent runes, each part of the text edited at most once (the
// optimal string alignment distance; text/fts uses the same for its
// "word~" queries). It is meant for typo tolerance on short words, such
// as accepting "recieve" for "receive".
//
// Runes are compared exactly: no case or diacritic folding and no
// normalization, so normalize both arguments first if needed. Invalid
// UTF-8 bytes count as one rune each.
//
// It answers at once when the rune lengths differ by more than k
// (false) or when k is at least the longer length (true), and otherwise
// works on a diagonal band of the table in O(k × min(len)) time and
// O(k) memory. A negative k returns false. When the band would exceed
// DefaultMaxDistanceCells it returns false and a *LimitError wrapping
// ErrTooLarge. It is safe for concurrent use and retains nothing.
//
// Not implemented yet: it returns false and an error matching
// errors.ErrUnsupported.
func WithinDistance(a, b string, k int, transpositions bool) (bool, error) {
	_, _, _, _ = a, b, k, transpositions
	return false, errUnimplemented
}
