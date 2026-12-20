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
// instead of running for exponential time; set both limits to a negative
// value to turn the budgets off, as a JavaScript engine must. Every
// instruction the matcher runs counts against them, so a step costs
// about the same time whatever the pattern, even one with tens of
// thousands of groups. FindAllStringSubmatchIndex also bounds the size of
// its result by default (ResultLimit), since every match holds two ints
// for each group.
//
// Only ExecUTF16, AppendExecUTF16 and AppendExecUTF16Steps report a
// stopped match, as ErrBacktrackLimit or ErrStackLimit. The *String helpers (MatchString,
// FindString..., FindAllStringSubmatchIndex) report it as no match, so
// a hostile pattern or input can turn a match into a silent non-match:
// do not use them as an allow or deny filter on untrusted data (a deny
// list that matches nothing lets everything through); use ExecUTF16 and
// treat an error as a failure.
//
// Matching runs on a
// bytecode machine with an explicit backtrack stack on the heap, so it
// never recurses; a match that needs more backtracking state than
// ErrStackLimit describes fails with it, and a pattern that is nested too
// deeply or is too large is a SyntaxError. A pattern with more than
// DefaultMaxCaptureGroups capture groups or DefaultMaxBackreferences
// backreferences is a SyntaxError that wraps ErrTooLarge. Compiling is
// linear in the number of groups and backreferences, named or not.
//
// CompileOniguruma accepts Oniguruma's syntax instead, as TextMate grammars
// and Ruby write it, and compiles it to the same matcher.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package regex

import (
	"errors"
	"unicode/utf16"
	"unicode/utf8"
)

// Regexp is a compiled ECMAScript regular expression.
//
// A Regexp is safe for concurrent use by multiple goroutines; do not
// change BacktrackLimit, SearchLimit or ResultLimit while it is matching.
type Regexp struct {
	source []uint16
	flags  Flags
	prog   *prog
	pf     *prefilter // nil when every position must be tried
	ncap   int        // capturing groups, excluding group 0
	names  []string   // names[k] is the name of group k+1, or ""
	// gOnly: every match begins with \G, so only the position the search
	// starts at can match and a failed attempt there ends the search.
	gOnly bool

	// BacktrackLimit bounds the work of one match attempt (one start
	// position), counted in steps: a step is a backtrack, a loop
	// iteration, 4 instructions run, 8 characters consumed by a repeat or
	// back reference or compared in a literal, or 16 capture slots
	// cleared or saved; ExecUTF16 returns ErrBacktrackLimit when it is
	// exceeded.
	//
	// Zero means the default budget: DefaultBacktrackLimit plus k steps
	// per UTF-16 code unit of the input, where k is the size of the
	// compiled pattern in instructions, at least 64 and at most 1024. A
	// negative value means no limit on one attempt. The search as a
	// whole is still bounded by SearchLimit.
	//
	// Before v0.5.0 zero meant no limit; a negative value now does.
	BacktrackLimit int

	// SearchLimit bounds the total work of one ExecUTF16 call over every
	// start position it tries, in the same units as BacktrackLimit;
	// ExecUTF16 returns ErrBacktrackLimit past it. It bounds the time of
	// a search over a long input, where each attempt alone stays under
	// BacktrackLimit. FindAllStringSubmatchIndex shares one such budget
	// across all the matches it finds.
	//
	// Zero means the default budget: DefaultSearchLimit plus the same k
	// steps per code unit as BacktrackLimit. A negative value means no
	// limit on the search. To turn every bound off, as a JavaScript
	// engine must, set both limits to a negative value; only memory is
	// then bounded, by ErrStackLimit.
	//
	// Before v0.5.0 zero meant no limit; a negative value now does.
	SearchLimit int

	// ResultLimit bounds the size of what one FindAllStringSubmatchIndex
	// call returns, counted in ints: each match holds 2*(NumGroups()+1).
	// The call stops before a match that would pass it and returns the
	// matches found until then, as it does when SearchLimit stops it.
	// Without it a pattern with many groups could make the result
	// thousands of times larger than the input: 65,536 groups take 1 MB
	// a match.
	//
	// Zero means the default: DefaultResultLimit plus, per UTF-16 code
	// unit of the input, 2*(NumGroups()+1) ints or
	// DefaultMaxResultPerUnit, whichever is less. A search finds at most
	// one match per code unit, plus one, so the default never stops a
	// pattern with up to 127 groups, whatever the input; past that it
	// keeps the result within DefaultMaxResultPerUnit ints per code unit
	// of input. A negative value means no limit.
	ResultLimit int
}

