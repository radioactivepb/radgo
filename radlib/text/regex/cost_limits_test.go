package regex

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// manyGroups returns a|(b)|(b)|... with n groups: every match of "a"
// still holds 2*(n+1) ints.
func manyGroups(n int) string { return "a" + strings.Repeat("|(b)", n) }

// The matches FindAllStringSubmatchIndex returns hold at most ResultLimit
// ints (security R5: 65,536 groups on 500 bytes retained 503 MiB, 1 MiB a
// match, and would need 100 GiB for 100 KB). The memory it allocates is
// bounded the same way.
func TestFindAllResultLimit(t *testing.T) {
	const groups = DefaultMaxCaptureGroups
	re := MustCompile(manyGroups(groups), "")
	per := 2 * (groups + 1)
	s := strings.Repeat("a", 500)
	limit := re.resultLimit(len(s))
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	all := re.FindAllStringSubmatchIndex(s, -1)
	runtime.ReadMemStats(&after)
	if want := limit / per; len(all) != want {
		t.Fatalf("found %d matches, want %d (the default limit of %d ints, %d a match)", len(all), want, limit, per)
	}
	for k, loc := range all {
		if len(loc) != per || loc[0] != k || loc[1] != k+1 || loc[2] != -1 {
			t.Fatalf("match %d = %v...", k, loc[:3])
		}
	}
	// The limit is 4 Mi ints plus 256 a byte here: 33 MiB on 64-bit. The
	// matches are not copied twice, so allocation stays under 2x that.
	// TotalAlloc also counts the runtime's own allocations, which under
	// -race on CI reached 1.79x (issue #87, windows/amd64), so the bound
	// there is the full 2x; without -race it is 7/4.
	max := uint64(limit) * uint64(strconv.IntSize/8) * 7 / 4
	if testutil.RaceEnabled {
		max = uint64(limit) * uint64(strconv.IntSize/8) * 2
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > max {
		t.Errorf("allocated %d MB, want at most %d", got>>20, max>>20)
	}
	runtime.KeepAlive(all)

	// A positive limit is used as given, a negative one turns it off.
	re.ResultLimit = 3*per + per/2
	if got := len(re.FindAllStringSubmatchIndex(s, -1)); got != 3 {
		t.Errorf("ResultLimit for 3.5 matches: %d matches, want 3", got)
	}
	re.ResultLimit = per - 1
	if got := re.FindAllStringSubmatchIndex(s, -1); got != nil {
		t.Errorf("ResultLimit below one match: %d matches, want nil", len(got))
	}
	small := MustCompile(manyGroups(100), "")
	small.ResultLimit = -1
	if got := len(small.FindAllStringSubmatchIndex(strings.Repeat("a", 100000), -1)); got != 100000 {
		t.Errorf("ResultLimit -1: %d matches, want 100000", got)
	}
}

// A pattern with up to 127 groups is never stopped by the default result
// limit: at most one match per code unit, plus one, of up to 256 ints.
func TestFindAllResultLimitSmallPatterns(t *testing.T) {
	s := strings.Repeat("a", 300000) // past DefaultResultLimit/16 matches
	for _, pat := range []string{`(a)(b)?(c)?(d)?(e)?(f)?(g)?`, `()()()()()()()`, `(a)` + strings.Repeat(`(b)?`, 126)} {
		re := MustCompile(pat, "")
		want := len(s)
		if pat[1] == ')' {
			want++ // empty matches, one at the end too
		}
		if got := len(re.FindAllStringSubmatchIndex(s, -1)); got != want {
			t.Errorf("/%s/: %d matches, want %d", pat, got, want)
		}
	}
}

// Only ExecUTF16 copies every capture group into its result; the other
// helpers copy what they return. MatchString on a pattern with 65,536
// groups allocated 2 MiB a call.
func TestHelpersDoNotCopyGroups(t *testing.T) {
	if testutil.RaceEnabled {
		t.Skip("sync.Pool drops machines at random under the race detector")
	}
	re := MustCompile(manyGroups(DefaultMaxCaptureGroups), "")
	s := strings.Repeat("a", 100)
	re.MatchString(s) // fill the machine pool
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	const calls = 20
	for i := 0; i < calls; i++ {
		if !re.MatchString(s) || re.FindStringIndex(s) == nil {
			t.Fatal("no match")
		}
	}
	runtime.ReadMemStats(&after)
	// The pool may be emptied by a collection; allow one new machine
	// (1.5 MB: captures and registers).
	if got := (after.TotalAlloc - before.TotalAlloc) / calls; got > 128<<10 {
		t.Errorf("MatchString and FindStringIndex allocated %d KiB a call, want under 128", got>>10)
	}
}

// Every instruction counts against the work budgets, so a match that
// never backtracks is bounded too. Before, a step was a backtrack or a
// loop iteration only, and a path could run through any number of
// instructions between two of them.
func TestInstructionsAreCharged(t *testing.T) {
	const n = 4096
	pat := strings.Repeat("(?:a|b)", n)
	in := utf16.Encode([]rune(strings.Repeat("a", n)))
	re := MustCompile(pat, "y")
	attempt, search := re.limits(len(in))
	ok, total, err := re.exec(in, 0, attempt, search, func([]int) {})
	if !ok || err != nil {
		t.Fatalf("default limits: %v, %v", ok, err)
	}
	// Each (?:a|b) runs a split, a character and a jump.
	if total < 3*n/instsPerStep {
		t.Errorf("%d steps for %d instructions, want at least %d", total, 3*n, 3*n/instsPerStep)
	}
	re.BacktrackLimit = 1000
	if _, err := re.ExecUTF16(in, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Errorf("BacktrackLimit 1000: err = %v, want ErrBacktrackLimit", err)
	}
}

// r6 is the shape of security R6, with fewer groups: a large alternation
// of groups, then a loop whose body runs 60 optional characters between
// two backtracks. With 65,536 groups it ran 28.6 s on 100 KB of input
// before ErrBacktrackLimit, 270 ns a step against 30 to 60 for other
// patterns.
func r6(groups int) string {
	return "(?:(b)" + strings.Repeat("|(b)", groups-2) + "|(a))(?:" + strings.Repeat("a?", 60) + ")*c"
}

// A step costs about the same time whatever the pattern does with it.
// Each pattern here runs into the same explicit budget on the same
// input; none may take more than 8 times as long as (?:a|b)*?c, which
// spends its budget on plain backtracking (measured on amd64: R6 2.5x,
// clearing 4,000 groups a loop iteration 2x, a lookahead's snapshot of
// 4,000 groups 1x, resetting two groups 60,000 slots apart 0.5x; before
// the fix 12x, 200x and 450x, and the reset never reached the budget). Times are compared in the same
// process, so a slow or busy machine does not fail the test.
func TestStepCostIsBounded(t *testing.T) {
	in := utf16.Encode([]rune(strings.Repeat("a", 20000)))
	run := func(pattern string) func() {
		re := MustCompile(pattern, "")
		re.BacktrackLimit, re.SearchLimit = 1<<21, 1<<21
		if testutil.RaceEnabled {
			re.BacktrackLimit, re.SearchLimit = 1<<20, 1<<20 // #143
		}
		return func() {
			if _, err := re.ExecUTF16(in, 0); !errors.Is(err, ErrBacktrackLimit) {
				t.Fatalf("/%.20s.../: err = %v, want ErrBacktrackLimit", pattern, err)
			}
		}
	}
	ref := run(`(?:a|b)*?c`)
	for name, pat := range map[string]string{
		"R6":        r6(4096),
		"loop":      "(?:a|" + strings.Repeat("(b)", 4000) + ")*c",
		"lookahead": "(?:(?=a|" + strings.Repeat("(b)", 4000) + ")a)*c",
		"reset":     "(a)(?:" + strings.Repeat("(b)", 30000) + "){0}(a)z",
	} {
		t.Run(name, func(t *testing.T) { testutil.CheckRatio(t, 8, ref, run(pat)) })
	}
}

// Long literals and strings in a v-mode class count the characters they
// compare.
func TestLiteralCompareIsCharged(t *testing.T) {
	in := utf16.Encode([]rune(strings.Repeat("a", 4000)))
	for _, c := range []struct{ pat, flags string }{
		{strings.Repeat("a", 2000) + "b", ""},
		{`[\q{` + strings.Repeat("a", 2000) + `b}]`, "v"},
	} {
		re := MustCompile(c.pat, c.flags)
		re.SearchLimit = 10000 // the search compares 2000 characters at 2000 positions
		if _, err := re.ExecUTF16(in, 0); !errors.Is(err, ErrBacktrackLimit) {
			t.Errorf("/%.10s.../%s: err = %v, want ErrBacktrackLimit", c.pat, c.flags, err)
		}
		re.SearchLimit = -1
		if m, err := re.ExecUTF16(in, 0); m != nil || err != nil {
			t.Errorf("/%.10s.../%s, no limit: %v, %v", c.pat, c.flags, m, err)
		}
	}
}

// linearGrowth is the testutil.CheckGrowth bound for compile work that
// is linear or n log n, from n to 8n: 1.6, or 1.8 under the race
// detector. The race detector's cost grows with heap and stack size, and
// on loaded CI runners linear compiles measured exponents up to 1.67
// under -race, though they stay under 1.45 without it (#51). The fastest
// of up to 15 runs is used, so this is not noise that more runs remove.
// A quadratic regression still fails: with the first-set memo turned off
// (R7), nested alternations measured 1.95 to 2.02 under -race and 2.04
// to 2.07 without it.
func linearGrowth() float64 {
	if testutil.RaceEnabled {
		return 1.8
	}
	return 1.6
}

// Compiling is linear in nesting depth (security R7: a right-nested
// alternation 1900 deep took 1.5 s and 733 MB, as the first set of each
// level was computed again at every level above it).
func TestNestedAlternationCompileScales(t *testing.T) {
	nested := func(d int) string { return strings.Repeat("a|(?:", d) + "a" + strings.Repeat(")", d) }
	for _, shape := range []struct {
		name string
		pat  func(d int) string
	}{
		{"alternation", nested},
		{"in a loop", func(d int) string { return "(?:" + nested(d) + ")*b" }},
		{"lookahead", func(d int) string { return strings.Repeat("a|(?=", d) + "a" + strings.Repeat(")", d) }},
	} {
		t.Run(shape.name, func(t *testing.T) {
			testutil.CheckGrowth(t, 200, 1600, linearGrowth(), func(d int) func() {
				pat := shape.pat(d)
				return func() {
					if _, err := Compile(pat, ""); err != nil {
						t.Fatal(err)
					}
				}
			})
		})
	}
}

// A lexer-shaped alternation of 40 groups that matches every 4 bytes of
// 1 MB returns every match under the default limits (review of R5: a
// fixed 16 ints per code unit returned 246,272 of 250,000).
func TestFindAllLexerAllMatches(t *testing.T) {
	var alts []string
	var tok strings.Builder
	for k := 0; k < 40; k++ {
		w := fmt.Sprintf("t%02d;", k)
		alts = append(alts, "("+w+")") // no metacharacters
		tok.WriteString(w)
	}
	re := MustCompile(strings.Join(alts, "|"), "")
	s := strings.Repeat(tok.String(), 1<<20/tok.Len()+1)[:1<<20]
	all := re.FindAllStringSubmatchIndex(s, -1)
	if want := len(s) / 4; len(all) != want {
		t.Fatalf("found %d matches, want %d", len(all), want)
	}
	for k, loc := range all {
		if g := 1 + k%40; loc[0] != 4*k || loc[2*g] != 4*k || loc[2*g+1] != 4*k+4 {
			t.Fatalf("match %d = %v, want group %d at %d", k, loc[:2], g, 4*k)
		}
	}
}

// A literal is charged for the characters compared, not its length: a
// long literal over a long run of its first character fails on the
// second at every start, which costs little, and must not stop with
// ErrBacktrackLimit under the default limits (round 2 of R6).
func TestLongLiteralOverRunOfFirstChar(t *testing.T) {
	prose := strings.Repeat("The quick brown fox jumps over a lazy dog, again and again. ", 4<<20/60)
	for _, c := range []struct {
		name string
		lit  int
		in   string
	}{
		{"1000 over 1 MB of a", 1000, strings.Repeat("a", 1<<20)},
		{"5000 over 100 KB of a", 5000, strings.Repeat("a", 100<<10)},
		{"5000 over 4 MB of prose", 5000, prose},
	} {
		re := MustCompile("a"+strings.Repeat("b", c.lit), "")
		m, err := re.ExecUTF16(utf16.Encode([]rune(c.in)), 0)
		if err != nil || m != nil {
			t.Errorf("%s: match %v, error %v; want no match, no error", c.name, m, err)
		}
	}
	// The same holds behind a lookbehind, where the literal is compared
	// backward.
	re := MustCompile("(?<=a"+strings.Repeat("b", 1000)+")c", "")
	if m, err := re.ExecUTF16(utf16.Encode([]rune(strings.Repeat("a", 1<<20)+"c")), 0); err != nil || m != nil {
		t.Errorf("lookbehind: match %v, error %v; want no match, no error", m, err)
	}
}
