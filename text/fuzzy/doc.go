// Package fuzzy matches and ranks short strings against a typed pattern,
// the way pickers, command palettes, file finders and address-bar
// completion do: "fbr" finds "FooBar.go", the best matches come first,
// and the matched characters can be highlighted.
//
// Matching follows fzf's version 2 algorithm (MIT licence; no code is
// copied; the fzf release compared against is pinned in testdata): the
// pattern must occur in the candidate as a
// subsequence, and a Smith-Waterman-like dynamic program picks the
// alignment with the highest score, where characters score more at word
// starts, camelCase humps, after path separators and in consecutive
// runs, and gaps cost points. The scores are fzf's, so results sort the
// way fzf users expect. The exact model is in [Pattern] and the package
// DESIGN.md.
//
// # Use
//
//	p, err := fuzzy.Compile("fbr", nil)
//	if err != nil { ... } // only ErrTooLarge
//	m := p.NewMatcher()
//	hits := m.Rank(names, &fuzzy.RankOptions{Limit: 50})
//	for _, h := range hits {
//		r, pos, _ := m.MatchPositions(names[h.Index], nil)
//		spans := fuzzy.AppendSpans(nil, names[h.Index], pos)
//		...
//	}
//
// A [Pattern] is immutable and safe for concurrent use. A [Matcher]
// holds the scratch buffers for one goroutine, so matching a candidate
// list allocates nothing per candidate.
//
// # Text
//
// Candidates and patterns are UTF-8; invalid bytes match only
// themselves. Matching is per rune after normalization; positions are
// byte offsets into the original candidate, and [AppendSpans] turns them
// into byte ranges widened to whole grapheme clusters (UAX #29) for
// highlighting. [Case] selects smart, ignore or respect case;
// [Diacritics] selects folding of accents and compatibility forms, with
// the same equivalences as text/fts's DefaultTokenizer ("Café" matches
// "cafe", "ß" matches "ss", "ｆｕｌｌ" matches "full").
//
// # Extended syntax
//
// With [Options.Extended], the pattern is read as fzf's extended search
// syntax: space-separated terms that must all match, with 'exact,
// ^prefix, suffix$, ^equal$, 'boundary', !negation and | for OR. The
// syntax never fails to parse; see [Options.Extended] for the grammar.
//
// # Limits
//
// The dynamic program is O(pattern × candidate). Patterns longer than
// [Options.MaxPatternRunes] fail to compile with [ErrTooLarge]; a
// candidate whose table would exceed [Options.MaxCells] is matched with
// fzf's linear greedy algorithm instead (as fzf itself does), and only
// the first [Options.MaxCandidateBytes] of a candidate are searched. So
// every Match call is bounded in time and memory whatever the input.
//
// # Relation to other packages
//
// text/fts searches an index of documents by words, with typo-tolerant
// word matching (edit distance); text/spell suggests dictionary words.
// This package scores one pattern against many short candidates by
// subsequence, with no index. [Levenshtein], [OSA], [WithinDistance] and
// [JaroWinkler] are the general edit-distance helpers; the other two
// packages keep their own internal ones.
//
// # Status
//
// Experimental: API sketch only; nothing is implemented. Every function
// panics or returns an error saying so. Conformance against fzf --filter
// is planned (see DESIGN.md).
package fuzzy
