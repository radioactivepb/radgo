package fuzzy

// Matcher matches one Pattern against many candidates, reusing its
// scratch buffers (the normalized candidate, the byte-offset map and
// the score tables), so that after warm-up a match allocates nothing.
// Use Pattern.NewMatcher; the zero Matcher is not usable. A Matcher is
// for one goroutine at a time; make one per goroutine to match in
// parallel against the same Pattern.
//
// Its memory is bounded by the pattern's limits: about
// 12 × MaxCandidateBytes plus 4 × MaxCells bytes at most.
type Matcher struct {
	p *Pattern
}

// NewMatcher returns a Matcher for p.
func (p *Pattern) NewMatcher() *Matcher { return &Matcher{p: p} }

// Pattern returns the Pattern m matches.
func (m *Matcher) Pattern() *Pattern { return m.p }

// Match reports whether candidate matches and its score. It does not
// compute positions, which makes it faster than MatchPositions: the
// optimal algorithm keeps only the score rows it needs.
func (m *Matcher) Match(candidate string) (Result, bool) {
	_ = candidate
	panic("unimplemented")
}

// MatchPositions is Match that also appends to pos the byte offsets in
// candidate of the runes the pattern matched, in increasing order and
// without duplicates, and returns the extended slice. When folding maps
// several pattern runes to one candidate rune ("ss" matching "ß") that
// rune's offset appears once. Negated terms contribute no positions. On
// no match it returns pos unchanged and false.
//
// The positions are those of the best-scoring alignment; among equal
// alignments, the one fzf picks (the latest end, then backtracking
// preferring consecutive runs).
func (m *Matcher) MatchPositions(candidate string, pos []int) (Result, []int, bool) {
	_ = candidate
	panic("unimplemented")
}

// MatchBytes is Match for a byte slice. It does not retain b.
func (m *Matcher) MatchBytes(b []byte) (Result, bool) {
	_ = b
	panic("unimplemented")
}
