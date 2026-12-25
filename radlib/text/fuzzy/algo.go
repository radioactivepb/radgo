package fuzzy

import "math"

// The algorithms below follow fzf v0.76.0 src/algo/algo.go (MIT
// licence; read for the algorithm and constants, see DESIGN.md). They
// work on a folded text, so case and diacritics are already handled,
// and report folded-rune indexes.

// termResult is the outcome of matching one term, in folded-rune
// indexes: the match covers [start, end), and pos (when asked for)
// lists the matched indexes in increasing order.
type termResult struct {
	start, end int
	score      int
	greedy     bool
}

// scratch holds the buffers the table algorithm reuses.
type scratch struct {
	h0, c0, b []int16
	f         []int32
	h, c      []int16
}

func grow16(s []int16, n int) []int16 {
	if cap(s) < n {
		return make([]int16, n)
	}
	return s[:n]
}

func prevClass(t *text, sc *scheme, i int) charClass {
	if i == 0 {
		return sc.initial
	}
	return t.c[i-1]
}

// bonusAt is fzf's bonusAt: the first rune of the text always counts
// as following white space.
func bonusAt(t *text, sc *scheme, i int) int16 {
	if i == 0 {
		return sc.bonusWhite
	}
	return sc.matrix[t.c[i-1]][t.c[i]]
}

// matchFuzzy matches a fuzzy term, choosing the table algorithm or the
// greedy one by size. pos, when non-nil, receives the positions.
func matchFuzzy(t *text, sc *scheme, pat []rune, maxCells int, s *scratch, pos *[]int, forward bool) (termResult, bool) {
	n := len(t.r)
	if t.srcRunes > n {
		n = t.srcRunes
	}
	m := len(pat)
	// Compare in int64: n*m can pass 2^31 on 32-bit systems when
	// MaxCandidateBytes is raised. A negative maxCells means no limit,
	// but the table must still fit in an int, which also keeps
	// matchV2's width*M (width <= n) from wrapping.
	cellLimit := int64(maxCells)
	if maxCells < 0 {
		cellLimit = math.MaxInt
	}
	if m > maxTermRunesV2 || int64(n)*int64(m) > cellLimit {
		r, ok := matchGreedy(t, sc, pat, pos, forward)
		r.greedy = true
		return r, ok
	}
	return matchV2(t, sc, pat, s, pos, forward)
}