// The default work budgets, in steps (see Regexp.BacktrackLimit). A zero
// limit means the constant here plus k steps per code unit of input,
// where k is the compiled pattern's size in instructions clamped to
// [64, 1024], so the time of a match grows at most linearly with the
// input instead of exponentially, and a larger pattern, which does more
// work per character, gets a larger allowance.
//
// In the worst case the matcher runs 17 to 35 million steps a second
// (measured on one x86-64 server core in 2026, patterns with 65,536
// groups included now that every instruction and capture slot counts,
// and input outside ASCII now that a character test there is charged
// for its cost: a call, plus a binary search over a large class),
// so a hostile pattern and input can take up to about 1 s plus 60 s per
// MB of input for one search with a pattern of 1024 instructions or
// more, and about 1 s plus 4 s per MB with a pattern under 64
// instructions. A caller that needs a
// tighter bound sets the limits.
//
// The budgets were chosen against this package's tests and 114,579
// searches of the 15,105 patterns in the npm tm-grammars TextMate
// grammars (checked against vscode-oniguruma): the most work any of
// those took was 3,753 steps for one attempt and 26,332 for one search,
// under 1/1000 of their budgets. Those figures were measured before
// instructions, literal characters and capture slots counted as work;
// with them, the most work for one attempt in this repository's
// text/highlight tests is about 5,100 steps, 0.12% of
// DefaultBacktrackLimit. The
// largest legitimate work in the tests, 20,000 iterations of a lookahead
// with 300 groups, takes 21.8 million steps, 88% of its budget; a lazy
// loop over 4 million characters, a repeated group over a million and a
// million-way alternation use at most 40%.
const (
	DefaultBacktrackLimit = 1 << 22 // about 4.2 million steps, 0.1 to 0.25 s
	DefaultSearchLimit    = 1 << 24 // about 16.8 million steps, 0.5 to 1 s
)

// The default Regexp.ResultLimit is DefaultResultLimit ints plus, for
// each code unit of input, the ints of one match (2*(NumGroups()+1)) up
// to DefaultMaxResultPerUnit.
//
// DefaultResultLimit (32 MiB on 64-bit platforms) is what any pattern
// may return on a short input. DefaultMaxResultPerUnit (2 KiB per code
// unit on 64-bit) is the most the result may grow per code unit beyond
// it: it holds a match at every code unit of a pattern with up to 127
// groups, more than lexers and TextMate grammars use (a 40-group lexer
// alternation over 1 MB with a match every 4 bytes returns all 250,000
// matches, 164 MB), while a|(b)|(b)|... with 65,536 groups over 500 bytes
// (security R5: 503 MiB before the limit) gets a limit of 33 MiB and
// keeps 32 matches, 32 MiB.
const (
	DefaultResultLimit      = 1 << 22
	DefaultMaxResultPerUnit = 256
)

// resultLimit returns the ResultLimit for n code units of input, or -1
// for no limit.
func (re *Regexp) resultLimit(n int) int {
	switch {
	case re.ResultLimit < 0:
		return -1
	case re.ResultLimit > 0:
		return re.ResultLimit
	}
	return budget(DefaultResultLimit, min(2*(re.ncap+1), DefaultMaxResultPerUnit), n)
}

// The most capture groups and backreferences a pattern may have, for
// Compile, CompileUTF16 and CompileOniguruma; past either, compiling fails
// with a *SyntaxError that wraps ErrTooLarge. Every group costs memory in
// each match, so the group limit is V8's (1<<16), which no real pattern
// comes near; the backreference limit is the same. They are fixed for
// now: the compile functions take no option to change them.
const (
	DefaultMaxCaptureGroups  = 1 << 16
	DefaultMaxBackreferences = 1 << 16
)

// ErrTooLarge is wrapped by the *SyntaxError of a pattern with more than
// DefaultMaxCaptureGroups capture groups or DefaultMaxBackreferences
// backreferences.
var ErrTooLarge = errors.New("regex: pattern too large")

