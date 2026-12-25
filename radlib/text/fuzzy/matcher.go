package fuzzy

import "slices"

// Matcher matches a Pattern against many candidates, reusing scratch
// buffers (the folded candidate, its byte-offset map and the score
// table) so that, once warmed up, a match usually allocates nothing
// (decompositions of the first few thousand distinct non-ASCII runes
// are cached). Create one with Pattern.NewMatcher; the zero Matcher is
// not usable. A Matcher must be used by one goroutine at a time; to
// match in parallel, give each goroutine its own Matcher for the same
// Pattern.
//
// Work per candidate is linear in the searched candidate per term, plus
// at most min(Σ m·n, terms × MaxCells) score cells, where m is a fuzzy
// term's rune count and n the candidate's. The candidate is folded once
// per distinct (case, diacritics) mode among the terms, at most four
// times. Memory is bounded by the limits: at most about
// 25 × MaxCandidateBytes for each of those modes, plus as much again for
// the tables, plus 4 × MaxCells bytes (about 3.6 MB with the defaults
// and one mode, 9 MB with four), kept until the Matcher is garbage
// collected. A negative MaxCandidateBytes or MaxCells lifts that bound.
type Matcher struct {
	p     *Pattern
	f     folder
	texts [4]text // the candidate folded, one per mode
	built uint8   // bit i: texts[i] holds the current candidate
	s     scratch
	kmp   []int32
	tpos  []int // folded positions of one term
	pos   []int // byte offsets of the matched runes

	last found // where the last match was, for Rank
}

// found is where the terms of the last match are in the candidate, as
// fzf's tie-breaks see it: the smallest start and end and the largest end
// among them, in runes and, for the first and last, in bytes. ok is false
// when no term matched any text.
type found struct {
	ok                  bool
	begin, minEnd, end  int
	beginByte, endByte  int
	searched            int // bytes of the candidate searched
	truncated, anyGreed bool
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
// no positions, which is the fast path for ranking. candidate is not
// retained.
func (m *Matcher) Match(candidate string) (Result, bool) {
	return m.match(candidate, false, m.p.forward)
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
func (m *Matcher) MatchPositions(candidate string, pos []int) (r Result, out []int, ok bool) {
	m.pos = m.pos[:0]
	r, ok = m.match(candidate, true, m.p.forward)
	if !ok {
		return r, pos, false
	}
	slices.Sort(m.pos)
	return r, append(pos, slices.Compact(m.pos)...), true
}

// text returns candidate folded under md, folding it on first use.
func (m *Matcher) text(candidate string, md mode) *text {
	i := 0
	if md.ignoreCase {
		i = 1
	}
	if md.fold {
		i += 2
	}
	t := &m.texts[i]
	if m.built&(1<<i) == 0 {
		m.built |= 1 << i
		m.f.build(t, candidate, md, m.p.sc, m.p.opt.MaxCandidateBytes)
		m.last.searched = max(m.last.searched, t.srcBytes)
		m.last.truncated = m.last.truncated || t.truncated
	}
	return t
}

// matchTerm matches one term. pos, when non-nil, receives the folded
// positions of a fuzzy or exact term.
func (m *Matcher) matchTerm(t *text, x *term, pos *[]int, forward bool) (termResult, bool) {
	sc := m.p.sc
	switch x.kind {
	case termExact:
		return matchExact(t, sc, x.runes, &m.kmp, pos, forward, false)
	case termBoundary:
		return matchExact(t, sc, x.runes, &m.kmp, pos, forward, true)
	case termPrefix:
		return matchPrefix(t, sc, x.runes, pos)
	case termSuffix:
		return matchSuffix(t, sc, x.runes, pos)
	case termEqual:
		return matchEqual(t, sc, x.runes, pos)
	}
	return matchFuzzy(t, sc, x.runes, m.p.opt.MaxCells, &m.s, pos, forward)
}

// match runs the pattern over candidate. withPos collects the matched
// byte offsets in m.pos; forward selects fzf's search direction. The
// groups combine as in fzf's extendedMatch.
func (m *Matcher) match(candidate string, withPos bool, forward bool) (Result, bool) {
	m.last, m.built = found{}, 0
	score := 0
	for _, group := range m.p.groups {
		matched := false // and if by a positive term, in is its text
		var at termResult
		var in *text
		for i := range group {
			x := &group[i]
			t := m.text(candidate, x.mode)
			var tpos *[]int
			if withPos && !x.neg {
				m.tpos = m.tpos[:0]
				tpos = &m.tpos
			}
			r, ok := m.matchTerm(t, x, tpos, forward)
			m.last.anyGreed = m.last.anyGreed || r.greedy
			if x.neg {
				// An alternative that holds satisfies the group; a
				// later one may still match and add its score.
				matched = matched || !ok
				continue
			}
			if !ok {
				continue
			}
			matched, at, in = true, r, t
			if tpos != nil {
				for _, p := range *tpos {
					m.pos = append(m.pos, int(t.off[p]))
				}
			}
			break
		}
		if !matched {
			return Result{}, false
		}
		if in != nil {
			score += at.score
			m.last.add(in, at)
		}
	}
	return Result{Score: min(max(score, 0), 65535), Truncated: m.last.truncated, Greedy: m.last.anyGreed}, true
}

// add takes one term's match into what the tie-breaks see.
func (f *found) add(t *text, r termResult) {
	begin, end := int(t.ri[r.start]), int(t.riEnd[r.end-1])
	if !f.ok {
		f.ok, f.begin, f.minEnd, f.end = true, begin, end, end
		f.beginByte, f.endByte = int(t.off[r.start]), int(t.offEnd[r.end-1])
		return
	}
	if begin < f.begin {
		f.begin, f.beginByte = begin, int(t.off[r.start])
	}
	f.minEnd = min(f.minEnd, end)
	if end > f.end {
		f.end, f.endByte = end, int(t.offEnd[r.end-1])
	}
}
