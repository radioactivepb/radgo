package fuzzy

import (
	"errors"
	"fmt"
)

// Limits used when the corresponding [Options] field is zero (or
// negative). They are safe for untrusted input and generous for real
// pickers.
const (
	// DefaultMaxPatternRunes is the longest pattern Compile accepts, in
	// runes of the pattern as given (before any folding). Compile
	// checks it before doing any other work.
	DefaultMaxPatternRunes = 512

	// DefaultMaxTerms is the most terms an extended pattern may have,
	// counting each alternative of an OR group.
	DefaultMaxTerms = 64

	// DefaultMaxCandidateBytes is how much of a candidate is searched:
	// 64 KiB of UTF-8, and at most this many runes after folding.
	DefaultMaxCandidateBytes = 64 << 10

	// DefaultMaxCells is the largest score table, in cells, that the
	// optimal algorithm fills for one fuzzy term: term runes times
	// candidate runes. It equals fzf's own threshold (100 × 1024).
	DefaultMaxCells = 100 * 1024
)

// ErrTooLarge means a pattern has more runes than
// Options.MaxPatternRunes or more terms than Options.MaxTerms, or that
// WithinDistance would exceed DefaultMaxDistanceCells. Errors that wrap
// it are *LimitError values.
var ErrTooLarge = errors.New("fuzzy: input too large")

// ErrInvalidOption means an Options field holds a value that is not one
// of its documented constants (for example Case(7)), or that
// Options.Tiebreak breaks the rules given there. Compile returns it.
var ErrInvalidOption = errors.New("fuzzy: invalid option")

// LimitError reports which limit an input exceeded. It wraps
// ErrTooLarge, so errors.Is(err, ErrTooLarge) is true.
type LimitError struct {
	Limit string // the limit's name, such as "MaxPatternRunes"
	Max   int    // the limit in effect
	Got   int    // the size found; for runes, a lower bound when counting stopped early
}

// Error returns "fuzzy: <Limit> exceeded (<Got> > <Max>)".
func (e *LimitError) Error() string {
	return fmt.Sprintf("fuzzy: %s exceeded (%d > %d)", e.Limit, e.Got, e.Max)
}

// Unwrap returns ErrTooLarge.
func (e *LimitError) Unwrap() error { return ErrTooLarge }

// errUnimplemented is returned by the sketch's stubs that have an error
// result. It wraps errors.ErrUnsupported.
var errUnimplemented = fmt.Errorf("fuzzy: not implemented: %w", errors.ErrUnsupported)

// unimplemented is the panic value of the stubs that have no error result.
const unimplemented = "fuzzy: unimplemented"

// Case says how letter case is compared.
type Case int

// The case modes. Any other value makes Compile fail with
// ErrInvalidOption.
const (
	// CaseSmart ignores case unless the pattern contains an upper-case
	// letter; with Options.Extended the decision is made per term. It
	// is the zero value.
	CaseSmart Case = iota
	// CaseIgnore always ignores case, using Unicode simple case folding.
	CaseIgnore
	// CaseRespect compares case exactly.
	CaseRespect
)

// Diacritics says whether accents and similar marks are folded away
// before comparing, so that "e" also matches "é".
type Diacritics int

// The diacritic modes. Any other value makes Compile fail with
// ErrInvalidOption.
const (
	// DiacriticsSmart folds unless the pattern (or, with
	// Options.Extended, the term) itself contains a rune that folding
	// changes: "cafe" matches "café", but "café" matches only "café".
	// It is the zero value.
	DiacriticsSmart Diacritics = iota
	// DiacriticsFold always folds. Folding maps each rune to its
	// compatibility decomposition, drops combining marks that follow a
	// Latin, Greek or Cyrillic letter, maps ß and ẞ to "ss", ſ to s and
	// final ς to σ, and maps Latin letters with a stroke, bar or hook
	// that have no decomposition to their base letter (ł→l, ø→o, đ→d,
	// ħ→h, ŧ→t, ƀ→b, ɨ→i, ʉ→u, ƶ→z and the rest of that family).
	// Fullwidth and other compatibility forms fold too: "ｆｕｌｌ"
	// matches "full".
	DiacriticsFold
	// DiacriticsRespect does not fold. Pattern and candidate are
	// compared in NFC, so a decomposed "é" in a candidate is one
	// character and does not match "e".
	DiacriticsRespect
)

// Scheme selects which characters count as delimiters and how word
// starts are weighted. The schemes are fzf's.
type Scheme int

