package hyphen

import (
	"strings"
	"testing"
)

// A very long pattern token must not cost quadratic time and memory
// (#261): prefixes longer than the loader's line limit are not built.
func TestParsePatternsLongToken(t *testing.T) {
	long := strings.Repeat("a", 100_000)
	d, err := ParsePatterns("a1 "+long+" 1ba", "", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Warnings()) == 0 {
		t.Error("no warning for the over-long pattern")
	}
	ref, err := ParsePatterns("a1 1ba", "", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"aaaa", "abab", "baaab"} {
		if got, want := d.Hyphenated(w, "-"), ref.Hyphenated(w, "-"); got != want {
			t.Errorf("Hyphenate(%q) = %q, want %q", w, got, want)
		}
	}
}