// The bounds of k, the steps allowed per code unit of input on top of the
// default budgets.
const (
	minPerUnit = 64
	maxPerUnit = 1024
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
	k := min(max(len(re.prog.insts), minPerUnit), maxPerUnit)
	switch attempt = re.BacktrackLimit; {
	case attempt < 0:
		attempt = 0
	case attempt == 0:
		attempt = budget(DefaultBacktrackLimit, k, n)
	}
	switch search = re.SearchLimit; {
	case search < 0:
		search = 0
	case search == 0:
		search = budget(DefaultSearchLimit, k, n)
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
		unicode: f.Unicode || f.UnicodeSets, dir: 1, memo: &setMemo{}}
	defer cx.memo.release()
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
// defaults); past them ExecUTF16 returns ErrBacktrackLimit and no match.
// The Match holds 2*(NumGroups()+1) ints, 1 MB for a pattern with
// 65,536 groups; FindStringIndex and MatchString copy only the span of
// the whole match.
// Every other matching method runs through the same matcher and has the
// same bounds, but only ExecUTF16, AppendExecUTF16 and
// AppendExecUTF16Steps report the error.
//
// To match without allocating, use AppendExecUTF16.
func (re *Regexp) ExecUTF16(input []uint16, lastIndex int) (*Match, error) {
	groups, err := re.AppendExecUTF16(nil, input, lastIndex)
	if groups == nil {
		return nil, err
	}
	return &Match{Groups: groups, re: re}, err
}

// AppendExecUTF16 is ExecUTF16 that appends the match to dst instead of
// allocating a Match: on a match it appends the start and end pairs of
// group 0 and each capturing group, 2*(NumGroups()+1) ints laid out as
// Match.Groups, and returns the extended slice. With no match, or with an
// error, it returns dst unchanged. It neither keeps input nor dst; with
// a dst of enough capacity, such as the previous result resliced to
// [:0], it does not allocate:
//
//	var groups []int
//	var err error
//	for at := 0; ; {
//		groups, err = re.AppendExecUTF16(groups[:0], input, at)
//		if err != nil || len(groups) == 0 {
//			break
//		}
//		// use groups[0], groups[1], ...
//		at = max(groups[1], at+1)
//	}
//
// Matching, flags and bounds are as for ExecUTF16.
func (re *Regexp) AppendExecUTF16(dst []int, input []uint16, lastIndex int) ([]int, error) {
	if !re.flags.Global && !re.flags.Sticky || lastIndex < 0 {
		lastIndex = 0 // lastIndex is ToLength of the property: never negative
	}
	if len(input) > 1<<31-2 {
		return dst, ErrStackLimit
	}
	attempt, search := re.limits(len(input))
	_, _, err := re.exec(input, lastIndex, attempt, search, func(caps []int) {
		dst = append(dst, caps...)
	})
	return dst, err
}

// AppendExecUTF16Steps is AppendExecUTF16 that also returns the work the
// search did, in steps (the unit of BacktrackLimit), and, when maxSteps
// is positive, stops the search after maxSteps steps: it then returns
// dst unchanged and ErrBacktrackLimit, as past SearchLimit. maxSteps
// adds to BacktrackLimit and SearchLimit (or their defaults), and the
// lower bound wins; zero or a negative value adds none.
//
// It is for a caller that shares one budget among many searches, such as
// a tokenizer that bounds the time of a line: pass what is left of the
// budget as maxSteps and subtract the steps returned. A search that
// maxSteps stopped reports more steps than maxSteps, so the remainder
// then drops below zero; one that BacktrackLimit stopped (one attempt
// over its bound) reports the steps it used. The steps returned are counted as for the limits:
// failed attempts at the positions a \G expression cannot match cost
// none.
func (re *Regexp) AppendExecUTF16Steps(dst []int, input []uint16, lastIndex, maxSteps int) ([]int, int, error) {
	if !re.flags.Global && !re.flags.Sticky || lastIndex < 0 {
		lastIndex = 0
	}
	if len(input) > 1<<31-2 {
		return dst, 0, ErrStackLimit
	}
	attempt, search := re.limits(len(input))
	if maxSteps > 0 && (search <= 0 || maxSteps < search) {
		search = maxSteps
	}
	_, steps, err := re.exec(input, lastIndex, attempt, search, func(caps []int) {
		dst = append(dst, caps...)
	})
	return dst, steps, err
}

// exec is ExecUTF16 with the budgets given (zero means unlimited). On a
// match it calls keep with the capture slots, which are only valid during
// the call, and returns true; it also returns the steps it used. Callers
// copy only what they need, so a pattern with many groups costs memory
// in proportion to its groups only where the groups are wanted.
func (re *Regexp) exec(input []uint16, lastIndex, attempt, search int, keep func(caps []int)) (matched bool, total int, err error) {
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
	st.units = 0
	st.capLo, st.capHi = 0, len(st.caps)
	for lastIndex <= len(input) {
		if re.pf != nil && !re.flags.Sticky {
			if lastIndex = re.pf.next(input, lastIndex); lastIndex > len(input) {
				break
			}
		}
		if attemptHook != nil {
			attemptHook(lastIndex)
		}
		if re.gOnly && lastIndex > st.gpos {
			// \G holds only where the search started: trying every later
			// position made each failed search of a TextMate "\G..." rule
			// cost the rest of the line (#524).
			break
		}
		// Resetting the captures is work too: the first attempt of every
		// exec resets them all, and a later one the span the attempt
		// before it wrote, which two groups far apart in a pattern with
		// many groups make wide while the attempt itself takes one step.
		st.steps = slotWork(max(st.capHi-st.capLo, 0)) >> 3 // as scanned charges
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
			keep(st.caps)
			return true, total, nil
		}
		if st.err != nil {
			return false, total, st.err
		}
		if search > 0 && total > search {
			return false, total, ErrBacktrackLimit
		}
		if re.flags.Sticky {
			return false, total, nil
		}
		if st.leadEnd > lastIndex {
			lastIndex = st.leadEnd
			continue
		}
		lastIndex = advance(input, lastIndex, full)
	}
	return false, total, nil
}