// matchV2 is fzf's FuzzyMatchV2, without the ASCII window narrowing,
// which does not change results. forward false is fzf's backward mode
// (used for the ByEnd and ByPathname tie-breaks): among equal scores
// the latest end wins instead of the earliest. With pos non-nil the
// start reported is that of the traced alignment, as in fzf.
func matchV2(t *text, sc *scheme, pat []rune, s *scratch, pos *[]int, forward bool) (termResult, bool) {
	M := len(pat)
	if M == 0 {
		return termResult{}, true
	}
	N := len(t.r)
	if M > N {
		return termResult{}, false
	}
	s.h0 = grow16(s.h0, N)
	s.c0 = grow16(s.c0, N)
	s.b = grow16(s.b, N)
	if cap(s.f) < M {
		s.f = make([]int32, M)
	}
	F := s.f[:M]
	H0, C0, B := s.h0, s.c0, s.b
	T := t.r

	maxScore, maxScorePos := int16(0), 0
	pidx, lastIdx := 0, 0
	pchar0, pchar, prevH0, pc, inGap := pat[0], pat[0], int16(0), sc.initial, false
	for off, char := range T {
		class := t.c[off]
		bonus := sc.matrix[pc][class]
		B[off] = bonus
		pc = class
		if char == pchar {
			if pidx < M {
				F[pidx] = int32(off)
				pidx++
				pchar = pat[min(pidx, M-1)]
			}
			lastIdx = off
		}
		if char == pchar0 {
			score := scoreMatch + bonus*bonusFirstCharMul
			H0[off] = score
			C0[off] = 1
			if M == 1 && (forward && score > maxScore || !forward && score >= maxScore) {
				maxScore, maxScorePos = score, off
				if forward && bonus >= bonusBoundary {
					break
				}
			}
			inGap = false
		} else {
			if inGap {
				H0[off] = max(prevH0+scoreGapExtension, 0)
			} else {
				H0[off] = max(prevH0+scoreGapStart, 0)
			}
			C0[off] = 0
			inGap = true
		}
		prevH0 = H0[off]
	}
	if pidx != M {
		return termResult{}, false
	}
	if M == 1 {
		if pos != nil {
			*pos = append(*pos, maxScorePos)
		}
		return termResult{start: maxScorePos, end: maxScorePos + 1, score: int(maxScore)}, true
	}

	f0 := int(F[0])
	// width*M cannot wrap: width <= n, and matchFuzzy chose this
	// algorithm only when n*M fits in an int.
	width := lastIdx - f0 + 1
	s.h = grow16(s.h, width*M)
	s.c = grow16(s.c, width*M)
	H, C := s.h, s.c
	// fzf leaves the run lengths of cells left of each row's first
	// possible match uninitialized (stale slab memory), and the
	// backtrace reads them; zero them so results are deterministic
	// (they equal fzf's with fresh memory).
	clear(C)
	copy(H, H0[f0:lastIdx+1])
	copy(C, C0[f0:lastIdx+1])

	Fsub := F[1:]
	Psub := pat[1:][:len(Fsub)]
	for off, f := range Fsub {
		f := int(f)
		pchar := Psub[off]
		pidx := off + 1
		row := pidx * width
		inGap := false
		Tsub := T[f : lastIdx+1]
		Bsub := B[f:][:len(Tsub)]
		Csub := C[row+f-f0:][:len(Tsub)]
		Cdiag := C[row+f-f0-1-width:][:len(Tsub)]
		Hsub := H[row+f-f0:][:len(Tsub)]
		Hdiag := H[row+f-f0-1-width:][:len(Tsub)]
		Hleft := H[row+f-f0-1:][:len(Tsub)]
		Hleft[0] = 0
		for off, char := range Tsub {
			col := off + f
			var s1, s2, consecutive int16
			if inGap {
				s2 = Hleft[off] + scoreGapExtension
			} else {
				s2 = Hleft[off] + scoreGapStart
			}
			if pchar == char {
				s1 = Hdiag[off] + scoreMatch
				b := Bsub[off]
				consecutive = Cdiag[off] + 1
				if consecutive > 1 {
					fb := B[col-int(consecutive)+1]
					if b >= bonusBoundary && b > fb {
						consecutive = 1
					} else {
						b = max(b, bonusConsecutive, fb)
					}
				}
				if s1+b < s2 {
					s1 += Bsub[off]
					consecutive = 0
				} else {
					s1 += b
				}
			}
			Csub[off] = consecutive
			inGap = s1 < s2
			score := max(s1, s2, 0)
			if pidx == M-1 && (forward && score > maxScore || !forward && score >= maxScore) {
				maxScore, maxScorePos = score, col
			}
			Hsub[off] = score
		}
	}

	j := f0
	if pos != nil {
		start := len(*pos)
		i := M - 1
		j = maxScorePos
		preferMatch := true
		for {
			I := i * width
			j0 := j - f0
			sc := H[I+j0]
			var s1, s2 int16
			if i > 0 && j >= int(F[i]) {
				s1 = H[I-width+j0-1]
			}
			if j > int(F[i]) {
				s2 = H[I+j0-1]
			}
			if sc > s1 && (sc > s2 || sc == s2 && preferMatch) {
				*pos = append(*pos, j)
				if i == 0 {
					break
				}
				i--
			}
			preferMatch = C[I+j0] > 1 || I+width+j0+1 < len(C) && C[I+width+j0+1] > 0
			j--
		}
		p := (*pos)[start:]
		for a, b := 0, len(p)-1; a < b; a, b = a+1, b-1 {
			p[a], p[b] = p[b], p[a]
		}
	}
	// As in fzf, the start reported without positions is the first
	// occurrence of the first pattern rune.
	return termResult{start: j, end: maxScorePos + 1, score: int(maxScore)}, true
}

