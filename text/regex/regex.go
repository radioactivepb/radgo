// Package regex implements ECMAScript (JavaScript) regular expressions:
// the RegExp pattern syntax and matching semantics of ECMA-262, including
// Annex B web-compatibility syntax, named groups (with duplicates in
// different alternatives), lookbehind, modifiers such as (?i:...), the
// u and v flags with Unicode 18 property escapes, set operations, \q{}
// string literals and the emoji properties of strings (\p{RGI_Emoji}).
//
// Matching is backtracking, as JavaScript requires (backreferences and
// lookaround are supported); it is not linear-time like the standard
// library's regexp. Input and pattern are UTF-16, as in a JavaScript
// engine; the *String helpers accept UTF-8 and convert offsets.
//
// Patterns and inputs may be hostile. Matching is bounded by default: a
// Regexp's BacktrackLimit and SearchLimit default to work budgets that
// grow with the input (see DefaultBacktrackLimit and DefaultSearchLimit),
// so a catastrophic pattern such as (a+)+$ stops with ErrBacktrackLimit
// instead of running for exponential time; set Regexp.Unbounded to turn
// the budgets off, as a JavaScript engine must. Matching runs on a
// bytecode machine with an explicit backtrack stack on the heap, so it
// never recurses; a match that needs more backtracking state than
// ErrStackLimit describes fails with it, and a pattern that is nested too
// deeply or is too large is a SyntaxError.
//
// CompileOniguruma accepts Oniguruma's syntax instead, as TextMate grammars
// and Ruby write it, and compiles it to the same matcher.
package regex

import (
	"errors"
	"unicode/utf16"
	"unicode/utf8"
)

// Regexp is a compiled ECMAScript regular expression.
//
// A Regexp is safe for concurrent use by multiple goroutines; do not
// change BacktrackLimit, SearchLimit or Unbounded while it is matching.
type Regexp struct {
	source []uint16
	flags  Flags
	prog   *prog
	pf     *prefilter // nil when every position must be tried
	ncap   int        // capturing groups, excluding group 0
	names  []string   // names[k] is the name of group k+1, or ""

	// BacktrackLimit bounds the work of one match attempt (one start
	// position), counted in steps (a backtrack, a loop iteration, or 8
	// characters consumed by a repeat or back reference); ExecUTF16
	// returns ErrBacktrackLimit when it is exceeded. Zero (or a negative
	// value) means DefaultBacktrackLimit plus 16 steps per UTF-16 code
	// unit of the input. The search as a whole is also bounded by SearchLimit,
	// whose default applies when only BacktrackLimit is set.
	//
	// Before v0.5.0 zero meant no limit; set Unbounded for that.
	BacktrackLimit int

	// SearchLimit bounds the total work of one ExecUTF16 call over every
	// start position it tries, in the same units as BacktrackLimit;
	// ExecUTF16 returns ErrBacktrackLimit past it. It bounds the time of
	// a search over a long input, where each attempt alone stays under
	// BacktrackLimit. FindAllStringSubmatchIndex shares one such budget
	// across all the matches it finds. Zero (or a negative value) means
	// DefaultSearchLimit plus 1024 steps per UTF-16 code unit of the
	// input.
	//
	// Before v0.5.0 zero meant no limit; set Unbounded for that.
	SearchLimit int

	// Unbounded turns BacktrackLimit and SearchLimit off, whatever their
	// values, so that matching may take exponential time, as a
	// JavaScript engine requires. Only memory is then bounded, by
	// ErrStackLimit. Leave it false for untrusted patterns or input.
	Unbounded bool
}

