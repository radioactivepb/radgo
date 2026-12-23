package regex

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// catastrophic is a pattern whose match over n 'a's and a '!' takes about
// 2^n steps. The tests compile it with the y flag, so that a search is a
// single attempt.
const catastrophic = `(a+)+$`

func catastrophicInput(n int) string { return strings.Repeat("a", n) + "!" }

// deadline is far more than a bounded match takes, and far less than an
// unbounded one (2^64 steps). testutil.Scale stretches it for the race
// detector, 32-bit targets and RADLIB_TEST_TIME_SCALE.
var deadline = testutil.Scale(20 * time.Second)

// runWithin runs f and fails the test if it does not return within d.
// The goroutine is left running when it times out.
func runWithin(t *testing.T, d time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not stop within %v: matching is unbounded by default", what, d)
	}
}

// Zero limits mean the default budgets, so a hostile pattern and input
// stop with ErrBacktrackLimit instead of running for 2^n steps.
func TestDefaultBacktrackLimit(t *testing.T) {
	re := MustCompile(catastrophic, "y")
	if re.BacktrackLimit != 0 || re.SearchLimit != 0 {
		t.Fatalf("Compile set limits: %d, %d", re.BacktrackLimit, re.SearchLimit)
	}
	s := catastrophicInput(64)
	in := utf16.Encode([]rune(s))
	var err error
	runWithin(t, deadline, "ExecUTF16", func() { _, err = re.ExecUTF16(in, 0) })
	if !errors.Is(err, ErrBacktrackLimit) {
		t.Fatalf("ExecUTF16: err = %v, want ErrBacktrackLimit", err)
	}
	// Every match entry point runs through ExecUTF16 and stops too; the
	// *String helpers report the stop as no match. (FindStringIndex,
	// FindStringSubmatch and FindStringSubmatchIndex share MatchString's
	// path.)
	runWithin(t, deadline, "the *String helpers", func() {
		if re.MatchString(s) {
			t.Error("MatchString matched")
		}
		if all := re.FindAllStringSubmatchIndex(s, -1); len(all) != 0 {
			t.Errorf("FindAll = %v", all)
		}
	})
}

// The default budgets grow with the input and the pattern; negative
// limits mean no limit and positive ones are used as given.
func TestLimitsZeroNegativePositive(t *testing.T) {
	small := MustCompile(`a`, "")                                 // k = 64
	big := MustCompile(strings.Repeat(`(?:abc)?`, 400), "")       // k = 1024
	mid := MustCompile(`(?=`+strings.Repeat(`(q)?`, 100)+`)`, "") // 64 < k < 1024
	k := len(mid.prog.insts)
	if k <= minPerUnit || k >= maxPerUnit || len(big.prog.insts) <= maxPerUnit {
		t.Fatalf("program sizes %d, %d", k, len(big.prog.insts))
	}
	for _, c := range []struct {
		re                    *Regexp
		bl, sl, n             int
		wantAttempt, wantSrch int
	}{
		{small, 0, 0, 0, DefaultBacktrackLimit, DefaultSearchLimit},
		{small, 0, 0, 1000, DefaultBacktrackLimit + 64*1000, DefaultSearchLimit + 64*1000},
		{big, 0, 0, 1000, DefaultBacktrackLimit + 1024*1000, DefaultSearchLimit + 1024*1000},
		{mid, 0, 0, 1000, DefaultBacktrackLimit + k*1000, DefaultSearchLimit + k*1000},
		{small, -1, -1, 1000, 0, 0},
		{small, -1, 0, 1000, 0, DefaultSearchLimit + 64*1000},
		{small, 0, -5, 1000, DefaultBacktrackLimit + 64*1000, 0},
		{small, 7, 1 << 20, 1000, 7, 1 << 20},
	} {
		c.re.BacktrackLimit, c.re.SearchLimit = c.bl, c.sl
		a, s := c.re.limits(c.n)
		if a != c.wantAttempt || s != c.wantSrch {
			t.Errorf("limits(%d) with %d, %d = %d, %d, want %d, %d", c.n, c.bl, c.sl, a, s, c.wantAttempt, c.wantSrch)
		}
	}
	// The longest input: the budget saturates where int is 32 bits.
	big.BacktrackLimit, big.SearchLimit = 0, 0
	n := 1<<31 - 2
	wantA, wantS := maxInt, maxInt
	if strconv.IntSize == 64 {
		wantA, wantS = DefaultBacktrackLimit+1024*n, DefaultSearchLimit+1024*n
	}
	if a, s := big.limits(n); a != wantA || s != wantS {
		t.Errorf("limits(2^31-2) = %d, %d, want %d, %d", a, s, wantA, wantS)
	}
}

const maxInt = int(^uint(0) >> 1)