// calculateScore is fzf's calculateScore over [sidx, eidx).
func calculateScore(t *text, sc *scheme, pat []rune, sidx, eidx int, pos *[]int) int {
	pidx, score, inGap, consecutive, firstBonus := 0, 0, false, 0, int16(0)
	pc := prevClass(t, sc, sidx)
	for idx := sidx; idx < eidx; idx++ {
		char := t.r[idx]
		class := t.c[idx]
		if pidx < len(pat) && char == pat[pidx] {
			if pos != nil {
				*pos = append(*pos, idx)
			}
			score += scoreMatch
			bonus := sc.matrix[pc][class]
			if consecutive == 0 {
				firstBonus = bonus
			} else {
				if bonus >= bonusBoundary && bonus > firstBonus {
					firstBonus = bonus
				}
				bonus = max(bonus, firstBonus, bonusConsecutive)
			}
			if pidx == 0 {
				score += int(bonus * bonusFirstCharMul)
			} else {
				score += int(bonus)
			}
			inGap = false
			consecutive++
			pidx++
		} else {
			if inGap {
				score += scoreGapExtension
			} else {
				score += scoreGapStart
			}
			inGap = true
			consecutive = 0
			firstBonus = 0
		}
		pc = class
	}
	return score
}

// matchGreedy is fzf's FuzzyMatchV1. Backward (forward false), it
// finds the last occurrence and shrinks it from the start forwards.
func matchGreedy(t *text, sc *scheme, pat []rune, pos *[]int, forward bool) (termResult, bool) {
	if len(pat) == 0 {
		return termResult{}, true
	}
	n, m := len(t.r), len(pat)
	at := func(i, l int) int {
		if forward {
			return i
		}
		return l - i - 1
	}
	pidx, sidx, eidx := 0, -1, -1
	for i := 0; i < n; i++ {
		if t.r[at(i, n)] == pat[at(pidx, m)] {
			if sidx < 0 {
				sidx = i
			}
			if pidx++; pidx == m {
				eidx = i + 1
				break
			}
		}
	}
	if eidx < 0 {
		return termResult{}, false
	}
	pidx--
	for i := eidx - 1; i >= sidx; i-- {
		if t.r[at(i, n)] == pat[at(pidx, m)] {
			if pidx--; pidx < 0 {
				sidx = i
				break
			}
		}
	}
	if !forward {
		sidx, eidx = n-eidx, n-sidx
	}
	score := calculateScore(t, sc, pat, sidx, eidx, pos)
	return termResult{start: sidx, end: eidx, score: score}, true
}

// matchExact is fzf's ExactMatchNaive with a linear search: forward, it
// takes the first occurrence whose first rune's bonus is at least
// bonusBoundary, or else the earliest with the highest such bonus;
// backward, the last such occurrence, or else the latest with the
// highest bonus. With boundary it is fzf's ExactMatchBoundary: only
// occurrences that are whole words count, and they score differently.
// kmp is scratch space for the failure function.
func matchExact(t *text, sc *scheme, pat []rune, kmp *[]int32, pos *[]int, forward, boundary bool) (termResult, bool) {
	m := len(pat)
	if m == 0 {
		return termResult{}, true
	}
	if len(t.r) < m {
		return termResult{}, false
	}
	if cap(*kmp) < m {
		*kmp = make([]int32, m)
	}
	fail := (*kmp)[:m]
	fail[0] = 0
	for i, k := 1, int32(0); i < m; i++ {
		for k > 0 && pat[i] != pat[k] {
			k = fail[k-1]
		}
		if pat[i] == pat[k] {
			k++
		}
		fail[i] = k
	}
	best, bestBonus, lastGood := -1, int16(-1), -1
	for i, k := 0, int32(0); i < len(t.r); i++ {
		for k > 0 && t.r[i] != pat[k] {
			k = fail[k-1]
		}
		if t.r[i] == pat[k] {
			k++
		}
		if int(k) == m {
			s := i - m + 1
			if boundary && !atBoundary(t, sc, s, i+1, forward) {
				k = fail[k-1]
				continue
			}
			b := bonusAt(t, sc, s)
			if forward {
				if b > bestBonus {
					best, bestBonus = s, b
				}
				if b >= bonusBoundary {
					break
				}
			} else {
				if b >= bestBonus {
					best, bestBonus = s, b
				}
				if b >= bonusBoundary {
					lastGood = s
				}
			}
			k = fail[k-1]
		}
	}
	if best < 0 {
		return termResult{}, false
	}
	if lastGood >= 0 {
		best = lastGood
	}
	var score int
	if boundary {
		score = boundaryScore(t, sc, best, best+m)
	} else {
		score = calculateScore(t, sc, pat, best, best+m, nil)
	}
	if pos != nil {
		for i := best; i < best+m; i++ {
			*pos = append(*pos, i)
		}
	}
	return termResult{start: best, end: best + m, score: score}, true
}
