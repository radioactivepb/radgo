package regex

import (
	"errors"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"
)

// dupNamed returns n groups named g, each in its own alternative, then m
// backreferences \k<g>.
func dupNamed(n, m int) string {
	var b strings.Builder
	b.WriteString("(?:")
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte('|')
		}
		b.WriteString("(?<g>a)")
	}
	b.WriteString(")")
	b.WriteString(strings.Repeat(`\k<g>`, m))
	return b.String()
}

// distinctNamed returns n groups with distinct names, then a
// backreference to the last.
func distinctNamed(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString("(?<g" + strconv.Itoa(i) + ">a)")
	}
	b.WriteString(`\k<g` + strconv.Itoa(n-1) + ">")
	return b.String()
}

func compileEither(pat string, onig bool) (*Regexp, error) {
	if onig {
		return CompileOniguruma(pat, OnigOptions{})
	}
	return Compile(pat, "")
}

// Every backreference to a name shares one slice of group numbers, so
// n groups and m references keep n numbers, not n*m (security R4: 10,000
// and 10,000 kept 939 MiB).
func TestNamedBackrefsShareGroups(t *testing.T) {
	const n = 10000
	for _, onig := range []bool{false, true} {
		re, err := compileEither(dupNamed(n, n), onig)
		if err != nil {
			t.Fatal(onig, err)
		}
		if len(re.prog.backrefs) != n {
			t.Fatalf("onig=%v: %d backrefs, want %d", onig, len(re.prog.backrefs), n)
		}
		arrays := map[*int]bool{}
		for _, b := range re.prog.backrefs {
			if len(b.refs) != n {
				t.Fatalf("onig=%v: reference to %d groups, want %d", onig, len(b.refs), n)
			}
			arrays[unsafe.SliceData(b.refs)] = true
		}
		if len(arrays) != 1 {
			t.Errorf("onig=%v: %d separate group lists for one name, want 1", onig, len(arrays))
		}
		if onig {
			continue // the first group matches, and Oniguruma looks for the last first
		}
		m, err := re.ExecUTF16(utf16.Encode([]rune(strings.Repeat("a", n+1))), 0)
		if err != nil || m == nil {
			t.Fatalf("match %v, %v", m, err)
		}
	}
}

// measure returns the fastest of three compiles of pat and the bytes the
// last allocated.
func measure(t *testing.T, pat string, onig bool) (time.Duration, uint64) {
	t.Helper()
	best := time.Duration(1<<63 - 1)
	var alloc uint64
	for range 3 {
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		start := time.Now()
		if _, err := compileEither(pat, onig); err != nil {
			t.Fatal(err)
		}
		best = min(best, time.Since(start))
		runtime.ReadMemStats(&m1)
		alloc = m1.TotalAlloc - m0.TotalAlloc
	}
	return best, alloc
}

// Compiling n named groups (and n references to a shared name) is linear:
// 8 times the groups costs about 8 times the time and memory, where the
// quadratic code it replaces cost 64 times (100,000 distinct names took
// 24 s; 10,000 duplicates and references 2.8 s).
func TestNamedGroupsCompileScales(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles patterns of 64,000 groups")
	}
	const small, large = 8000, 64000 // large is under DefaultMaxCaptureGroups
	cases := []struct {
		name string
		pat  func(n int) string
		onig bool
	}{
		{"distinct", distinctNamed, false},
		{"distinct onig", distinctNamed, true},
		{"duplicate", func(n int) string { return dupNamed(n, n) }, false},
		{"duplicate onig", func(n int) string { return dupNamed(n, n) }, true},
	}
	for _, c := range cases {
		ts, as := measure(t, c.pat(small), c.onig)
		tl, al := measure(t, c.pat(large), c.onig)
		tr, ar := float64(tl)/float64(max(ts, time.Microsecond)), float64(al)/float64(as)
		t.Logf("%s: %d groups %v %d KiB, %d groups %v %d KiB (x%.1f time, x%.1f memory)",
			c.name, small, ts, as>>10, large, tl, al>>10, tr, ar)
		// Linear is x8, quadratic x64. Time gets slack for noise, memory
		// little.
		if tr > 24 {
			t.Errorf("%s: time grew x%.1f for x8 groups: not linear", c.name, tr)
		}
		if ar > 12 {
			t.Errorf("%s: memory grew x%.1f for x8 groups: not linear", c.name, ar)
		}
	}
}

