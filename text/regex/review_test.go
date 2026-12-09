package regex

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// With u or v, a lastIndex in the middle of a surrogate pair means the
// code point that contains it, as in V8 and JavaScriptCore.
func TestLastIndexInsideSurrogatePair(t *testing.T) {
	in := utf16.Encode([]rune("😀x"))
	for _, c := range []struct {
		pat, flags string
		last       int
		want       []int
	}{
		{`.`, "ug", 1, []int{0, 2}},
		{`.`, "vy", 1, []int{0, 2}},
		{``, "uy", 1, []int{0, 0}},
		{`x`, "uy", 1, nil},
		{`\ude00`, "ug", 1, nil},
		{`.`, "g", 1, []int{1, 2}},  // code units: the lone trail surrogate
		{`.`, "ug", 2, []int{2, 3}}, // already on a boundary
	} {
		m, err := MustCompile(c.pat, c.flags).ExecUTF16(in, c.last)
		if err != nil {
			t.Fatal(err)
		}
		var got []int
		if m != nil {
			got = m.Groups
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("/%s/%s from %d: got %v, want %v", c.pat, c.flags, c.last, got, c.want)
		}
	}
}

// \k is an identity escape only in a pattern with no named groups, in a
// class as well as outside one.
func TestClassEscapeKWithNamedGroups(t *testing.T) {
	for pat, ok := range map[string]bool{
		`[\k]`:         true,
		`\k`:           true,
		`(?<n>a)[\k]`:  false,
		`[\k](?<n>a)`:  false,
		`(?<n>a)\k`:    false,
		`(?<n>a)[\c]`:  true,
		`(?<n>a)\k<n>`: true,
	} {
		if _, err := Compile(pat, ""); (err == nil) != ok {
			t.Errorf("/%s/: err = %v, want ok = %v", pat, err, ok)
		}
	}
}

// Nothing a pattern or an input can do may run the goroutine out of
// stack, which Go cannot recover from. The matcher keeps its backtracking
// state on the heap, so deep iteration works and only memory bounds it.
func TestStackLimits(t *testing.T) {
	a := make([]uint16, 1<<22)
	for i := range a {
		a[i] = 'a'
	}
	// Millions of iterations of a repeated group, as in V8.
	for _, pat := range []string{`(?:a|b)*c`, `(a)*c`, `(?:ab|a)*?c`, `(?:(?:a|b){1000}){1000}c`} {
		n := 1 << 20
		if strings.Contains(pat, "1000") {
			n = 1000 * 1000
		}
		in := append(append([]uint16(nil), a[:n]...), 'c')
		m, err := MustCompile(pat, "y").ExecUTF16(in, 0)
		if err != nil || m == nil || m.End() != len(in) {
			t.Errorf("/%s/ on 2^20 characters: %v, %v", pat, m, err)
		}
	}
	// Past the backtrack stack budget the match fails cleanly.
	big := make([]uint16, 6<<20)
	copy(big, a)
	copy(big[len(a):], a)
	if _, err := MustCompile(`(?:a|b)*c`, "y").ExecUTF16(big, 0); err != ErrStackLimit {
		t.Errorf("(?:a|b)*c on 6M characters: err = %v, want ErrStackLimit", err)
	}
	// Single-character repeats and long literals use no backtrack state
	// per character.
	for _, pat := range []string{`a*$`, `[^b]*?$`, `.*$`, strings.Repeat("a", len(a))} {
		if m, err := MustCompile(pat, "y").ExecUTF16(a, 0); err != nil || m == nil || m.End() != len(a) {
			t.Errorf("/%.10s/: %v, %v", pat, m, err)
		}
	}
	// Long runs of assertions are fine now.
	if re, err := Compile(strings.Repeat(`\b`, 1<<20)+"a", ""); err != nil || !re.MatchString("a") {
		t.Errorf("\\b x 2^20: %v", err)
	}
	// Patterns too deep or too large to match safely do not compile.
	var se *SyntaxError
	for _, pat := range []string{
		strings.Repeat("(", 1<<20) + strings.Repeat(")", 1<<20),
		strings.Repeat("(?=", 1<<20) + strings.Repeat(")", 1<<20),
		strings.Repeat("(a)?", 1<<20),
	} {
		if _, err := Compile(pat, ""); !errors.As(err, &se) {
			t.Errorf("/%.10s.../: err = %v, want a SyntaxError", pat, err)
		}
	}
	if _, err := Compile(strings.Repeat("[a", 1<<20)+strings.Repeat("]", 1<<20), "v"); !errors.As(err, &se) {
		t.Errorf("nested classes: err = %v, want a SyntaxError", err)
	}
	// Wide is fine: alternatives are tried in turn, not nested.
	if re, err := Compile(strings.Repeat("b|", 1<<20)+"a", ""); err != nil || !re.MatchString("a") {
		t.Errorf("wide alternation: %v", err)
	}
}

