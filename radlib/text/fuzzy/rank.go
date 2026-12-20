package fuzzy

import (
	"container/heap"
	"context"
	"fmt"
	"slices"
	"unicode"
	"unicode/utf8"
)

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

// direction returns fzf's search direction and whether positions are
// computed for a tie-break list (fzf's core.go): ByEnd and ByPathname
// search backward and ByBegin forward, the earliest listed deciding;
// ByChunk and ByPathname use the start of the traced alignment.
func direction(tb []Tiebreak) (forward, withPos bool) {
	forward = true
	for i := len(tb) - 1; i >= 0; i-- {
		switch tb[i] {
		case ByChunk:
			withPos = true
		case ByEnd:
			forward = false
		case ByBegin:
			forward = true
		case ByPathname:
			withPos, forward = true, false
		}
	}
	return forward, withPos
}

// checkTiebreak validates a tie-break list.
func checkTiebreak(tb []Tiebreak) error {
	n := 0
	for i, t := range tb {
		if t < ByLength || t > ByIndex {
			return fmt.Errorf("fuzzy: Tiebreak(%d): %w", t, ErrInvalidOption)
		}
		if t == ByIndex {
			if i != len(tb)-1 {
				return fmt.Errorf("fuzzy: ByIndex must be the last tie-break: %w", ErrInvalidOption)
			}
			continue
		}
		if slices.Contains(tb[:i], t) {
			return fmt.Errorf("fuzzy: tie-break %d listed twice: %w", t, ErrInvalidOption)
		}
		if n++; n > 3 {
			return fmt.Errorf("fuzzy: more than three tie-breaks: %w", ErrInvalidOption)
		}
	}
	return nil
}

// rankKey orders hits: lower is better.
type rankKey struct {
	points [4]uint16 // inverted score, then up to three tie-breaks
	index  int
}

func (a rankKey) less(b rankKey) bool {
	if a.points != b.points {
		for i := range a.points {
			if a.points[i] != b.points[i] {
				return a.points[i] < b.points[i]
			}
		}
	}
	return a.index < b.index
}

type rankItem struct {
	key rankKey
	res Result
}

// worstFirst is a max-heap on rankKey, holding the best Limit hits.
type worstFirst []rankItem

func (h worstFirst) Len() int           { return len(h) }
func (h worstFirst) Less(i, j int) bool { return h[j].key.less(h[i].key) }
func (h worstFirst) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *worstFirst) Push(x any)        { *h = append(*h, x.(rankItem)) }
func (h *worstFirst) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// Rank matches every candidate and returns the matches best first:
// higher Score, then the tie-breaks, then lower index. For tie-breaks,
// a fuzzy term's match starts at the first occurrence of its first rune
// (as in fzf, where positions are not computed while ranking) unless
// ByChunk or ByPathname is used, when it starts at the traced alignment
// as in fzf; an exact or anchored term's starts at its matched text.
// The tie-breaks also choose the search direction (see "Scoring" in the
// package doc). An empty pattern, or
// one with only negated terms, ranks matches in input order. For a
// truncated candidate (Result.Truncated), lengths are counted over the
// searched part only.
//
// The result is a new slice; candidates are not retained. The only
// errors wrap ErrInvalidOption (a bad RankOptions.Tiebreak); on error
// the hits are nil.
func (m *Matcher) Rank(candidates []string, opt *RankOptions) ([]Hit, error) {
	return m.RankFunc(len(candidates), func(i int) string { return candidates[i] }, opt)
}

// RankFunc is Rank over n candidates supplied by a function, for
// candidates kept in another structure (history entries, menu items).
// candidate is called once for each index from 0 to n-1, in order, on
// the calling goroutine; its result is not retained. It panics if
// candidate is nil and n > 0; n ≤ 0 returns no hits.
func (m *Matcher) RankFunc(n int, candidate func(i int) string, opt *RankOptions) ([]Hit, error) {
	return m.rank(nil, n, candidate, opt)
}

// RankContext is Rank that stops early when ctx is done, returning nil
// hits and ctx.Err(). Ranking long candidates against a long pattern can
// take seconds (each candidate may cost a full score table of up to
// MaxCells cells), so a UI that ranks as the user types should use it
// and cancel the previous call on each keystroke. ctx is checked before
// the first candidate and then about every 256 candidates or 64 KiB of
// candidate text, whichever comes first.
func (m *Matcher) RankContext(ctx context.Context, candidates []string, opt *RankOptions) ([]Hit, error) {
	return m.rank(ctx, len(candidates), func(i int) string { return candidates[i] }, opt)
}

// RankFuncContext is RankFunc that stops early when ctx is done, as
// RankContext does. candidate is not called again once ctx is seen to be
// done.
func (m *Matcher) RankFuncContext(ctx context.Context, n int, candidate func(i int) string, opt *RankOptions) ([]Hit, error) {
	return m.rank(ctx, n, candidate, opt)
}

