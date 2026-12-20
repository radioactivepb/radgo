package spell

import (
	"strings"
	"testing"
	"time"
)

// #402: COMPOUNDRULE matching (defcpdCheck) backtracks exponentially in
// the number of "*" terms; every step must be charged to the Check work
// budget, so a hostile rule costs at most one budget.
func TestCompoundRuleStarsBounded(t *testing.T) {
	aff := "SET UTF-8\nCOMPOUNDMIN 1\nCOMPOUNDRULE 1\nCOMPOUNDRULE " + strings.Repeat("A*", 8) + "B\n"
	d, err := Load([]byte(aff), []byte("2\na/A\nb/B\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"aab", "ab", "b"} {
		if !d.Check(w) {
			t.Errorf("Check(%q) = false; want true", w)
		}
	}
	if d.Check("aac") {
		t.Error(`Check("aac") = true; want false`)
	}
	word := strings.Repeat("a", 40) + "c"
	c := &ctx{budget: checkBudget}
	done := make(chan struct{})
	t0 := time.Now()
	go func() {
		d.spell(c, word, nil)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Check still running after 20 s")
	}
	if el := time.Since(t0); el > 5*time.Second {
		t.Errorf("Check took %v; want one work budget (well under 1 s)", el)
	}
}