// A possessive or failing scan consumes input without pushing a
// backtrack entry, so it used to cost nothing against BacktrackLimit and
// SearchLimit: x*y over 30,000 x took seconds with a limit of 1000.
func TestLimitsCountScans(t *testing.T) {
	in := utf16.Encode([]rune(strings.Repeat("x", 30000) + "z"))
	re := MustCompile(`x*y`, "")
	re.SearchLimit = 100000
	start := time.Now()
	_, err := re.ExecUTF16(in, 0)
	if err != ErrBacktrackLimit {
		t.Errorf("SearchLimit: err = %v, want ErrBacktrackLimit", err)
	}
	re = MustCompile(`x*y`, "")
	re.BacktrackLimit = 1000
	_, err = re.ExecUTF16(in, 0) // the first attempt scans 30,000 units
	if err != ErrBacktrackLimit {
		t.Errorf("BacktrackLimit: err = %v, want ErrBacktrackLimit", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
}

// Every pass through a lookaround kept a snapshot of the capture slots
// its body can write until the match ended, whether or not the body wrote
// any: 100,000 iterations of a lookahead over 300 optional groups held
// 1.8 GB. Only the captures a lookaround changes are kept now.
func TestLookaroundSnapshotsDoNotAccumulate(t *testing.T) {
	re := MustCompile(`(?:(?=`+strings.Repeat(`(q)?`, 300)+`)a)*$`, "y")
	// About 6 million steps (20,000 iterations over 300 groups), more
	// than the default budget; this test measures memory, not work.
	re.Unbounded = true
	in := utf16.Encode([]rune(strings.Repeat("a", 20000)))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	m, err := re.ExecUTF16(in, 0)
	runtime.ReadMemStats(&after)
	if err != nil || m == nil {
		t.Fatalf("match = %v, err = %v", m, err)
	}
	if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 20 {
		t.Errorf("allocated %d MB, want under 20", mb)
	}
}

// Lookarounds still undo their captures when the match backtracks past
// them.
func TestLookaroundCapturesRestored(t *testing.T) {
	for _, c := range []struct {
		pat, in string
		want    []int
	}{
		{`(?:(?=(a))a|b)c`, "bc", []int{0, 2, -1, -1}},
		{`(?:(?=(a))ab|ac)`, "ac", []int{0, 2, -1, -1}},
		{`(?:(?!(a))b|(a))c`, "ac", []int{0, 2, -1, -1, 0, 1}},
		{`(?=(a)(b)?)ab`, "ab", []int{0, 2, 0, 1, 1, 2}},
		{`(?:(?=(a))a)*b`, "aab", []int{0, 3, 1, 2}},
		{`(?:(?=(a))a|ab)\1`, "aab", []int{0, 2, 0, 1}},
	} {
		m, err := MustCompile(c.pat, "").ExecUTF16(utf16.Encode([]rune(c.in)), 0)
		var got []int
		if m != nil {
			got = m.Groups
		}
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("/%s/ on %q: got %v (%v), want %v", c.pat, c.in, got, err, c.want)
		}
	}
}

// ExecUTF16 clamps a negative lastIndex to 0, as ToLength does, instead
// of reading before the input.
func TestNegativeLastIndex(t *testing.T) {
	in := utf16.Encode([]rune("ab"))
	for _, flags := range []string{"", "g", "y", "u", "gu"} {
		m, err := MustCompile(`a`, flags).ExecUTF16(in, -1)
		if err != nil || m == nil || m.Index() != 0 {
			t.Errorf("flags %q: got %v, %v; want a match at 0", flags, m, err)
		}
	}
}

// Repeat counts beyond the int32 range of the compiled program saturate
// instead of wrapping: {4294967297} used to mean {1}, and on 32-bit
// targets the digits overflowed int while being read.
func TestHugeRepeatCounts(t *testing.T) {
	for _, c := range []struct {
		pat, in string
		match   bool
	}{
		{`a{4294967297}`, "a", false},
		{`a{2147483648}`, "aaa", false},
		{`(?:ab){2147483648}`, "abab", false},
		{`(?:ab){4294967296}`, "", false},
		{`a{1073741823}9`, "a9", false},
		{`a{1073741823}9`, "a9", false},
		{`a{99999999999999999999}`, "a", false},
		{`a{0,4294967297}`, "aaa", true},
		{`a{0,2147483648}b`, "aaab", true},
		{`a{4294967297,}`, "aaa", false},
		{`a{0}`, "a", true},
		{`a{3}`, "aaa", true},
	} {
		re, err := Compile(c.pat, "")
		if err != nil {
			t.Errorf("/%s/: %v", c.pat, err)
			continue
		}
		if got := re.MatchString(c.in); got != c.match {
			t.Errorf("/%s/ on %q: match = %v, want %v", c.pat, c.in, got, c.match)
		}
	}
}