// Cancellation checks in rank: every ctxEvery candidates or ctxBytes
// bytes of candidate text, whichever comes first.
const (
	ctxEvery = 256
	ctxBytes = 64 << 10
)

// rank implements RankFunc and, with a non-nil ctx, RankFuncContext.
func (m *Matcher) rank(ctx context.Context, n int, candidate func(i int) string, opt *RankOptions) ([]Hit, error) {
	var o RankOptions
	if opt != nil {
		o = *opt
	}
	if err := checkTiebreak(o.Tiebreak); err != nil {
		return nil, err
	}
	if n > 0 && candidate == nil {
		panic("fuzzy: RankFunc with nil candidate func")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if n <= 0 || o.Limit < 0 {
		return []Hit{}, nil
	}
	tb := o.Tiebreak
	if len(tb) == 0 {
		tb = m.p.opt.Tiebreak
	}
	if len(tb) == 0 {
		tb = m.p.sc.tiebreak
	}
	if len(tb) > 0 && tb[len(tb)-1] == ByIndex {
		tb = tb[:len(tb)-1]
	}
	if m.p.empty {
		tb = nil
	}
	forward, withPos := direction(tb)

	var all []rankItem
	var top worstFirst
	sinceCount, sinceBytes := 0, 0
	for i := 0; i < n; i++ {
		if ctx != nil && (sinceCount >= ctxEvery || sinceBytes >= ctxBytes) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			sinceCount, sinceBytes = 0, 0
		}
		s := candidate(i)
		sinceCount++
		sinceBytes += len(s)
		var fpos *[]int
		if withPos {
			m.pos = m.pos[:0]
			fpos = &m.pos
		}
		r, tr, ok := m.match(s, fpos, forward)
		if !ok {
			continue
		}
		it := rankItem{key: rankKey{index: i}, res: r}
		if !m.p.empty {
			it.key.points[0] = uint16(65535 - r.Score)
			for k, t := range tb {
				it.key.points[k+1] = m.tiebreakValue(t, s, tr)
			}
		}
		if o.Limit == 0 {
			all = append(all, it)
			continue
		}
		if len(top) < o.Limit {
			heap.Push(&top, it)
		} else if it.key.less(top[0].key) {
			top[0] = it
			heap.Fix(&top, 0)
		}
	}
	if o.Limit > 0 {
		all = top
	}
	slices.SortFunc(all, func(a, b rankItem) int {
		if a.key.less(b.key) {
			return -1
		}
		if b.key.less(a.key) {
			return 1
		}
		return 0
	})
	hits := make([]Hit, len(all))
	for i, it := range all {
		hits[i] = Hit{Index: it.key.index, Result: it.res}
	}
	return hits, nil
}

func cap16(v int) uint16 {
	return uint16(min(max(v, 0), 65535))
}

// tiebreakValue computes fzf's buildResult value for one criterion, in
// runes of the source candidate s. m.t holds s folded; tr is the match
// in folded indexes.
func (m *Matcher) tiebreakValue(t Tiebreak, s string, tr termResult) uint16 {
	tx := &m.t
	if t == ByLength {
		return cap16(m.trimLength(s))
	}
	if tr.start >= tr.end || tr.end > len(tx.r) {
		return 65535
	}
	begin := int(tx.ri[tr.start])
	end := int(tx.riEnd[tr.end-1])
	switch t {
	case ByChunk:
		// Widen [begin, end) to the white-space-delimited chunk.
		bb := int(tx.off[tr.start])
		eb := int(tx.offEnd[tr.end-1])
		b, e := begin, end
		for bb > 0 {
			r, size := utf8.DecodeLastRuneInString(s[:bb])
			if unicode.IsSpace(r) {
				break
			}
			bb -= size
			b--
		}
		for eb < tx.srcBytes {
			r, size := utf8.DecodeRuneInString(s[eb:])
			if unicode.IsSpace(r) {
				break
			}
			eb += size
			e++
		}
		return cap16(e - b)
	case ByPathname:
		last := -1
		for i := len(tx.r) - 1; i >= 0; i-- {
			if c := s[tx.off[i]]; c == '/' || c == '\\' {
				last = int(tx.ri[i])
				break
			}
		}
		if last <= begin {
			return cap16(begin - last)
		}
		return 65535
	case ByBegin, ByEnd:
		white := 0
		for i := 0; i < len(s); {
			r, size := utf8.DecodeRuneInString(s[i:])
			if white == begin || !unicode.IsSpace(r) {
				break
			}
			white++
			i += size
		}
		if t == ByBegin {
			return cap16(end - white)
		}
		return cap16(65535 - 65535*(end-white)/(m.trimLength(s)+1))
	}
	return 65535
}

// trimLength is the rune count of the searched part of s without
// leading and trailing white space.
func (m *Matcher) trimLength(s string) int {
	s = s[:m.t.srcBytes]
	n := 0
	lead, trail := true, 0
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !lead {
				trail++
			}
			continue
		}
		lead = false
		n += trail + 1
		trail = 0
	}
	return n
}