// The schemes. Any other value makes Compile fail with
// ErrInvalidOption.
const (
	// SchemeDefault suits general text such as command names and
	// titles. Delimiters are / , : ; |. A word start after white space
	// earns 10, after a delimiter 9, after other punctuation 8; the
	// start of the candidate counts as following white space. Default
	// tie-break: ByLength. It is the zero value.
	SchemeDefault Scheme = iota
	// SchemePath suits file paths. Delimiters are / and \ (on every
	// system). A word start after white space earns 8, after a
	// delimiter 9, after other punctuation 8; the start of the
	// candidate counts as following a delimiter. Default tie-breaks:
	// ByPathname, then ByLength.
	SchemePath
	// SchemeHistory suits command history, where recency (input order)
	// matters most. Delimiters are those of SchemeDefault; every word
	// start earns 8. Default tie-break: none (input order).
	SchemeHistory
)

// Options configure Compile. A nil *Options, like the zero Options,
// means: smart case, smart diacritic folding, SchemeDefault with its
// default tie-breaks, one plain fuzzy term, and the default limits. Compile copies the struct; later
// changes to it do not affect a compiled Pattern.
type Options struct {
	// Case selects case sensitivity. Zero means CaseSmart.
	Case Case

	// Diacritics selects accent folding. Zero means DiacriticsSmart.
	Diacritics Diacritics

	// Scheme selects delimiters, word-start weights and the default
	// tie-breaks. Zero means SchemeDefault.
	Scheme Scheme

	// Tiebreak lists the criteria that order matches of equal score in
	// Matcher.Rank, in order. Nil or empty means the scheme's default
	// (ByLength for SchemeDefault; ByPathname then ByLength for
	// SchemePath; none for SchemeHistory). At most three criteria other
	// than ByIndex may be listed, none twice, and ByIndex only last;
	// otherwise Compile fails with ErrInvalidOption. Input order
	// (ByIndex) always decides last, so a ranking is a total order;
	// []Tiebreak{ByIndex} means "score, then input order". Compile
	// copies the slice.
	Tiebreak []Tiebreak

	// Extended reads the pattern as a list of terms instead of one
	// fuzzy term (this is fzf's "extended search"). Leading spaces and
	// unescaped trailing spaces are removed, then the pattern is split
	// at runs of spaces; "\ " is a literal space inside a term. Each
	// term's form decides how it matches:
	//
	//	abc      fuzzy: a, b, c appear in this order (a subsequence)
	//	'abc     exact: contains "abc"
	//	'abc'    boundary: contains "abc" as a whole word (see below)
	//	^abc     prefix: starts with "abc", ignoring leading white space
	//	abc$     suffix: ends with "abc", ignoring trailing white space
	//	^abc$    equal: is "abc", ignoring surrounding white space
	//	!abc     does not contain "abc"
	//	!^abc    does not start with "abc"
	//	!abc$    does not end with "abc"
	//	!'abc    does not contain a, b, c as a subsequence
	//
	// The prefixes are read in this order: "!" first, then a trailing
	// "$", then "'" or "^". So "'abc$" is an exact term for "abc" (the
	// "$" is dropped, not kept as a suffix), and "'abc'" needs at least
	// three runes including the quotes. A boundary term matches only
	// where the text starts at a word start and ends before white space,
	// punctuation or the end.
	//
	// A term that is only "$" matches a literal "$". A term that is only
	// "!", "^" or "'" is dropped. All remaining terms must match (AND).
	// A "|" term between two terms makes them alternatives of one group:
	// "a | b c" means (a OR b) AND c. A "|" at the start of the pattern,
	// or right after another "|", is a literal fuzzy term "|"; a "|" at
	// the end is dropped. Parsing never fails.
	//
	// When Extended is false the whole pattern, spaces included, is one
	// fuzzy term (or exact, with Exact).
	Extended bool

	// Exact swaps the meaning of plain and quoted terms: "abc" is an
	// exact term and "'abc" a fuzzy one (fzf --exact). Boundary terms
	// are unchanged.
	Exact bool

	// MaxPatternRunes bounds the pattern, in runes as given. Longer
	// patterns make Compile fail with a *LimitError. Zero or negative
	// means DefaultMaxPatternRunes.
	MaxPatternRunes int

	// MaxTerms bounds the number of extended-syntax terms, counting
	// each OR alternative. Zero or negative means DefaultMaxTerms.
	MaxTerms int

	// MaxCandidateBytes bounds how much of each candidate is searched:
	// the first MaxCandidateBytes bytes, cut at a rune boundary, and of
	// those only as many as fold to at most MaxCandidateBytes runes.
	// The rest is ignored and Result.Truncated is set. Zero or negative
	// means DefaultMaxCandidateBytes.
	MaxCandidateBytes int

	// MaxCells bounds the optimal algorithm's table for one fuzzy term,
	// in cells. When term runes × candidate runes exceeds it (counting
	// the candidate's runes before and after folding, whichever is
	// more, over the whole searched candidate), or the term has more
	// than 1000 runes, the term is matched by the greedy algorithm
	// instead and Result.Greedy is set. Zero or negative means
	// DefaultMaxCells.
	MaxCells int
}

