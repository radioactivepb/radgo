package grammars

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// Issue #535: a 20 KB CSS line of "/*" took 2.5 s, as a lookahead read
// to the end of the line for every token. The line's step budget now
// cuts it off well under a second.
func TestBudget535CSSComment(t *testing.T) {
	g := Grammar("css")
	line := strings.Repeat("/*", 10000)
	start := time.Now()
	toks, st := g.TokenizeLine(line, nil)
	took := time.Since(start)
	if limit := budget535Slack * time.Second; took > limit {
		t.Errorf("20 KB line of /* took %v, want under %v", took, limit)
	}
	if st != nil {
		t.Errorf("state after the stopped line = %v, want nil (unchanged)", st.Scopes())
	}
	if len(toks) == 0 || toks[len(toks)-1].End != len(line) {
		t.Fatalf("tokens do not cover the line: %d tokens", len(toks))
	}
	if last := toks[len(toks)-1]; !slices.Contains(last.Scopes, "source.css") {
		t.Errorf("last token scopes %v, want source.css", last.Scopes)
	}
}
