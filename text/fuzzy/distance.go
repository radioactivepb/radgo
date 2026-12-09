package fuzzy

// DefaultMaxDistanceCells bounds the quadratic edit-distance functions:
// Levenshtein, OSA and JaroWinkler return ErrTooLarge when the rune
// lengths of their arguments multiply to more than this (16 Mi cells,
// a few milliseconds of work).
const DefaultMaxDistanceCells = 16 << 20

// Levenshtein returns the Levenshtein distance between a and b: the
// fewest rune insertions, deletions and substitutions that turn a into
// b. It returns an error wrapping ErrTooLarge when
// len(a) × len(b) in runes exceeds DefaultMaxDistanceCells; use
// WithinDistance for long inputs.
//
// The edit-distance helpers compare runes exactly: they do no case or
// diacritic folding and no normalization, so callers normalize first
// (for example with unicode/norm, or strings.ToLower) when they want
// that. Invalid UTF-8 bytes count as one rune each. They use memory
// linear in the shorter argument and are safe for concurrent use.
func Levenshtein(a, b string) (int, error) {
	_, _ = a, b
	return 0, errUnimplemented
}

// OSA returns the optimal string alignment distance between a and b:
// Levenshtein plus transposition of two adjacent runes, each substring
// edited at most once (the restricted Damerau-Levenshtein distance that
// text/fts uses for typo-tolerant words, so OSA("ca", "abc") is 3, not
// 2). Errors and rune handling are as for Levenshtein.
func OSA(a, b string) (int, error) {
	_, _ = a, b
	return 0, errUnimplemented
}

// WithinDistance reports whether the Levenshtein distance (or, with
// transpositions, the OSA distance) between a and b is at most k. It
// works on a diagonal band of width 2k+1, so it runs in
// O(k × max(len(a), len(b))) time whatever the lengths and never
// fails. A negative k returns false. Rune handling is as for
// Levenshtein.
func WithinDistance(a, b string, k int, transpositions bool) bool {
	_, _, _, _ = a, b, k, transpositions
	panic("unimplemented")
}

// JaroWinkler returns the Jaro-Winkler similarity of a and b, from 0
// (nothing in common) to 1 (equal), with Winkler's standard prefix
// scale 0.1 over at most 4 runes and no boost threshold. Two empty
// strings have similarity 1. Errors and rune handling are as for
// Levenshtein.
func JaroWinkler(a, b string) (float64, error) {
	_, _ = a, b
	return 0, errUnimplemented
}