// The default work budgets, in backtracking steps: one step is one
// backtrack or one iteration of a repeated group, and in the worst case
// the matcher runs about 35 million steps a second (measured on one
// x86-64 server core in 2026).
// A zero Regexp.BacktrackLimit means DefaultBacktrackLimit plus 16 steps
// per code unit of the input, and a zero Regexp.SearchLimit means
// DefaultSearchLimit plus 1024 steps per code unit, so the time of a
// match grows at most linearly with the input instead of exponentially.
// At about 35 million steps a second that is, in the worst case, roughly
// 0.5 s plus 30 s per MB of hostile input for one search (the search
// allowance, 1024 steps per code unit, dominates); a caller that needs a
// tighter bound sets SearchLimit, and a caller that needs no bound (a
// JavaScript engine) sets Unbounded.
//
// The budgets were chosen against this package's tests and 114,579
// searches of the 15,105 patterns in the npm tm-grammars TextMate
// grammars (checked against vscode-oniguruma): the most work any of
// those took was 3,753 steps for one attempt and 26,332 for one search.
// The largest legitimate work in the tests, a lazy loop over 4 million
// characters, a repeated group over a million and a million-way
// alternation, takes 1 to 4 million steps, at most a quarter of the
// default for its input.
const (
	DefaultBacktrackLimit = 1 << 22 // about 4.2 million steps, 0.1 s
	DefaultSearchLimit    = 1 << 24 // about 16.8 million steps, 0.5 s
)

// Steps allowed per code unit of input on top of the default budgets.
const (
	backtrackPerUnit = 16
	searchPerUnit    = 1024
)

// budget returns base plus perUnit steps for each of n code units,
// capped at the largest int (on 32-bit platforms the product overflows).
func budget(base, perUnit, n int) int {
	const maxInt = int(^uint(0) >> 1)
	if n > (maxInt-base)/perUnit {
		return maxInt
	}
	return base + perUnit*n
}

// limits returns the work budgets for one attempt and for one search over
// n code units; zero means unlimited.
func (re *Regexp) limits(n int) (attempt, search int) {
	if re.Unbounded {
		return 0, 0
	}
	attempt, search = re.BacktrackLimit, re.SearchLimit
	if attempt <= 0 {
		attempt = budget(DefaultBacktrackLimit, backtrackPerUnit, n)
	}
	if search <= 0 {
		search = budget(DefaultSearchLimit, searchPerUnit, n)
	}
	return attempt, search
}

// ErrBacktrackLimit is returned when a match exceeds BacktrackLimit or a
// search exceeds SearchLimit, including their defaults.
var ErrBacktrackLimit = errors.New("regex: backtracking limit exceeded")

var errBacktrackLimit = ErrBacktrackLimit

// ErrStackLimit is returned when a match needs more backtracking state
// than the matcher allows (16 million entries, 256 MB), for example
// (?:a|b)* over several million characters, or when the input is longer
// than 2^31-2 code units.
var ErrStackLimit = errors.New("regex: match nests too deeply")

var errStackLimit = ErrStackLimit

// Compile compiles a pattern given as UTF-8 with a flags string.
func Compile(pattern, flags string) (*Regexp, error) {
	return CompileUTF16(utf16.Encode([]rune(pattern)), flags)
}

// MustCompile is Compile that panics on error.
func MustCompile(pattern, flags string) *Regexp {
	re, err := Compile(pattern, flags)
	if err != nil {
		panic(err)
	}
	return re
}

// CompileUTF16 compiles a pattern given as UTF-16 code units, which may
// include lone surrogates.
func CompileUTF16(pattern []uint16, flags string) (*Regexp, error) {
	f, err := ParseFlags(flags)
	if err != nil {
		return nil, err
	}
	n, ps, err := parse(pattern, f)
	if err != nil {
		return nil, err
	}
	cx := ctx{icase: f.IgnoreCase, multiline: f.Multiline, dotAll: f.DotAll,
		unicode: f.Unicode || f.UnicodeSets, dir: 1}
	p, err := compileProg(n, cx, ps.ncap)
	if err != nil {
		return nil, err
	}
	return &Regexp{source: append([]uint16(nil), pattern...), flags: f, prog: p, pf: newPrefilter(n, cx),
		ncap: ps.ncap, names: ps.names}, nil
}

// Flags returns the flags the expression was compiled with.
func (re *Regexp) Flags() Flags { return re.flags }

// Source returns the pattern as UTF-8 (lone surrogates become U+FFFD).
func (re *Regexp) Source() string { return string(utf16.Decode(re.source)) }

// NumGroups returns the number of capturing groups.
func (re *Regexp) NumGroups() int { return re.ncap }

