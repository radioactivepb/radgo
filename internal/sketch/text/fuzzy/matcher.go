package fuzzy

// Matcher matches a Pattern against many candidates, reusing scratch
// buffers (the folded candidate, its byte-offset map and the score
// table) so that, once warmed up, a match allocates nothing. Create one
// with Pattern.NewMatcher; the zero Matcher is not usable. A Matcher
// must be used by one goroutine at a time; to match in parallel, give
// each goroutine its own Matcher for the same Pattern.
//
// Work per candidate is linear in the searched candidate per term, plus
// at most min(Σ m·n, terms × MaxCells) score cells, where m is a fuzzy
// term's rune count and n the candidate's. The candidate is folded once
// per distinct (case, diacritics) mode among the terms, at most four
// times. Memory is bounded by the limits: at most about
// 50 × MaxCandidateBytes + 4 × MaxCells bytes (about 3.6 MB with the
// defaults), kept until the Matcher is garbage collected.
type Matcher struct {
	p *Pattern
}

// NewMatcher returns a new Matcher for p. It panics if p is nil.
func (p *Pattern) NewMatcher() *Matcher {
	if p == nil {
		panic("fuzzy: NewMatcher on nil *Pattern")
	}
	return &Matcher{p: p}
}

// Pattern returns the Pattern m currently matches.
func (m *Matcher) Pattern() *Pattern { return m.p }

// Reset makes m match p from now on, keeping its buffers, as a picker
// does on every keystroke. It panics if p is nil.
func (m *Matcher) Reset(p *Pattern) {
	if p == nil {
		panic("fuzzy: Reset with nil *Pattern")
	}
	m.p = p
}

// Match reports whether candidate matches and its Result. It computes
// no positions, which keeps only one row of the score table and is the
// fast path for ranking. candidate is not retained.
//
// Not implemented yet: it panics with "fuzzy: unimplemented".
func (m *Matcher) Match(candidate string) (Result, bool) {
	_ = candidate
	panic(unimplemented)
}

// MatchPositions is Match that also reports which characters matched,
// for highlighting. On a match it appends to pos the byte offsets in
// candidate of the start of each matched rune, in increasing order and
// without duplicates, and returns the extended slice, which may share
// pos's backing array. Several pattern runes folding to one candidate
// rune ("ss" matching "ß") give one offset. Negated terms add no
// positions; exact, prefix, suffix, equal and boundary terms add every
// rune of their matched text. On no match it returns pos unchanged,
// with ok false. candidate is not retained.
//
// The positions are those of the alignment the score came from: for a
// fuzzy term, the table is traced back from the earliest best-scoring
// end, preferring to continue a consecutive run when two choices score
// the same.
//
// Not implemented yet: it panics with "fuzzy: unimplemented".
func (m *Matcher) MatchPositions(candidate string, pos []int) (r Result, out []int, ok bool) {
	_ = candidate
	panic(unimplemented)
}