// Negative limits turn the bounds off, as a JavaScript engine needs.
func TestNegativeLimitsUnbounded(t *testing.T) {
	re := MustCompile(catastrophic, "y")
	re.BacktrackLimit, re.SearchLimit = -1, -1
	// More than DefaultBacktrackLimit steps, still quick.
	in := utf16.Encode([]rune(catastrophicInput(22)))
	m, err := re.ExecUTF16(in, 0)
	if err != nil || m != nil {
		t.Fatalf("negative limits: m = %v, err = %v, want no match and no error", m, err)
	}
	// One negative limit leaves the other in force.
	small := utf16.Encode([]rune(catastrophicInput(12)))
	re.BacktrackLimit, re.SearchLimit = -1, 1000
	if _, err := re.ExecUTF16(small, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Errorf("BacktrackLimit -1, SearchLimit 1000: err = %v, want ErrBacktrackLimit", err)
	}
	re.BacktrackLimit, re.SearchLimit = 1000, -1
	if _, err := re.ExecUTF16(small, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Errorf("BacktrackLimit 1000, SearchLimit -1: err = %v, want ErrBacktrackLimit", err)
	}
	// The same input stops with the defaults.
	re.BacktrackLimit, re.SearchLimit = 0, 0
	if _, err := re.ExecUTF16(in, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Errorf("default limits: err = %v, want ErrBacktrackLimit", err)
	}
}

// A positive limit replaces the default; SearchLimit bounds the whole
// search, over every start position.
func TestExplicitLimits(t *testing.T) {
	small := utf16.Encode([]rune(catastrophicInput(12))) // about 2^12 steps
	re := MustCompile(catastrophic, "")
	if _, err := re.ExecUTF16(small, 0); err != nil {
		t.Fatalf("default: err = %v", err)
	}
	re.BacktrackLimit = 100
	if _, err := re.ExecUTF16(small, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Errorf("BacktrackLimit 100: err = %v, want ErrBacktrackLimit", err)
	}
	re.BacktrackLimit, re.SearchLimit = 1<<20, 1000
	if _, err := re.ExecUTF16(small, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Errorf("SearchLimit 1000: err = %v, want ErrBacktrackLimit", err)
	}
	// Runs of 10 'a's: each attempt fits in BacktrackLimit, the search
	// over all of them does not fit in SearchLimit.
	runs := utf16.Encode([]rune(strings.Repeat(strings.Repeat("a", 10)+" ", 200)))
	re.BacktrackLimit, re.SearchLimit = 1<<20, 1<<16
	if _, err := re.ExecUTF16(runs, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Errorf("runs, SearchLimit 2^16: err = %v, want ErrBacktrackLimit", err)
	}
	// FindAll shares one search budget across its matches.
	re = MustCompile(`a+?(?=(?:a+)+b)|c`, "")
	re.SearchLimit = 1 << 16
	s := strings.Repeat(strings.Repeat("a", 10)+"c", 200)
	if got := len(re.FindAllStringSubmatchIndex(s, -1)); got == 0 || got >= 200 {
		t.Errorf("FindAll with SearchLimit 2^16 found %d matches, want some but not all 200", got)
	}
}

// Scans that leave no backtrack entry count against the budgets too
// (a71bed3). One attempt of a*?a*b over n 'a's gives the lazy loop 0, 1,
// ... n characters and each time scans all the rest with a*, n*n/2
// characters in all, which at 8 characters a step is n*n/16 steps. The
// steps reported must cover that (less a tenth, for the remainders below
// 8 that a scan is not charged for): everything else the attempt does is
// only linear in n. The default budget then stops the same match on 8,000
// 'a's, which without the y flag is cubic. Both are counts of work, not
// timings, so the machine does not matter (#125).
func TestDefaultLimitCountsScans(t *testing.T) {
	const n = 2000
	sticky := MustCompile(`a*?a*b`, "y")
	sticky.BacktrackLimit, sticky.SearchLimit = -1, -1
	m, steps, err := sticky.AppendExecUTF16Steps(nil, utf16.Encode([]rune(strings.Repeat("a", n))), 0, 0)
	if err != nil || len(m) != 0 {
		t.Fatalf("no limit: m = %v, err = %v, want no match and no error", m, err)
	}
	if want := n * n / 16 * 9 / 10; steps < want {
		// Fatal: with scans not charged, the search below runs for minutes.
		t.Fatalf("a*?a*b on %d a: %d steps, want at least %d: scans are not charged", n, steps, want)
	}
	in := utf16.Encode([]rune(strings.Repeat("a", 8000)))
	if _, err := MustCompile(`a*?a*b`, "").ExecUTF16(in, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Fatalf("a*?a*b on 8,000 a: err = %v, want ErrBacktrackLimit", err)
	}
}

// The scan inside a lookahead counts: (?=a*b)c rescans the rest of the
// input from every start position.
func TestLookaheadScanCounts(t *testing.T) {
	in := utf16.Encode([]rune(strings.Repeat("a", 4000)))
	re := MustCompile(`(?=a*b)c`, "")
	re.SearchLimit = 100000 // the search scans 8 million characters, 1 million steps
	if _, err := re.ExecUTF16(in, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Errorf("SearchLimit 100000: err = %v, want ErrBacktrackLimit", err)
	}
	re.SearchLimit = -1
	if m, err := re.ExecUTF16(in, 0); err != nil || m != nil {
		t.Errorf("no limit: m = %v, err = %v", m, err)
	}
}