// Pattern is a compiled pattern. Create one with Compile; the zero
// Pattern is not usable, and methods on a nil *Pattern panic. A Pattern
// never changes after Compile and is safe for concurrent use by any
// number of goroutines.
type Pattern struct {
	src string
	opt Options
}

// Compile parses pattern and prepares it for matching. opt may be nil
// for the defaults; Compile copies it and keeps nothing that refers to
// it.
//
// Errors: a *LimitError wrapping ErrTooLarge when pattern has more than
// MaxPatternRunes runes (checked before any normalization, so a huge
// pattern costs no folding work) or more than MaxTerms terms; an error
// wrapping ErrInvalidOption for an unknown Case, Diacritics or Scheme
// value or a Tiebreak list that breaks its rules. The pattern text itself never causes an error: every string is
// a valid pattern, and invalid UTF-8 bytes match only the same bytes.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func Compile(pattern string, opt *Options) (*Pattern, error) {
	_ = pattern
	_ = opt
	return nil, errUnimplemented
}

// String returns the pattern text exactly as given to Compile.
func (p *Pattern) String() string { return p.src }

// Empty reports whether the pattern has no terms: it is empty, or (with
// Extended) only spaces and dropped operators. An empty pattern matches
// every candidate with score 0 and no positions, and Rank returns
// candidates in input order.
//
// Not implemented yet: it panics with "fuzzy: unimplemented".
func (p *Pattern) Empty() bool { panic(unimplemented) }

// Refines reports whether every candidate that p matches is certain to
// be matched by prev, so a picker can filter prev's hits instead of the
// whole list when the user types more. It returns true only when p and
// prev were compiled with equal Options, each term resolved to the same
// case and diacritic mode, and either
//
//   - neither is extended and prev's text is a prefix of p's text, or
//   - both are extended, prev has no more groups than p, every group of
//     prev except the last is identical to p's group at the same place,
//     and prev's last group is identical to p's or is a single
//     non-negated fuzzy, exact or prefix term whose text is a prefix of
//     the text of p's single term of the same kind at that place.
//
// Suffix, equal, boundary and negated terms, and OR groups, never
// extend; they must be identical. It returns false for a nil prev and
// may return false where refining would in fact be safe.
//
// Not implemented yet: it panics with "fuzzy: unimplemented".
func (p *Pattern) Refines(prev *Pattern) bool { panic(unimplemented) }

// Match reports whether candidate matches p and with what score. It
// uses an internal pool of Matchers, so it is safe for concurrent use,
// but in a loop over many candidates a Matcher (or Rank) is faster.
// candidate is not retained.
//
// Not implemented yet: it panics with "fuzzy: unimplemented".
func (p *Pattern) Match(candidate string) (Result, bool) { panic(unimplemented) }

// Result describes one match.
type Result struct {
	// Score says how good the match is; higher is better. It is the sum
	// of the scores of the pattern's terms, clamped to 0..65535. A term
	// of m runes scores at most 26m+10 (a boundary term at most 26m+20)
	// under any scheme, and a negated term scores 0. Each matched
	// rune contributes 16 plus its bonus, and gaps subtract, so dividing
	// Score by the bound for the pattern gives a rough quality between
	// 0 and 1 for mixing with other signals such as visit counts.
	// Scores are comparable only between candidates matched against
	// the same Pattern.
	Score int

	// Truncated reports that the candidate was longer than
	// Options.MaxCandidateBytes and only its beginning was searched.
	Truncated bool

	// Greedy reports that at least one fuzzy term was too large for
	// Options.MaxCells and was matched by the greedy algorithm, whose
	// score and positions may differ from the optimal ones.
	Greedy bool
}
