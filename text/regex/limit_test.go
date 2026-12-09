package regex

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// catastrophic is a pattern whose search over n 'a's and a '!' takes
// about 2^n steps from each start position.
const catastrophic = `(a+)+$`

func catastrophicInput(n int) string { return strings.Repeat("a", n) + "!" }

// deadline is far more than a bounded search takes, even under the race
// detector, and far less than an unbounded one (2^64 steps).
const deadline = 60 * time.Second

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

// A zero BacktrackLimit means DefaultBacktrackLimit, so a hostile
// pattern and input stop with ErrBacktrackLimit instead of running for
// 2^n steps.
func TestDefaultBacktrackLimit(t *testing.T) {
	re := MustCompile(catastrophic, "")
	if re.BacktrackLimit != 0 || re.SearchLimit != 0 || re.Unbounded {
		t.Fatalf("Compile set limits: %d, %d, %v", re.BacktrackLimit, re.SearchLimit, re.Unbounded)
	}
	in := utf16.Encode([]rune(catastrophicInput(64)))
	var err error
	runWithin(t, deadline, "ExecUTF16", func() { _, err = re.ExecUTF16(in, 0) })
	if !errors.Is(err, ErrBacktrackLimit) {
		t.Fatalf("ExecUTF16: err = %v, want ErrBacktrackLimit", err)
	}
	// Every match entry point runs through ExecUTF16 and stops too;
	// the *String helpers report the stop as no match.
	s := catastrophicInput(64)
	// (MatchString, FindStringIndex and FindStringSubmatch all call
	// FindStringSubmatchIndex.)
	runWithin(t, deadline, "the *String helpers", func() {
		if re.MatchString(s) {
			t.Error("MatchString matched")
		}
		if all := re.FindAllStringSubmatchIndex(s, -1); len(all) != 0 {
			t.Errorf("FindAll = %v", all)
		}
	})
	// Oniguruma patterns get the same default.
	ore := MustCompileOniguruma(catastrophic)
	runWithin(t, deadline, "CompileOniguruma ExecUTF16", func() { _, err = ore.ExecUTF16(in, 0) })
	if !errors.Is(err, ErrBacktrackLimit) {
		t.Fatalf("Oniguruma ExecUTF16: err = %v, want ErrBacktrackLimit", err)
	}
}

// The default search limit bounds a whole search: many start positions,
// each just under the per-attempt limit, still stop.
func TestDefaultSearchLimit(t *testing.T) {
	re := MustCompile(`(a+)+b`, "")
	// Each attempt over 15 'a's takes tens of thousands of steps, well
	// under DefaultBacktrackLimit; 512 such runs add up to more than
	// DefaultSearchLimit plus 1024 steps per code unit.
	in := utf16.Encode([]rune(strings.Repeat(strings.Repeat("a", 15)+" ", 1<<9)))
	var err error
	runWithin(t, deadline, "search", func() { _, err = re.ExecUTF16(in, 0) })
	if !errors.Is(err, ErrBacktrackLimit) {
		t.Fatalf("err = %v, want ErrBacktrackLimit", err)
	}
}

// Unbounded turns the limits off, as a JavaScript engine needs.
func TestUnbounded(t *testing.T) {
	re := MustCompile(catastrophic, "")
	re.Unbounded = true
	// 2^22 steps: past DefaultBacktrackLimit, still quick.
	in := utf16.Encode([]rune(catastrophicInput(22)))
	m, err := re.ExecUTF16(in, 0)
	if err != nil || m != nil {
		t.Fatalf("Unbounded: m = %v, err = %v, want no match and no error", m, err)
	}
	// Explicit limits are ignored while Unbounded is set.
	re.BacktrackLimit, re.SearchLimit = 10, 10
	if _, err := re.ExecUTF16(utf16.Encode([]rune(catastrophicInput(10))), 0); err != nil {
		t.Fatalf("Unbounded with limits: err = %v", err)
	}
	// Without it the same search stops.
	re.Unbounded = false
	re.BacktrackLimit, re.SearchLimit = 0, 0
	if _, err := re.ExecUTF16(in, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Fatalf("default: err = %v, want ErrBacktrackLimit", err)
	}
}

// A positive limit still replaces the default, above or below it.
func TestExplicitLimits(t *testing.T) {
	re := MustCompile(catastrophic, "")
	// About 2^22 steps for the first attempt: over the default.
	in := utf16.Encode([]rune(catastrophicInput(22)))
	re.BacktrackLimit, re.SearchLimit = 1<<26, 1<<28
	if _, err := re.ExecUTF16(in, 0); err != nil {
		t.Fatalf("BacktrackLimit 2^26, SearchLimit 2^28: err = %v", err)
	}
	small := utf16.Encode([]rune(catastrophicInput(12)))
	re.BacktrackLimit, re.SearchLimit = 100, 0
	if _, err := re.ExecUTF16(small, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Fatalf("BacktrackLimit 100: err = %v", err)
	}
	// SearchLimit bounds the search even when BacktrackLimit is larger.
	re.BacktrackLimit, re.SearchLimit = 1<<26, 1000
	if _, err := re.ExecUTF16(small, 0); !errors.Is(err, ErrBacktrackLimit) {
		t.Fatalf("SearchLimit 1000: err = %v", err)
	}
	re.SearchLimit = 1 << 26
	if _, err := re.ExecUTF16(small, 0); err != nil {
		t.Fatalf("SearchLimit 2^26: err = %v", err)
	}
}