func TestCaptureGroupAndBackrefLimits(t *testing.T) {
	const g, b = DefaultMaxCaptureGroups, DefaultMaxBackreferences
	cases := []struct {
		name string
		pat  string
		onig bool
		ok   bool
	}{
		{"groups at limit", strings.Repeat("(a)", g), false, true},
		{"groups over limit", strings.Repeat("(a)", g+1), false, false},
		{"named over limit", distinctNamed(g + 1), false, false},
		{"100k named", distinctNamed(100000), false, false},
		{"backrefs at limit", "(a)" + strings.Repeat(`\1`, b), false, true},
		{"backrefs over limit", "(a)" + strings.Repeat(`\1`, b+1), false, false},
		{"named backrefs over limit", "(?<x>a)" + strings.Repeat(`\k<x>`, b+1), false, false},
		{"onig groups at limit", strings.Repeat("(a)", g), true, true},
		{"onig groups over limit", strings.Repeat("(a)", g+1), true, false},
		{"onig named over limit", distinctNamed(g + 1), true, false},
		{"onig backrefs at limit", "(a)" + strings.Repeat(`\1`, b), true, true},
		{"onig backrefs over limit", "(a)" + strings.Repeat(`\1`, b+1), true, false},
		{"onig named backrefs over limit", "(?<x>a)" + strings.Repeat(`\k<x>`, b+1), true, false},
	}
	for _, c := range cases {
		_, err := compileEither(c.pat, c.onig)
		if c.ok {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		var se *SyntaxError
		if !errors.Is(err, ErrTooLarge) || !errors.As(err, &se) {
			t.Errorf("%s: got %v, want a *SyntaxError wrapping ErrTooLarge", c.name, err)
		} else if !strings.Contains(err.Error(), "more than") {
			t.Errorf("%s: error %q does not name the limit", c.name, err)
		}
	}
	// Other syntax errors wrap nothing.
	if _, err := Compile("(", ""); err == nil || errors.Unwrap(err) != nil {
		t.Errorf("Compile(%q): %v unwraps to %v", "(", err, errors.Unwrap(err))
	}
}

// Duplicate names are allowed only in different alternatives; the
// check against only the last group of a name gives the same answers as
// checking every pair.
func TestDuplicateNameRules(t *testing.T) {
	cases := []struct {
		pat string
		ok  bool
	}{
		{`(?<a>x)|(?<a>y)`, true},
		{`(?<a>x)(?<a>y)`, false},
		{`(?:(?<a>x)|(?<a>y))(?<a>z)`, false},
		{`(?:(?<a>x)|(?<a>y))|(?<a>z)`, true},
		{`(?<a>x)|(?:(?<a>y)|(?<a>z))`, true},
		{`(?:(?<a>x)|y)(?:(?<a>z)|w)`, false},
		{`(?:(?:(?<a>x))|(?<a>y))`, true},
		{`(?<a>(?<a>x)|y)`, false},
		{`(?<a>x)|(?<b>y)(?<a>z)`, true},
		{`(?:(?<a>x)|(?<a>y)|(?<b>z))(?<b>w)`, false},
		{`((?<a>x)|(?<a>y))|((?<a>z)|(?<a>w))`, true},
		{`((?<a>x)|(?<a>y))|((?<a>z)(?<a>w))`, false},
		{`(?:(?<a>x)|(?<a>y)\k<a>)\k<a>`, true},
	}
	for _, c := range cases {
		_, err := Compile(c.pat, "")
		if (err == nil) != c.ok {
			t.Errorf("Compile(%q): %v, want ok=%v", c.pat, err, c.ok)
		}
	}
}

// Looking a name up among thousands of groups counts against the work
// budget, so it cannot run unbounded inside a match.
func TestNamedBackrefScanIsCharged(t *testing.T) {
	const n = 10000
	pat := "(?:" + strings.Repeat("(?<g>b)|", n-1) + "(?<g>a))" + `\k<g>`
	re := MustCompile(pat, "")
	in := utf16.Encode([]rune("aa"))
	if m, err := re.ExecUTF16(in, 0); err != nil || m == nil {
		t.Fatalf("default limits: %v, %v", m, err)
	}
	re = MustCompile(pat, "")
	re.BacktrackLimit = 100
	if _, err := re.ExecUTF16(in, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Fatalf("scan of %d groups under a limit of 100 steps: %v, want ErrBacktrackLimit", n, err)
	}
}

// A compiled program does not keep the compile-time memo.
func TestProgramDropsMemo(t *testing.T) {
	for _, re := range []*Regexp{
		MustCompile(`(?i:[\p{L}]+)(a)\1[\q{ab|c}]`, "iv"),
		MustCompileOniguruma(`(?i)(\p{L}+)\1`),
	} {
		for _, cx := range re.prog.ctxs {
			if cx.memo != nil {
				t.Errorf("%q: kept context has a memo", string(utf16.Decode(re.source)))
			}
		}
		for _, b := range re.prog.backrefs {
			if b.cx.memo != nil {
				t.Errorf("%q: backreference context has a memo", string(utf16.Decode(re.source)))
			}
		}
		for _, s := range re.prog.strs {
			if s.cx.memo != nil {
				t.Errorf("%q: string class context has a memo", string(utf16.Decode(re.source)))
			}
		}
	}
}