// GroupNames returns the name of each capturing group (index 0 is group
// 1), with "" for unnamed groups. Duplicate names appear more than once.
func (re *Regexp) GroupNames() []string { return re.names }

// Match is the result of a successful match. Indices are UTF-16 code unit
// offsets into the input.
type Match struct {
	// Groups holds start and end pairs for group 0 (the whole match) and
	// each capturing group; -1, -1 for groups that did not participate.
	Groups []int
	re     *Regexp
}

// Index returns the start of the match.
func (m *Match) Index() int { return m.Groups[0] }

// End returns the end of the match (the new lastIndex for g and y).
func (m *Match) End() int { return m.Groups[1] }

// Group returns the start and end of group k, or -1, -1.
func (m *Match) Group(k int) (int, int) { return m.Groups[2*k], m.Groups[2*k+1] }

// Named returns the span of the named group that participated in the
// match, or -1, -1.
func (m *Match) Named(name string) (int, int) {
	s, e := -1, -1
	for k, n := range m.re.names {
		if n == name {
			if gs, ge := m.Group(k + 1); gs >= 0 {
				return gs, ge
			}
		}
	}
	return s, e
}

// ExecUTF16 runs the expression on input as RegExpBuiltinExec does:
// matching starts at lastIndex when the g or y flag is set and at 0
// otherwise, and with y only a match starting at lastIndex counts. It
// returns nil when there is no match.
//
// The work is bounded by BacktrackLimit and SearchLimit (or their
// defaults) unless Unbounded is set; past them ExecUTF16 returns
// ErrBacktrackLimit and no match. Every other matching method runs
// through ExecUTF16 and has the same bounds.
func (re *Regexp) ExecUTF16(input []uint16, lastIndex int) (m *Match, err error) {
	if !re.flags.Global && !re.flags.Sticky || lastIndex < 0 {
		lastIndex = 0 // lastIndex is ToLength of the property: never negative
	}
	if len(input) > 1<<31-2 {
		return nil, ErrStackLimit
	}
	attempt, search := re.limits(len(input))
	m, _, err = re.exec(input, lastIndex, attempt, search)
	return m, err
}

// exec is ExecUTF16 with the budgets given (zero means unlimited); it also
// returns the steps it used.
func (re *Regexp) exec(input []uint16, lastIndex, attempt, search int) (m *Match, total int, err error) {
	if !re.flags.Global && !re.flags.Sticky {
		lastIndex = 0
	}
	full := re.flags.Unicode || re.flags.UnicodeSets
	// With u or v the input is a sequence of code points, and matching
	// starts at the code point that contains element lastIndex: an index
	// in the middle of a surrogate pair means the start of that pair.
	if full && lastIndex > 0 && lastIndex < len(input) &&
		utf16.IsSurrogate(rune(input[lastIndex])) && input[lastIndex]&0xfc00 == 0xdc00 &&
		input[lastIndex-1]&0xfc00 == 0xd800 {
		lastIndex--
	}
	st := re.prog.getVM(2 * (re.ncap + 1))
	defer re.prog.putVM(st)
	st.in, st.limit, st.gpos, st.err = input, attempt, lastIndex, nil
	st.capLo, st.capHi = 0, len(st.caps)
	for lastIndex <= len(input) {
		if re.pf != nil && !re.flags.Sticky {
			if lastIndex = re.pf.next(input, lastIndex); lastIndex > len(input) {
				break
			}
		}
		st.steps = 0
		if search > 0 {
			st.limit = attempt
			if rem := search - total; st.limit <= 0 || rem < st.limit {
				st.limit = max(rem, 1)
			}
		}
		st.resetCaps()
		st.leadEnd = -1
		ok := st.run(lastIndex)
		total += st.steps
		if ok {
			return &Match{Groups: append([]int(nil), st.caps...), re: re}, total, nil
		}
		if st.err != nil {
			return nil, total, st.err
		}
		if search > 0 && total > search {
			return nil, total, ErrBacktrackLimit
		}
		if re.flags.Sticky {
			return nil, total, nil
		}
		if st.leadEnd > lastIndex {
			lastIndex = st.leadEnd
			continue
		}
		lastIndex = advance(input, lastIndex, full)
	}
	return nil, total, nil
}