// attemptHook, when set by a test, is called with each position exec
// is about to try a match at, before the \G shortcut. Failed attempts of
// a \G expression cost no steps, so the step count cannot show how many
// positions a search tried.
var attemptHook func(pos int)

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
// BacktrackLimit, SearchLimit (including their defaults) or the stack
// limit as no match, silently. That makes it unsafe as an allow or deny
// filter on untrusted patterns or input; use ExecUTF16, which returns the
// error, where the difference matters.
func (re *Regexp) FindStringSubmatchIndex(s string) []int {
	return re.find(s, true)
}

// find returns the byte offsets of the first match in s: of the match and
// every group, or of the whole match only when groups is false.
func (re *Regexp) find(s string, groups bool) []int {
	u, idx := encodeWithIndex(s)
	if len(u) > 1<<31-2 {
		return nil
	}
	attempt, search := re.limits(len(u))
	var out []int
	_, _, err := re.exec(u, 0, attempt, search, func(caps []int) {
		if !groups {
			caps = caps[:2]
		}
		out = byteOffsets(caps, idx)
	})
	if err != nil {
		return nil
	}
	return out
}

// byteOffsets converts capture slots in code units to byte offsets.
func byteOffsets(caps, idx []int) []int {
	out := make([]int, len(caps))
	for k, v := range caps {
		if v < 0 {
			out[k] = -1
		} else {
			out[k] = idx[v]
		}
	}
	return out
}

// FindStringSubmatch returns the text of the first match and its groups
// ("" for groups that did not participate), or nil. A match stopped by a
// limit is reported as nil; see FindStringSubmatchIndex.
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

// FindStringIndex returns the byte span of the first match, or nil. A
// match stopped by a limit is reported as nil; see
// FindStringSubmatchIndex.
func (re *Regexp) FindStringIndex(s string) []int {
	return re.find(s, false)
}

// MatchString reports whether s contains a match. A match stopped by a
// limit is reported as false, silently, so MatchString is unsafe as an
// allow or deny filter on untrusted patterns or input; use ExecUTF16 and
// treat its error as a failure.
func (re *Regexp) MatchString(s string) bool { return re.FindStringIndex(s) != nil }

// FindAllStringSubmatchIndex returns the first n matches, or every match
// if n is negative, as String.prototype.matchAll would find them (empty
// matches advance by one character). Each is a slice of byte offsets as
// FindStringSubmatchIndex returns.
//
// All the searches together share one SearchLimit budget, so the whole
// call is bounded as one ExecUTF16 call is, and the matches together
// hold at most ResultLimit ints. When a limit stops it, it returns the
// matches found before that, without an error: the caller cannot tell a
// cut result from a complete one. A positive ResultLimit smaller than
// one match (2*(NumGroups()+1) ints) returns nil. Where the complete
// result matters, call ExecUTF16 in a loop (the pattern needs the g or y
// flag), passing each match's end as the next lastIndex and stepping
// past empty matches: it holds one match at a time, so no ResultLimit
// applies, and it reports ErrBacktrackLimit when a work limit stops it.
// Each call then has its own SearchLimit budget.
func (re *Regexp) FindAllStringSubmatchIndex(s string, n int) [][]int {
	u, idx := encodeWithIndex(s)
	if len(u) > 1<<31-2 {
		return nil
	}
	full := re.flags.Unicode || re.flags.UnicodeSets
	g := *re
	g.flags.Global = true
	attempt, search := re.limits(len(u))
	room := re.resultLimit(len(u))
	var out [][]int
	last := 0
	for n < 0 || len(out) < n {
		var loc []int
		var start, end int
		matched, used, err := g.exec(u, last, attempt, search, func(caps []int) {
			start, end = caps[0], caps[1]
			if room >= 0 && len(caps) > room {
				return // the result limit: stop before copying
			}
			loc = byteOffsets(caps, idx)
		})
		if err != nil || !matched || loc == nil {
			break
		}
		if room >= 0 {
			room -= len(loc)
		}
		if search > 0 {
			// Keep at least one step so that the budget stays on.
			search = max(search-used, 1)
		}
		out = append(out, loc)
		last = end
		if end == start {
			last = advance(u, last, full)
		}
		if last > len(u) {
			break
		}
	}
	return out
}
