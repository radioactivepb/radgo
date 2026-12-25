package fuzzy

import (
	"strings"
	"unicode"
)

// This file is the extended search syntax of fzf v0.76.0 (src/pattern.go,
// MIT licence; read for the rules, see DESIGN.md) and the term kinds only
// it uses.

// rawTerm is one term of an extended pattern before folding.
type rawTerm struct {
	kind termKind
	neg  bool
	text string
}

// parseExtended splits an extended pattern into groups of alternatives,
// as fzf's parseTerms does. exact swaps the meaning of plain and quoted
// terms (Options.Exact). Options.Extended documents the syntax.
func parseExtended(pattern string, exact bool) (groups [][]rawTerm) {
	s := strings.TrimLeft(pattern, " ")
	for strings.HasSuffix(s, " ") && !strings.HasSuffix(s, `\ `) {
		s = s[:len(s)-1]
	}
	// A tab stands for the escaped space while splitting, and a tab
	// that was in the pattern becomes a space too, as in fzf.
	s = strings.ReplaceAll(s, `\ `, "\t")
	var group []rawTerm
	next, afterBar := false, false // start a new group; the last token was "|"
	for _, tok := range strings.Split(s, " ") {
		if tok == "" {
			continue // a run of spaces
		}
		tok = strings.ReplaceAll(tok, "\t", " ")
		if len(group) > 0 && !afterBar && tok == "|" {
			next, afterBar = false, true
			continue
		}
		afterBar = false
		t := rawTerm{kind: termFuzzy, text: tok}
		if exact {
			t.kind = termExact
		}
		if rest, ok := strings.CutPrefix(t.text, "!"); ok {
			t.neg, t.kind, t.text = true, termExact, rest
		}
		if t.text != "$" && strings.HasSuffix(t.text, "$") {
			t.kind, t.text = termSuffix, t.text[:len(t.text)-1]
		}
		switch {
		case len(t.text) > 2 && t.text[0] == '\'' && t.text[len(t.text)-1] == '\'':
			t.kind, t.text = termBoundary, t.text[1:len(t.text)-1]
		case strings.HasPrefix(t.text, "'"):
			// The other way round from a plain term; negated, it
			// is always fuzzy.
			t.kind, t.text = termFuzzy, t.text[1:]
			if !exact && !t.neg {
				t.kind = termExact
			}
		case strings.HasPrefix(t.text, "^"):
			if t.kind == termSuffix {
				t.kind = termEqual
			} else {
				t.kind = termPrefix
			}
			t.text = t.text[1:]
		}
		if t.text == "" {
			continue
		}
		if next {
			groups = append(groups, group)
			group = nil
		}
		group = append(group, t)
		next = true
	}
	if len(group) > 0 {
		groups = append(groups, group)
	}
	return groups
}

// leadingSpace counts the white-space runes the text starts with.
func leadingSpace(t *text) int {
	n := 0
	for n < len(t.c) && t.c[n] == charWhite {
		n++
	}
	return n
}

// trailingSpace counts the white-space runes the text ends with.
func trailingSpace(t *text) int {
	n := 0
	for n < len(t.c) && t.c[len(t.c)-1-n] == charWhite {
		n++
	}
	return n
}

// matchAt scores pat standing at start, or reports that it does not.
func matchAt(t *text, sc *scheme, pat []rune, start int, pos *[]int) (termResult, bool) {
	end := start + len(pat)
	if start < 0 || end > len(t.r) {
		return termResult{}, false
	}
	for i, r := range pat {
		if t.r[start+i] != r {
			return termResult{}, false
		}
	}
	return termResult{start: start, end: end, score: calculateScore(t, sc, pat, start, end, pos)}, true
}

// matchPrefix is fzf's PrefixMatch: the text starts with pat, leading
// white space aside unless pat starts with some.
func matchPrefix(t *text, sc *scheme, pat []rune, pos *[]int) (termResult, bool) {
	start := 0
	if !unicode.IsSpace(pat[0]) {
		start = leadingSpace(t)
	}
	return matchAt(t, sc, pat, start, pos)
}

// matchSuffix is fzf's SuffixMatch: the text ends with pat, trailing
// white space aside unless pat ends with some. The end of a truncated
// text was not read, so nothing is its suffix.
func matchSuffix(t *text, sc *scheme, pat []rune, pos *[]int) (termResult, bool) {
	if t.truncated {
		return termResult{}, false
	}
	end := len(t.r)
	if !unicode.IsSpace(pat[len(pat)-1]) {
		end -= trailingSpace(t)
	}
	return matchAt(t, sc, pat, end-len(pat), pos)
}

// matchEqual is fzf's EqualMatch: the text is pat, surrounding white
// space aside.
func matchEqual(t *text, sc *scheme, pat []rune, pos *[]int) (termResult, bool) {
	if t.truncated {
		return termResult{}, false
	}
	start, end := 0, len(t.r)
	if !unicode.IsSpace(pat[0]) {
		start = leadingSpace(t)
	}
	if !unicode.IsSpace(pat[len(pat)-1]) {
		end -= trailingSpace(t)
	}
	if end-start != len(pat) {
		return termResult{}, false
	}
	r, ok := matchAt(t, sc, pat, start, pos)
	w := int(sc.bonusWhite)
	r.score = (scoreMatch+w)*len(pat) + w
	return r, ok
}

// atBoundary reports whether the text at [start, end) is a whole word
// for a boundary term, as fzf's ExactMatchNaive with a boundary check
// decides it: no letter or number on either side and, at the side the
// search comes from, a word-start bonus.
func atBoundary(t *text, sc *scheme, start, end int, forward bool) bool {
	if start > 0 && t.c[start-1] > charDelimiter || end < len(t.r) && t.c[end] > charDelimiter {
		return false
	}
	bonus := sc.bonusWhite
	switch {
	case forward:
		bonus = bonusAt(t, sc, start)
	case end < len(t.r):
		bonus = bonusAt(t, sc, end)
	}
	return bonus >= bonusBoundary
}

// boundaryScore is fzf's score of a boundary term of m runes at
// [start, end): a word joined by "_" counts for less.
func boundaryScore(t *text, sc *scheme, start, end int) int {
	m := end - start
	b := int(bonusAt(t, sc, start))
	score := b
	deduct := b - bonusBoundary + 1
	if start > 0 && t.r[start-1] == '_' {
		score -= deduct + 1
		deduct = 1
	}
	if end < len(t.r) && t.r[end] == '_' {
		score -= deduct
	}
	return score + scoreMatch*m + int(sc.bonusWhite)*(m+1)
}