// advance implements AdvanceStringIndex.
func advance(in []uint16, i int, unicode bool) int {
	if !unicode || i+1 >= len(in) {
		return i + 1
	}
	if in[i] >= 0xD800 && in[i] <= 0xDBFF && in[i+1] >= 0xDC00 && in[i+1] <= 0xDFFF {
		return i + 2
	}
	return i + 1
}

func encodeWithIndex(s string) ([]uint16, []int) {
	u := make([]uint16, 0, len(s))
	idx := make([]int, 0, len(s)+1)
	for i, r := range s {
		if r == utf8.RuneError {
			if _, n := utf8.DecodeRuneInString(s[i:]); n == 1 {
				// Invalid byte: one U+FFFD unit standing for one byte.
				u = append(u, 0xFFFD)
				idx = append(idx, i)
				continue
			}
		}
		if r >= 0x10000 {
			a, b := utf16.EncodeRune(r)
			u = append(u, uint16(a), uint16(b))
			idx = append(idx, i, i)
		} else {
			u = append(u, uint16(r))
			idx = append(idx, i)
		}
	}
	idx = append(idx, len(s))
	return u, idx
}

// FindStringSubmatchIndex returns byte offsets of the first match in s and
// its groups (-1 for groups that did not participate), or nil. The g and
// y flags are ignored except that y anchors the match at the start.
//
// Like the other *String helpers it reports a match that ran into
// BacktrackLimit or the stack limit as no match; use ExecUTF16 where the
// difference matters.
func (re *Regexp) FindStringSubmatchIndex(s string) []int {
	u, idx := encodeWithIndex(s)
	m, err := re.ExecUTF16(u, 0)
	if err != nil || m == nil {
		return nil
	}
	out := make([]int, len(m.Groups))
	for k, v := range m.Groups {
		if v < 0 {
			out[k] = -1
		} else {
			out[k] = idx[v]
		}
	}
	return out
}

// FindStringSubmatch returns the text of the first match and its groups
// ("" for groups that did not participate), or nil.
func (re *Regexp) FindStringSubmatch(s string) []string {
	loc := re.FindStringSubmatchIndex(s)
	if loc == nil {
		return nil
	}
	out := make([]string, len(loc)/2)
	for k := range out {
		if loc[2*k] >= 0 {
			out[k] = s[loc[2*k]:loc[2*k+1]]
		}
	}
	return out
}

// FindStringIndex returns the byte span of the first match, or nil.
func (re *Regexp) FindStringIndex(s string) []int {
	loc := re.FindStringSubmatchIndex(s)
	if loc == nil {
		return nil
	}
	return loc[:2]
}

// MatchString reports whether s contains a match.
func (re *Regexp) MatchString(s string) bool { return re.FindStringIndex(s) != nil }

// FindAllStringSubmatchIndex returns every match, as String.prototype.matchAll
// would find them (empty matches advance by one character).
//
// All the searches together share one SearchLimit budget, so the whole
// call is bounded as one ExecUTF16 call is. When a limit stops it, it
// returns the matches found before that.
func (re *Regexp) FindAllStringSubmatchIndex(s string, n int) [][]int {
	u, idx := encodeWithIndex(s)
	if len(u) > 1<<31-2 {
		return nil
	}
	full := re.flags.Unicode || re.flags.UnicodeSets
	g := *re
	g.flags.Global = true
	attempt, search := re.limits(len(u))
	var out [][]int
	last := 0
	for n < 0 || len(out) < n {
		m, used, err := g.exec(u, last, attempt, search)
		if err != nil || m == nil {
			break
		}
		if search > 0 {
			// Keep at least one step so that the budget stays on.
			search = max(search-used, 1)
		}
		loc := make([]int, len(m.Groups))
		for k, v := range m.Groups {
			if v < 0 {
				loc[k] = -1
			} else {
				loc[k] = idx[v]
			}
		}
		out = append(out, loc)
		last = m.End()
		if m.End() == m.Index() {
			last = advance(u, last, full)
		}
		if last > len(u) {
			break
		}
	}
	return out
}
