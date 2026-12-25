// Package fuzzy finds and ranks the strings that match what a person
// is typing, the way pickers, command palettes, file finders and
// address-bar completion do: typing "fbr" finds "FooBar.go" and
// "src/foo_bar.go", the best matches come first, and the matched
// characters can be highlighted.
//
// A candidate matches when the pattern's characters appear in it in
// order, not necessarily next to each other (the pattern is a
// subsequence of the candidate). Each match gets a score: characters
// that start a word, start a camelCase hump, follow a path separator or
// continue a run of matched characters earn more, and skipped
// characters cost a little. The scoring is that of fzf, the
// command-line fuzzy finder (its "version 2" algorithm, release
// v0.76.0), so results sort the way fzf users expect. Options.Extended
// reads fzf's search syntax: several words, "^start", "end$", "'exact"
// and "!not".
//
// # Quick start
//
//	names := []string{"src/foo_bar.go", "FooBar.go", "readme.md"}
//	p, err := fuzzy.Compile("fbr", nil) // nil: default options
//	if err != nil {
//		return err // only for over-long patterns or bad options
//	}
//	m := p.NewMatcher()
//	hits, _ := m.Rank(names, &fuzzy.RankOptions{Limit: 20})
//	for _, h := range hits {
//		name := names[h.Index]
//		_, pos, _ := m.MatchPositions(name, nil)
//		fmt.Println(h.Score, name, fuzzy.AppendSpans(nil, name, pos))
//	}
//	// 68 FooBar.go [{0 1} {3 4} {5 6}]
//	// 66 src/foo_bar.go [{4 5} {8 9} {10 11}]
//
// "readme.md" does not match: it has no f. Score 68 for "FooBar.go" is
// 36 for the F (16 for any match, plus 2 × 10 because it starts the
// text and is the first pattern character), minus 4 for skipping "oo",
// 23 for the B (16 + 7 for a camelCase hump), minus 3 for skipping "a",
// and 16 for the r. Positions are byte offsets; spans are byte ranges
// to highlight.
//
// # When to use something else
//
//   - A literal search (the text contains exactly what was typed) needs
//     no scoring: use strings.Contains, strings.HasPrefix or
//     strings.EqualFold.
//   - Searching documents by words, with relevance ranking over large
//     texts and typo-tolerant words, is text/fts. This package scores
//     short strings one by one and keeps no index.
//   - There is no index here: every Rank call looks at every candidate.
//     That is fast for thousands to tens of thousands of short strings
//     per keystroke; for 100,000 or more, narrow the list first (by
//     prefix, recency or an index of your own), or filter the previous
//     hits when Pattern.Refines allows. The cost grows with candidate
//     length times pattern length, up to MaxCells per candidate and
//     fuzzy term: 20,000 candidates of 1,000 bytes against a 100-rune
//     pattern take seconds, not milliseconds. Use RankContext to stop a
//     ranking that is no longer wanted.
//   - Spelling suggestions for misspelled words come from text/spell.
//   - Patterns with alternatives, character classes or captures are
//     regular expressions: text/regex or the standard regexp.
//
// # Choosing
//
// Pattern.Match, Matcher or Rank:
//
//   - Pattern.Match for an occasional single check; it is safe from any
//     goroutine.
//   - Matcher.Match in a loop of your own; it reuses buffers and
//     allocates nothing per candidate. One Matcher per goroutine.
//   - Matcher.Rank or RankFunc to get a sorted, limited list. Compute
//     positions with MatchPositions only for the hits you display.
//
// Options:
//
//   - Scheme: SchemeDefault for names, commands and titles; SchemePath
//     for file paths (it prefers matches in the file name);
//     SchemeHistory for history lists already in recency order.
//   - Case: CaseSmart (default) ignores case until the user types an
//     upper-case letter. CaseIgnore or CaseRespect force one way.
//   - Diacritics: DiacriticsSmart (default) lets "cafe" match "café"
//     until the user types an accent. DiacriticsFold always folds,
//     DiacriticsRespect never does.
//   - Extended: for a search box that should accept several words and
//     operators ("^src .go$ !test"); see Options.Extended for the
//     syntax. Leave it off when spaces are part of what people type.
//
// # Scoring
//
// The score of a fuzzy term is computed as follows (all values are
// those of SchemeDefault; Scheme lists the others).
//
// Every candidate rune has a class: white space, delimiter (see
// Scheme), other non-word (punctuation, symbols), lower-case letter,
// upper-case letter, other letter (such as CJK), or number. Classes
// come from the original rune, so camelCase is seen even when case is
// ignored. The rune before the candidate counts as white space (as a
// delimiter under SchemePath). A rune's bonus depends on its class and
// the previous rune's class:
//
//   - any rune but white space, after white space: 10; after a
//     delimiter: 9; after other non-word: 8 (word starts);
//   - otherwise, upper after lower, or number after non-number: 7
//     (camelCase and letter-to-digit humps);
//   - otherwise a non-word or delimiter rune: 8; a white-space rune:
//     10;
//   - otherwise 0.
//
// A matched rune scores 16 plus its bonus; the first pattern rune's
// bonus counts twice. In a run of consecutively matched runes, a rune's
// bonus is raised to at least 4 and at least the bonus of the run's
// first rune, except that a rune whose own bonus is 8 or more and
// larger than the first rune's starts a new run. Between matched runes,
// the first skipped rune costs 3 and each further one 1.
//
// The best alignment is found by a table (dynamic programming) over
// pattern runes × candidate runes: a cell holds the best score with the
// pattern rune matched at or before that candidate rune, never below 0,
// and the length of the consecutive run that led there. If continuing a
// run would score less than skipping, the run's raised bonus is not
// used. The table keeps one run length per cell, so this is fzf's
// heuristic and not an exhaustive search. Among equally good ends the
// earliest wins. Runes before the first and after the last match cost
// nothing.
//
// When the table would be too large (Options.MaxCells) the greedy
// algorithm is used instead: find the first occurrence of the pattern
// as a subsequence, then shrink it from the end backwards, and score
// that window with the rules above. It finds a match exactly when the
// table does, but may score and place it differently.
//
// The search direction follows fzf: when the effective tie-breaks put
// ByEnd or ByPathname before ByBegin (SchemePath's default does), ties
// go to the latest end instead of the earliest, the greedy algorithm
// searches from the end, and an exact term takes the last occurrence
// that qualifies. With ByChunk or ByPathname, the match start used for
// tie-breaking is that of the traced alignment rather than the first
// occurrence of the first rune. Match and MatchPositions use the
// Pattern's tie-breaks (Options.Tiebreak or the scheme's); Rank uses
// RankOptions.Tiebreak when given, so its scores can then differ from
// Match's.
//
// The other term kinds of Options.Extended (and Options.Exact) score as
// follows. An exact term
// takes the first occurrence whose first rune's bonus is 8 or more, or
// failing that the earliest occurrence with the highest first-rune bonus
// (at the very start of the candidate that bonus is 10, or 8 under
// SchemePath and SchemeHistory), and scores it with the rules above.
// Prefix and suffix terms score their matched text the same way, after
// skipping white space at that end unless the term has some there. An
// equal term scores 26m+10 for m runes (24m+8 under SchemePath and
// SchemeHistory). A boundary term of m runes scores 16m + w(m+1) + b,
// where w is the white-space word-start bonus (10, or 8 under
// SchemePath and SchemeHistory) and b its first rune's bonus, lowered
// by b−7 if the rune after the match is "_", or by b−6 if the rune
// before is "_" (and by 1 more if the rune after is "_" too); so "foo"
// scores 98 in "x foo y", 95 in "x foo_bar" and 94 in "a_foo bar" (in
// SchemeDefault). A negated term scores 0. A term set joined by "|" tries
// its alternatives in order: the first non-negated alternative that
// matches ends the group with its score; a negated alternative that
// holds satisfies the group with score 0 but later alternatives are
// still tried and the first that matches adds its score. The pattern's
// score is the sum over its groups, clamped to 0..65535.
//
// # Text
//
// Candidates and patterns are UTF-8 strings. Matching compares runes
// (Unicode code points) after case and diacritic folding (see Case and
// Diacritics); one candidate rune may fold to several ("ß" to "ss") or,
// for a combining accent, to none. Invalid UTF-8 bytes match only the
// same bytes. Positions are byte offsets of the start of original
// runes, and AppendSpans widens them to whole user-perceived characters
// for display.
//
// # Limits
//
// Patterns longer than Options.MaxPatternRunes, or with more than
// Options.MaxTerms terms, fail to compile with ErrTooLarge. Only the
// first Options.MaxCandidateBytes of a candidate are searched, and
// fuzzy terms whose table would exceed Options.MaxCells use the greedy
// algorithm. So each match takes bounded time and memory whatever the
// input; the bound is given on Matcher. A zero limit means its default
// and a negative one means no limit, which gives up that bound.
//
// # Concurrency
//
// Compile and AppendSpans are safe for concurrent use, as are all
// methods of Pattern. A Matcher is for one goroutine at a time. The
// package has no global state.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Which candidates match follows the syntax
// documented here and will not change; scores, and so the order of
// hits, are fzf v0.76.0's and may change in a later release as fzf's
// do, so don't store a score or compare it with a fixed number.
//
// Checked against fzf v0.76.0: every term kind in the three schemes and
// both search directions, plain and extended patterns, and the order of
// Rank under each tie-break (see DESIGN.md for where folding differs on
// purpose).
package fuzzy
