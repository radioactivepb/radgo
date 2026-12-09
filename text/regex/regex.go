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
// Patterns and inputs may be hostile. Set BacktrackLimit to bound the time
// of a match. Matching runs on a bytecode machine with an explicit
// backtrack stack on the heap, so it never recurses; a match that needs
// more backtracking state than ErrStackLimit describes fails with it, and
// a pattern that is nested too deeply or is too large is a SyntaxError.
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
type Regexp struct {
	source []uint16
	flags  Flags
	prog   *prog
	pf     *prefilter // nil when every position must be tried
	ncap   int        // capturing groups, excluding group 0
	names  []string   // names[k] is the name of group k+1, or ""

	// BacktrackLimit, if positive, bounds the work of one match attempt;
	// Exec returns ErrBacktrackLimit when it is exceeded. The unit is a
	// backtrack, a loop iteration, or 8 characters consumed by a repeat
	// or back reference.
	BacktrackLimit int

	// SearchLimit, if positive, bounds the total work of one ExecUTF16
	// call over every start position it tries, in the same units as
	// BacktrackLimit; ExecUTF16 returns ErrBacktrackLimit past it. Use it
	// to bound the time of a search over a long input, where each attempt
	// alone stays under BacktrackLimit.
	SearchLimit int
}

// ErrBacktrackLimit is returned when a match exceeds BacktrackLimit.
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
func (re *Regexp) ExecUTF16(input []uint16, lastIndex int) (m *Match, err error) {
	if !re.flags.Global && !re.flags.Sticky || lastIndex < 0 {
		lastIndex = 0 // lastIndex is ToLength of the property: never negative
	}
	if len(input) > 1<<31-2 {
		return nil, ErrStackLimit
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
	st.in, st.limit, st.gpos, st.err = input, re.BacktrackLimit, lastIndex, nil
	st.capLo, st.capHi = 0, len(st.caps)
	total := 0
	for lastIndex <= len(input) {
		if re.pf != nil && !re.flags.Sticky {
			if lastIndex = re.pf.next(input, lastIndex); lastIndex > len(input) {
				break
			}
		}
		st.steps = 0
		if re.SearchLimit > 0 {
			st.limit = re.BacktrackLimit
			if rem := re.SearchLimit - total; st.limit <= 0 || rem < st.limit {
				st.limit = max(rem, 1)
			}
		}
		st.resetCaps()
		st.leadEnd = -1
		if st.run(lastIndex) {
			return &Match{Groups: append([]int(nil), st.caps...), re: re}, nil
		}
		if st.err != nil {
			return nil, st.err
		}
		if re.SearchLimit > 0 {
			total += st.steps
			if total > re.SearchLimit {
				return nil, ErrBacktrackLimit
			}
		}
		if re.flags.Sticky {
			return nil, nil
		}
		if st.leadEnd > lastIndex {
			lastIndex = st.leadEnd
			continue
		}
		lastIndex = advance(input, lastIndex, full)
	}
	return nil, nil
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
func (re *Regexp) FindAllStringSubmatchIndex(s string, n int) [][]int {
	u, idx := encodeWithIndex(s)
	full := re.flags.Unicode || re.flags.UnicodeSets
	g := *re
	g.flags.Global = true
	var out [][]int
	last := 0
	for n < 0 || len(out) < n {
		m, err := g.ExecUTF16(u, last)
		if err != nil || m == nil {
			break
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
