package property

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/web/css"
)

// TestDefaultMaxSteps checks that DefaultMaxSteps is the budget Match
// applies: a valid value whose match needs more steps than it reports
// false, and one that needs fewer reports true.
func TestDefaultMaxSteps(t *testing.T) {
	// The first alternative fails only after trying every split of the
	// a's (exponential); the second then matches.
	s := MustParseSyntax("[ [ a | a a ]* c ] | [ a* b ]")
	r := Standard()
	steps := func(n int) (int, bool) {
		ts := nonWS(css.ParseComponentValues(strings.Repeat("a ", n) + "b"))
		m := &matcher{reg: r}
		ok := m.match(s.root, ts, 0, func(j int) bool { return j == len(ts) })
		return m.steps, ok
	}
	// Find the first n whose match exceeds the budget.
	n := 1
	for ; n < 64; n++ {
		if st, ok := steps(n); !ok || st > DefaultMaxSteps {
			break
		}
	}
	if n == 64 {
		t.Fatal("no input exceeded the budget")
	}
	small := css.ParseComponentValues(strings.Repeat("a ", n-1) + "b")
	large := css.ParseComponentValues(strings.Repeat("a ", n) + "b")
	if st, _ := steps(n - 1); st > DefaultMaxSteps {
		t.Fatalf("n-1 took %d steps", st)
	}
	if !r.Match(s, small) {
		t.Errorf("Match(%d a's) = false, want true (within DefaultMaxSteps)", n-1)
	}
	if r.Match(s, large) {
		t.Errorf("Match(%d a's) = true, want false (over DefaultMaxSteps)", n)
	}
}
